package relay

import (
	"context"
	"errors"
	"sync"
	"time"
)

// The server-side video poll worker (R2/REC-2): the process's first resident
// goroutine. It advances status on the official 10-second cadence, never
// fabricates terminal states, and pulls artifact bytes into SQLite as soon as
// a task succeeds so provider link expiry cannot take the product's copy
// away (design D-2/D-4). Scheduling and seam calls only: every statement
// against the video tables lives in video_store.go (architecture review:
// module_responsibilities).

const videoPollBatch = 20

// videoPollWorker owns the poll loop lifecycle (architecture review:
// state_ownership): the cadence, the derived stop context, the goroutine
// wait group and the complete start/stop contract live in this one component
// instead of as mutable fields on the shared Server object. The zero value is
// valid — interval zero resolves to the official 10-second cadence, and
// stopping a never-started worker returns immediately.
type videoPollWorker struct {
	interval time.Duration
	running  sync.WaitGroup
	// cancel releases the derived loop context; start installs it and stop
	// invokes it, so a caller that never cancels the start context (the
	// 2026-12-02 controlled-harness hang) still shuts the worker down.
	cancel context.CancelFunc
}

// cadence resolves the effective poll interval.
func (worker *videoPollWorker) cadence() time.Duration {
	if worker.interval > 0 {
		return worker.interval
	}
	return 10 * time.Second
}

// start launches the single poll loop for a schema 6 installation. The
// caller's ctx is only the parent: the worker derives its own cancelable
// context, so stop() alone is the complete teardown contract.
func (worker *videoPollWorker) start(ctx context.Context, server *Server) {
	if server.Store.Schema < videoProviderSchemaLevel {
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
				server.pollVideoTasks(loop)
			}
		}
	}()
}

// stop cancels the derived loop context and waits until a poll in flight has
// finished, so shutdown and test teardown never close the store under the
// worker (design §8.2). Cancelling first is part of this component's own
// contract — the wait below cannot hang on the context it depends on.
func (worker *videoPollWorker) stop() {
	if worker.cancel != nil {
		worker.cancel()
	}
	worker.running.Wait()
}

// StartVideoWorker launches the poll loop; serve starts it after the store
// opens and registers the stop as a defer at the same site, and tests start
// it explicitly or drive pollVideoTasks directly, because a stray goroutine
// would race -run packages.
func (server *Server) StartVideoWorker(ctx context.Context) {
	server.videoPolls.start(ctx, server)
}

// StopVideoWorker cancels the worker's derived loop context and waits until a
// poll in flight has finished. It is the complete teardown on every return
// path; callers that also own a start context may still cancel it first.
func (server *Server) StopVideoWorker() {
	server.videoPolls.stop()
}

// pollVideoTasks runs one tick: clock first (high-water discipline, D-4),
// then a bounded batch of due tasks. queued/running rows poll on the cadence;
// succeeded rows with a pending artifact retry the download; create_unknown
// and terminal rows never poll.
func (server *Server) pollVideoTasks(ctx context.Context) {
	if server.Store.Schema < videoProviderSchemaLevel {
		return
	}
	select {
	case <-ctx.Done():
		return
	default:
	}
	if err := server.Store.advanceClock(); err != nil {
		server.storageFailure()
		return
	}
	now := server.Store.now()
	cutoff := now.Add(-server.videoPolls.cadence()).UTC().Format(time.RFC3339Nano)
	ids, err := dueVideoTasks(server.Store.DB, cutoff, videoPollBatch)
	if err != nil {
		server.storageFailure()
		return
	}
	for _, id := range ids {
		select {
		case <-ctx.Done():
			return
		default:
		}
		if !server.pollVideoTask(ctx, id, now) {
			server.storageFailure()
		}
	}
}

// pollVideoTask advances one task. A false result marks storage degradation;
// provider-side failures never do (AC-6.3: a failed poll keeps the last known
// state and annotates the reason instead). The provider is reached only
// through the videoProvider seam, and cancellation is interpreted by the
// owned videoShutdownInterrupt policy, never as a provider verdict.
func (server *Server) pollVideoTask(ctx context.Context, taskID string, now time.Time) bool {
	task, err := videoTaskByID(server.Store.DB, taskID)
	if err != nil {
		return false
	}
	if task.ProviderTaskID == "" {
		// create_unknown or a corrupt row must never loop here; fix the due
		// set rather than inventing provider contact.
		return true
	}
	// Query by the task's stored provider, not the upstream's current value:
	// an upstream edit must not reinterpret an in-flight task (AC-4.3).
	provider, err := server.videoProviderFor(task.UpstreamID, task.Provider)
	if err != nil {
		return server.annotateVideoPoll(taskID, err.Error(), now)
	}
	result, queryErr := provider.Query(ctx, task.ProviderTaskID)
	if queryErr != nil {
		if errors.Is(queryErr, errVideoTaskUnqueryable) {
			// Outside the provider query window: stop polling, keep the last
			// known state, mark the annotation column (AC-5.3).
			return server.flagVideoQueryExpired(taskID, now)
		}
		if message := videoShutdownInterrupt(ctx); message != "" {
			return server.annotateVideoPoll(taskID, message, now)
		}
		return server.annotateVideoPoll(taskID, queryErr.Error(), now)
	}
	nowText := now.UTC().Format(time.RFC3339Nano)
	switch result.State {
	case "queued", "running":
		return advanceVideoPoll(server.Store.DB, taskID, result.State, nowText) == nil
	case "failed", "cancelled", "expired":
		return server.settleVideoFailure(taskID, result, nowText)
	case "succeeded":
		return server.settleVideoSuccess(ctx, taskID, result, nowText)
	}
	return true
}

// annotateVideoPoll records a poll failure without touching state or
// polled_at-driven progression; the timestamp still advances so the cadence
// does not spin on a broken upstream.
func (server *Server) annotateVideoPoll(taskID, message string, now time.Time) bool {
	return annotateVideoPollState(server.Store.DB, taskID, message, now.UTC().Format(time.RFC3339Nano)) == nil
}

func (server *Server) flagVideoQueryExpired(taskID string, now time.Time) bool {
	return flagVideoQueryWindow(server.Store.DB, taskID, now.UTC().Format(time.RFC3339Nano)) == nil
}

// settleVideoFailure maps a provider terminal failure to the dictionary code
// plus correction path; cancelled keeps no product error code (faithful
// mapping of a provider-side cancellation). Seedance's expired is a terminal
// failure with provider_task_expired: the worker stops polling because the row
// is no longer in the due set (AC-5.1, R7).
func (server *Server) settleVideoFailure(taskID string, result videoQueryResult, nowText string) bool {
	state := result.State
	providerState := result.State
	code := ""
	message := result.ProviderMessage
	if state == "expired" {
		state = "failed"
		code = "provider_task_expired"
	}
	if state == "failed" {
		code = providerCodeFor(result.ProviderCode)
		if result.ProviderCode == "provider_task_expired" {
			code = "provider_task_expired"
		}
	}
	return settleVideoFailureState(server.Store.DB, taskID, state, providerState, code, message, nowText) == nil
}

// settleVideoSuccess records the terminal success and pushes the artifact
// pipeline: none→pending, then an immediate download attempt so the product
// holds its own bytes regardless of provider link lifetime (AC-7.2/7.3).
func (server *Server) settleVideoSuccess(ctx context.Context, taskID string, result videoQueryResult, nowText string) bool {
	if settleVideoSuccessState(server.Store.DB, taskID, result.UsageSeconds, result.UsageTokens, nowText) != nil {
		return false
	}
	return server.downloadVideoArtifact(ctx, taskID, result.URL, nowText)
}

// downloadVideoArtifact fetches the produced bytes and stores them with their
// sha256 in one transaction. A failure keeps state=succeeded with
// artifact_state=pending for the next tick, which re-queries first because
// provider links are time-limited.
func (server *Server) downloadVideoArtifact(ctx context.Context, taskID, url, nowText string) bool {
	if url == "" {
		return server.annotateVideoArtifact(taskID, "provider response did not include the artifact link", nowText)
	}
	fetcher, err := server.videoFetcherFor(taskID)
	if err != nil {
		return server.annotateVideoArtifact(taskID, "artifact upstream could not be prepared", nowText)
	}
	data, err := fetcher.download(ctx, url)
	if err != nil {
		if message := videoShutdownInterrupt(ctx); message != "" {
			return server.annotateVideoArtifact(taskID, message, nowText)
		}
		return server.annotateVideoArtifact(taskID, err.Error(), nowText)
	}
	return storeVideoArtifact(server.Store.DB, taskID, data, videoDigest(data), nowText) == nil
}

func (server *Server) annotateVideoArtifact(taskID, message, nowText string) bool {
	return annotateVideoArtifactState(server.Store.DB, taskID, message, nowText) == nil
}
