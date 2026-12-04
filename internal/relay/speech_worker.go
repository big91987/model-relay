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
	if server.Store.Schema >= speechAsyncSchemaLevel {
		if _, err := expireSpeechAsyncAudio(server.Store.DB, server.Store.now()); err != nil && ctx.Err() == nil {
			log.Print("speech_async_retention_cleanup_failed")
		}
	}
	if server.Store.Schema >= speechCloneSchemaLevel {
		if _, err := expireSpeechCloneDemos(server.Store.DB, server.Store.now()); err != nil && ctx.Err() == nil {
			log.Print("speech_clone_retention_cleanup_failed")
		}
	}
}

// speechStreamCleanupWorker releases accepted streamed inputs that were never
// fetched within their TTL, so a crash or an abandoned tab cannot hold an
// admission slot forever. It mirrors the retention worker's start/stop
// contract and resolves its own product default.
type speechStreamCleanupWorker struct {
	interval time.Duration
	running  sync.WaitGroup
	cancel   context.CancelFunc
}

func (worker *speechStreamCleanupWorker) cadence() time.Duration {
	if worker.interval > 0 {
		return worker.interval
	}
	return speechStreamCleanup
}

func (worker *speechStreamCleanupWorker) start(ctx context.Context, server *Server) {
	if server.Store.Schema < speechKindSchema {
		return
	}
	loop, cancel := context.WithCancel(ctx)
	worker.cancel = cancel
	worker.running.Add(1)
	go func() {
		defer worker.running.Done()
		server.cleanupSpeechStreams(loop)
		ticker := time.NewTicker(worker.cadence())
		defer ticker.Stop()
		for {
			select {
			case <-loop.Done():
				return
			case <-ticker.C:
				server.cleanupSpeechStreams(loop)
			}
		}
	}()
}

func (worker *speechStreamCleanupWorker) stop() {
	if worker.cancel != nil {
		worker.cancel()
	}
	worker.running.Wait()
}

// StartSpeechStreams launches the accepted-input sweep; serve registers the
// stop at the same site as the retention loop.
func (server *Server) StartSpeechStreams(ctx context.Context) {
	server.speech.streams.cleanup.start(ctx, server)
}

func (server *Server) StopSpeechStreams() {
	server.speech.streams.cleanup.stop()
}

// cleanupSpeechStreams settles every unfetched input whose elapsed TTL passed
// and retries the terminal settlement of finished streams whose earlier
// settlement did not commit. The in-memory TTL is real elapsed time (it is not
// a persisted billing window), so the sweep neither advances the authoritative
// store clock nor reads the adjustable wall clock; the settlements themselves
// are the storage operations the lifecycle already owns (design §3.5).
func (server *Server) cleanupSpeechStreams(ctx context.Context) {
	if server.Store.Schema < speechKindSchema || ctx.Err() != nil {
		return
	}
	for _, requestID := range server.speech.streams.expired() {
		if ctx.Err() != nil {
			return
		}
		server.abandonSpeechStream(requestID)
	}
	retry, expired := server.speech.streams.unsettled(time.Now(), speechStreamSettlementRetention)
	if len(expired) > 0 {
		log.Printf("speech_stream_settlement_abandoned count=%d", len(expired))
	}
	for _, stream := range retry {
		if ctx.Err() != nil {
			return
		}
		server.settleRetainedSpeechStream(stream)
	}
}
