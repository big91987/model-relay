package relay

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Background long-text speech poll worker (issue #180, design D-5/§6.3). It is
// the only resident owner of query/fetch progression: bounded batches, at most
// three network calls in flight, every call individually bounded, and network
// phases never hold a database transaction. Only queued/running/fetching rows
// are polled; submit_unknown and terminal rows never touch the provider.

type speechAsyncPollWorker struct {
	interval time.Duration
	running  sync.WaitGroup
	cancel   context.CancelFunc
}

func (worker *speechAsyncPollWorker) cadence() time.Duration {
	if worker.interval > 0 {
		return worker.interval
	}
	return speechAsyncPollDefault
}

func (worker *speechAsyncPollWorker) start(ctx context.Context, server *Server) {
	if server.Store.Schema < speechAsyncSchemaLevel {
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
				server.pollSpeechAsyncTasks(loop)
			}
		}
	}()
}

func (worker *speechAsyncPollWorker) stop() {
	if worker.cancel != nil {
		worker.cancel()
	}
	worker.running.Wait()
}

func (server *Server) StartSpeechAsyncWorker(ctx context.Context) {
	server.speech.asyncPolls.start(ctx, server)
}

func (server *Server) StopSpeechAsyncWorker() {
	server.speech.asyncPolls.stop()
}

// pollSpeechAsyncTasks runs one bounded round. The injected clock is advanced
// first (high-water discipline), then the due set is read once.
func (server *Server) pollSpeechAsyncTasks(ctx context.Context) {
	if server.Store.Schema < speechAsyncSchemaLevel {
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
	cutoff := now.Add(-server.speech.asyncPolls.cadence()).UTC().Format(time.RFC3339Nano)
	ids, err := dueSpeechAsyncTasks(server.Store.DB, cutoff, speechAsyncPollBatch)
	if err != nil {
		server.storageFailure()
		return
	}
	if len(ids) == 0 {
		return
	}
	slots := make(chan struct{}, speechAsyncPollParallel)
	var running sync.WaitGroup
	for _, id := range ids {
		select {
		case <-ctx.Done():
			running.Wait()
			return
		default:
		}
		running.Add(1)
		go func(taskID string) {
			defer running.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			if !server.pollSpeechAsyncTask(ctx, taskID, now) {
				server.storageFailure()
			}
		}(id)
	}
	running.Wait()
}

// pollSpeechAsyncTask advances one task. False means a storage write failed;
// provider-side failures keep the last known state and only annotate.
func (server *Server) pollSpeechAsyncTask(ctx context.Context, requestID string, now time.Time) bool {
	task, err := speechAsyncTaskByID(server.Store.DB, requestID)
	if err != nil {
		return false
	}
	switch task.State {
	case "queued", "running":
		return server.pollSpeechAsyncQuery(ctx, task, now)
	case "fetching":
		if deadline := speechAsyncTaskDeadline(task); deadline != nil && !now.Before(*deadline) {
			code := "provider_result_missing"
			message := "provider result was not retrievable before the provider link window ended"
			if task.FileID != "" {
				code = "provider_result_unavailable"
				message = "provider result could not be retrieved before the provider link window ended"
			}
			settleErr := settleSpeechAsyncUnavailable(server.Store.DB, task, task.UsageCharacters, code, message, now)
			return settleErr == nil || errors.Is(settleErr, errSettlementLost)
		}
		if task.FileID == "" {
			// The provider reported success but has not exposed a file id yet;
			// re-observe on the cadence until the window ends.
			return server.pollSpeechAsyncQuery(ctx, task, now)
		}
		return server.fetchSpeechAsyncResult(ctx, task, now)
	}
	return true
}

// speechAsyncTaskDeadline parses the stored fetch deadline.
func speechAsyncTaskDeadline(task speechAsyncTask) *time.Time {
	if task.FetchDeadline == nil {
		return nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, *task.FetchDeadline)
	if err != nil {
		return nil
	}
	return &parsed
}

// pollSpeechAsyncQuery performs one provider query and maps the answer.
func (server *Server) pollSpeechAsyncQuery(ctx context.Context, task speechAsyncTask, now time.Time) bool {
	provider, err := server.speechAsyncProviderFor(task.UpstreamID)
	if err != nil {
		return server.annotateSpeechAsyncPoll(task, "upstream credential unavailable", now)
	}
	result, queryErr := provider.Query(ctx, task.ProviderTaskID)
	if queryErr != nil {
		var permanent *speechAsyncPermanent
		if errors.As(queryErr, &permanent) {
			code := permanent.Code
			if code == "" {
				code = "provider_task_expired"
			}
			settleErr := settleSpeechAsyncQueryFailure(server.Store.DB, task, code, permanent.Message, "failed", now)
			return settleErr == nil || errors.Is(settleErr, errSettlementLost)
		}
		message := "provider query failed"
		var temporary *speechAsyncTemporary
		if errors.As(queryErr, &temporary) {
			message = temporary.Message
		}
		if ctx.Err() != nil {
			message = "shutdown interrupted the provider query"
		}
		return server.annotateSpeechAsyncPoll(task, message, now)
	}
	switch result.State {
	case speechAsyncProviderQueued, speechAsyncProviderRunning:
		if task.State == "fetching" {
			// Never regress a success observation; keep fetching and retry.
			return server.annotateSpeechAsyncPoll(task, "provider result is not yet available", now)
		}
		return advanceSpeechAsyncRunning(server.Store.DB, task.RequestID, result, now) == nil
	case speechAsyncProviderFailed, speechAsyncProviderExpired:
		code := result.ProviderCode
		if code == "" {
			code = "provider_error"
		}
		settleErr := settleSpeechAsyncQueryFailure(server.Store.DB, task, code, result.ProviderMessage, result.ProviderState, now)
		return settleErr == nil || errors.Is(settleErr, errSettlementLost)
	case speechAsyncProviderSucceeded:
		if advanceSpeechAsyncFetching(server.Store.DB, task.RequestID, result, now) != nil {
			return false
		}
		if result.FileID == "" {
			// Stay fetching; the next round re-queries for the file id.
			return true
		}
		updated, readErr := speechAsyncTaskByID(server.Store.DB, task.RequestID)
		if readErr != nil {
			return false
		}
		return server.fetchSpeechAsyncResult(ctx, updated, now)
	}
	return true
}

// fetchSpeechAsyncResult retrieves and stores the product's own copy.
func (server *Server) fetchSpeechAsyncResult(ctx context.Context, task speechAsyncTask, now time.Time) bool {
	provider, err := server.speechAsyncProviderFor(task.UpstreamID)
	if err != nil {
		return server.annotateSpeechAsyncPoll(task, "upstream credential unavailable", now)
	}
	data, retrieveErr := provider.Retrieve(ctx, task.FileID)
	if retrieveErr != nil {
		var permanent *speechAsyncPermanent
		if errors.As(retrieveErr, &permanent) {
			code := permanent.Code
			if code == "" {
				code = "provider_result_unavailable"
			}
			settleErr := settleSpeechAsyncUnavailable(server.Store.DB, task, task.UsageCharacters, code, permanent.Message, now)
			return settleErr == nil || errors.Is(settleErr, errSettlementLost)
		}
		message := "provider result retrieval failed"
		var temporary *speechAsyncTemporary
		if errors.As(retrieveErr, &temporary) {
			message = temporary.Message
		}
		if ctx.Err() != nil {
			message = "shutdown interrupted the provider result retrieval"
		}
		return server.annotateSpeechAsyncPoll(task, message, now)
	}
	settleErr := settleSpeechAsyncSuccess(server.Store.DB, task, data, task.UsageCharacters, task.ProviderTraceID, "Success", now, server.Config.SpeechRetention)
	return settleErr == nil || errors.Is(settleErr, errSettlementLost)
}

func (server *Server) annotateSpeechAsyncPoll(task speechAsyncTask, message string, now time.Time) bool {
	next := speechAsyncNextPoll(now, server.speech.asyncPolls.cadence(), task.PollFailures+1)
	return annotateSpeechAsyncPoll(server.Store.DB, task.RequestID, message, next, now) == nil
}
