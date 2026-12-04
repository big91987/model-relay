package relay

import (
	"context"
	"sync"
	"time"
)

// Voice-design worker (issue #184, design §5.3). One resident loop owns the
// creation cadence and the trial-audio expiry cadence. It schedules only: every
// network call, every write and every settlement lives in the lifecycle and
// storage owners. The request row plus the encrypted single-use texts are the
// only in-flight state, so a restart never loses or duplicates an attempt.

type speechDesignWorker struct {
	interval time.Duration
	running  sync.WaitGroup
	cancel   context.CancelFunc
}

func (worker *speechDesignWorker) cadence() time.Duration {
	if worker.interval > 0 {
		return worker.interval
	}
	return speechDesignIntervalDefault
}

func (worker *speechDesignWorker) start(ctx context.Context, server *Server) {
	if server.Store.Schema < speechDesignSchemaLevel {
		return
	}
	loop, cancel := context.WithCancel(ctx)
	worker.cancel = cancel
	worker.running.Add(1)
	go func() {
		defer worker.running.Done()
		ticker := time.NewTicker(worker.cadence())
		defer ticker.Stop()
		for {
			select {
			case <-loop.Done():
				return
			case <-ticker.C:
				server.processSpeechDesignJobs(loop)
				if _, err := expireSpeechDesignDemos(server.Store.DB, server.Store.now()); err != nil && loop.Err() == nil {
					server.storageFailure()
				}
			}
		}
	}()
}

func (worker *speechDesignWorker) stop() {
	if worker.cancel != nil {
		worker.cancel()
	}
	worker.running.Wait()
}

// StartSpeechDesignWorker launches the loop; serve registers the stop at the
// same site.
func (server *Server) StartSpeechDesignWorker(ctx context.Context) {
	server.speech.design.start(ctx, server)
}

func (server *Server) StopSpeechDesignWorker() {
	server.speech.design.stop()
}
