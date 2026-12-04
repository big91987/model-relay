package relay

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Voice-clone worker (issue #182, design §8). One resident loop owns the
// creation cadence and the sample-file cleanup cadence. It schedules only:
// every network call, every write and every settlement lives in the lifecycle
// and storage owners. The private sample lives in a deterministic per-request
// file, so the request row is the single owner of the attempt: nothing about an
// in-flight creation is held in worker memory, and the bytes never enter SQLite,
// logs or the projection.

type speechCloneWorker struct {
	interval time.Duration
	running  sync.WaitGroup
	cancel   context.CancelFunc
}

func (worker *speechCloneWorker) cadence() time.Duration {
	if worker.interval > 0 {
		return worker.interval
	}
	return speechCloneIntervalDefault
}

func (worker *speechCloneWorker) start(ctx context.Context, server *Server) {
	if server.Store.Schema < speechCloneSchemaLevel {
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
				server.processSpeechCloneJobs(loop)
				server.processSpeechCloneCleanup(loop)
				if _, err := expireSpeechCloneDemos(server.Store.DB, server.Store.now()); err != nil && loop.Err() == nil {
					server.storageFailure()
				}
			}
		}
	}()
}

func (worker *speechCloneWorker) stop() {
	if worker.cancel != nil {
		worker.cancel()
	}
	worker.running.Wait()
}

// StartSpeechCloneWorker launches the loop; serve registers the stop at the
// same site.
func (server *Server) StartSpeechCloneWorker(ctx context.Context) {
	server.speech.clone.start(ctx, server)
}

func (server *Server) StopSpeechCloneWorker() {
	server.speech.clone.stop()
}

// speechCloneSamplePath derives the single private sample path for a request.
// The path is a pure function of the configured private directory and the
// request id, so the request row is enough to find or discard the bytes across
// restart recovery and abandonment. The startup component owns the directory:
// serve creates and clears it before the server is built, so this module only
// consumes an explicitly configured location (architecture review:
// dependency_direction).
func (server *Server) speechCloneSamplePath(requestID string) (string, error) {
	directory := strings.TrimSpace(server.Config.SpeechCloneTempDir)
	if directory == "" {
		return "", errors.New("speech clone temporary directory is not configured")
	}
	return filepath.Join(directory, "sample-"+requestID), nil
}

// discardSpeechCloneSample removes the deterministic sample file, if present.
func (server *Server) discardSpeechCloneSample(requestID string) {
	path, err := server.speechCloneSamplePath(requestID)
	if err != nil {
		return
	}
	_ = os.Remove(path)
}
