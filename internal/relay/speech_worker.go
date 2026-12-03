package relay

import (
	"context"
	"log"
	"sync"
	"time"
)

// Speech audio retention worker (design §4.3): cleanup runs once at start and
// then on a ticker. Every round reads the injected clock first, so tests can
// advance retention boundaries without changing the production default. Only
// speech_syntheses rows are touched; requests, charge entries and admissions
// are never rewritten by cleanup.

type speechRetentionWorker struct {
	interval time.Duration
	running  sync.WaitGroup
	cancel   context.CancelFunc
}

// cadence resolves the effective cleanup interval: the injected interval, or
// the product default when the caller left it zero. This component is the
// single owner of the cleanup-default rule; New passes the configured interval
// through unchanged.
func (worker *speechRetentionWorker) cadence() time.Duration {
	if worker.interval > 0 {
		return worker.interval
	}
	return speechCleanupDefault
}

func (worker *speechRetentionWorker) start(ctx context.Context, server *Server) {
	if server.Store.Schema < speechKindSchema {
		return
	}
	loop, cancel := context.WithCancel(ctx)
	worker.cancel = cancel
	worker.running.Add(1)
	go func() {
		defer worker.running.Done()
		server.cleanupSpeechAudio(loop)
		ticker := time.NewTicker(worker.cadence())
		defer ticker.Stop()
		for {
			select {
			case <-loop.Done():
				return
			case <-ticker.C:
				server.cleanupSpeechAudio(loop)
			}
		}
	}()
}

func (worker *speechRetentionWorker) stop() {
	if worker.cancel != nil {
		worker.cancel()
	}
	worker.running.Wait()
}

// StartSpeechRetention launches the cleanup loop; serve registers the stop at
// the same site.
func (server *Server) StartSpeechRetention(ctx context.Context) {
	server.speech.retention.start(ctx, server)
}

func (server *Server) StopSpeechRetention() {
	server.speech.retention.stop()
}

// cleanupSpeechAudio runs one idempotent cleanup round at the injected clock.
func (server *Server) cleanupSpeechAudio(ctx context.Context) {
	if server.Store.Schema < speechKindSchema {
		return
	}
	if ctx.Err() != nil {
		return
	}
	if _, err := expireSpeechAudio(server.Store.DB, server.Store.now()); err != nil && ctx.Err() == nil {
		log.Print("speech_retention_cleanup_failed")
	}
}
