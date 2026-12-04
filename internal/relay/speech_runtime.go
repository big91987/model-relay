package relay

import (
	"context"
	"sync"
	"time"
)

// speechRuntime is the single owner of the speech capability's mutable runtime
// state: the audio retention loop, the streamed-input/session bookkeeping and
// the per-upstream system-voice cache. Server holds exactly one speech
// component, mirroring the dedicated videoPollWorker component on main, instead
// of exposing unrelated speech state as loose fields (architecture review:
// state_ownership). Each part keeps its own internal synchronisation; no caller
// reaches into another capability's state.
type speechRuntime struct {
	retention  speechRetentionWorker
	streams    speechStreamRuntime
	voices     speechVoiceCache
	asyncPolls speechAsyncPollWorker
	clone      speechCloneWorker
	design     speechDesignWorker
}

// speechStreamInput is one accepted-but-not-yet-fetched generation. The text
// lives only here, in memory, for at most the runtime's TTL (fifteen seconds in
// production) and is consumed by exactly one GET. It is never stored, logged,
// projected or written to a URL. Registered carries the monotonic reading of
// time.Now(), so expiry follows elapsed time rather than the adjustable wall
// clock.
type speechStreamInput struct {
	Creator    string
	TenantID   string
	Text       string
	VoiceID    string
	Params     speechParams
	Upstream   int64
	Model      string
	Registered time.Time
	RequestID  string
}

// speechStreamSession is the live provider call for one request: the cancel
// that the stop endpoint and cleanup can trigger, and the receipt facts the
// stop settlement needs before the stream goroutine returns.
type speechStreamSession struct {
	cancel      context.CancelFunc
	started     time.Time
	unsettledAt time.Time
	receipt     speechStreamReceipt
	billed      bool
	stopped     bool
	finished    bool
}

// speechStreamReceipt is the terminal provider fact the stream goroutine
// observed before its settlement. Usage is set only when the provider reported
// a valid character count; a stop that wins the settlement race after this
// receipt was recorded charges the actual usage exactly once (design D-7).
type speechStreamReceipt struct {
	Usage      *int64
	Trace      string
	DurationMS int64
}

// speechUnsettledStream is one finished stream whose terminal settlement never
// committed: the provider was dispatched (Billed), the observed terminal
// receipt (if any) is retained, and the cleanup sweep must settle it without
// losing either fact.
type speechUnsettledStream struct {
	RequestID string
	Billed    bool
	Receipt   speechStreamReceipt
}

// speechStreamRuntime owns the two in-memory tables of the streamed entry:
// pending inputs keyed by request id and live sessions keyed by request id.
// The TTL is measured on elapsed (monotonic) time, not on the store's
// authoritative billing clock or the adjustable wall clock, so a host clock
// adjustment can neither extend a pending input nor invalidate a fresh one.
type speechStreamRuntime struct {
	ttl      time.Duration
	cleanup  speechStreamCleanupWorker
	mu       sync.Mutex
	inputs   map[string]speechStreamInput
	sessions map[string]*speechStreamSession
}

// lifetime is the resolved input TTL. New resolves the configured value; the
// fallback keeps a directly constructed runtime on the product default.
func (runtime *speechStreamRuntime) lifetime() time.Duration {
	if runtime.ttl > 0 {
		return runtime.ttl
	}
	return speechStreamInputTTL
}

// expiredAt applies the one TTL rule: the input is expired once the elapsed
// time since registration reaches the lifetime. Both instants come from
// time.Now(), whose monotonic reading survives wall-clock changes.
func (runtime *speechStreamRuntime) expiredAt(now time.Time, input speechStreamInput) bool {
	return !now.Before(input.Registered.Add(runtime.lifetime()))
}

// register stores one accepted input and returns the request ids that had to be
// abandoned (expired or over the bound). The caller settles those as canceled
// stream_not_opened outside the lock.
func (runtime *speechStreamRuntime) register(input speechStreamInput) []string {
	now := time.Now()
	input.Registered = now
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	if runtime.inputs == nil {
		runtime.inputs = make(map[string]speechStreamInput)
	}
	abandoned := []string{}
	for id, value := range runtime.inputs {
		if runtime.expiredAt(now, value) {
			delete(runtime.inputs, id)
			abandoned = append(abandoned, id)
		}
	}
	for len(runtime.inputs) >= speechStreamInputMaximum {
		oldest := ""
		var oldestRegistered time.Time
		for id, value := range runtime.inputs {
			if oldest == "" || value.Registered.Before(oldestRegistered) {
				oldest, oldestRegistered = id, value.Registered
			}
		}
		if oldest == "" {
			break
		}
		delete(runtime.inputs, oldest)
		abandoned = append(abandoned, oldest)
	}
	runtime.inputs[input.RequestID] = input
	return abandoned
}

// consume removes the input for one fetch. It is single-use: the entry is
// deleted even when expired. A different creator sees the same "not found" as
// a nonexistent request so the input is never disclosed.
func (runtime *speechStreamRuntime) consume(requestID, creator string) (speechStreamInput, string) {
	now := time.Now()
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	input, ok := runtime.inputs[requestID]
	if !ok {
		return speechStreamInput{}, "missing"
	}
	if input.Creator != creator {
		return speechStreamInput{}, "forbidden"
	}
	delete(runtime.inputs, requestID)
	if runtime.expiredAt(now, input) {
		return input, "expired"
	}
	return input, "ok"
}

// remove drops a pending input without consuming it (stop before fetch).
func (runtime *speechStreamRuntime) remove(requestID string) {
	runtime.mu.Lock()
	delete(runtime.inputs, requestID)
	runtime.mu.Unlock()
}

// expired removes and returns the inputs whose elapsed TTL has passed.
func (runtime *speechStreamRuntime) expired() []string {
	now := time.Now()
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	expired := []string{}
	for id, value := range runtime.inputs {
		if runtime.expiredAt(now, value) {
			delete(runtime.inputs, id)
			expired = append(expired, id)
		}
	}
	return expired
}

// begin registers the live session for one fetch and returns it.
func (runtime *speechStreamRuntime) begin(requestID string, cancel context.CancelFunc, now time.Time) *speechStreamSession {
	session, _, _ := runtime.beginIfStarted(requestID, cancel, now, nil)
	return session
}

// beginIfStarted registers the live session only when the request still owns
// the window: a stop intent or live session registered first wins, and started
// re-reads the ledger state while the registration lock is held so a stop that
// committed between the use case's last state read and this moment is honored.
// A nil session means the fetch must not start the provider call; the returned
// code/status carry a storage failure else zero values mean a stop owns it.
func (runtime *speechStreamRuntime) beginIfStarted(requestID string, cancel context.CancelFunc, now time.Time, started func() (bool, string, int)) (*speechStreamSession, string, int) {
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	if _, exists := runtime.sessions[requestID]; exists {
		return nil, "", 0
	}
	if started != nil {
		ok, code, status := started()
		if !ok {
			return nil, code, status
		}
	}
	if runtime.sessions == nil {
		runtime.sessions = make(map[string]*speechStreamSession)
	}
	session := &speechStreamSession{cancel: cancel, started: now}
	runtime.sessions[requestID] = session
	return session, "", 0
}

// end marks the live session finished without a terminal receipt. Tests and
// callers that model only the dispatched fact use it; the streamed use case
// records what the provider actually returned through endWithReceipt.
func (runtime *speechStreamRuntime) end(requestID string) (billed, stopped bool) {
	return runtime.endWithReceipt(requestID, speechStreamReceipt{})
}

// endWithReceipt marks the live session finished and retains the terminal
// receipt the stream observed (valid usage when the provider reported it). The
// session stays registered as a tombstone until complete: a stop that arrives
// between the provider returning and the guarded settlement committing must
// still see that the provider was dispatched, and charge the known usage
// instead of recording the unknown fee as a confirmed zero.
func (runtime *speechStreamRuntime) endWithReceipt(requestID string, receipt speechStreamReceipt) (billed, stopped bool) {
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	session, ok := runtime.sessions[requestID]
	if !ok {
		return false, false
	}
	session.finished = true
	session.receipt = receipt
	return session.billed, session.stopped
}

// complete drops one finished session once its settlement (or another terminal
// winner) has committed. It must never run while no terminal state exists:
// until then the tombstone is the only evidence that the provider stream was
// established.
func (runtime *speechStreamRuntime) complete(requestID string) {
	runtime.mu.Lock()
	if session, ok := runtime.sessions[requestID]; ok && session.finished {
		delete(runtime.sessions, requestID)
	}
	runtime.mu.Unlock()
}

// retain keeps a finished session whose terminal settlement did not commit, so
// a later stop or the cleanup sweep still sees the dispatched fact instead of
// mistaking it for an unfetched input.
func (runtime *speechStreamRuntime) retain(requestID string) {
	runtime.mu.Lock()
	if session, ok := runtime.sessions[requestID]; ok && session.finished && session.unsettledAt.IsZero() {
		session.unsettledAt = time.Now()
	}
	runtime.mu.Unlock()
}

// unsettled returns the finished sessions whose settlement must be retried and
// the ids that exceeded the retention bound. Expired ids are removed here so a
// permanently failing storage cannot grow the in-memory table without bound.
func (runtime *speechStreamRuntime) unsettled(now time.Time, retention time.Duration) (retry []speechUnsettledStream, expired []string) {
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	for id, session := range runtime.sessions {
		if !session.finished || session.unsettledAt.IsZero() {
			continue
		}
		if now.Sub(session.unsettledAt) >= retention {
			delete(runtime.sessions, id)
			expired = append(expired, id)
			continue
		}
		retry = append(retry, speechUnsettledStream{RequestID: id, Billed: session.billed, Receipt: session.receipt})
	}
	return retry, expired
}

// markBilled records that the provider's stream body was established.
func (runtime *speechStreamRuntime) markBilled(requestID string) {
	runtime.mu.Lock()
	if session, ok := runtime.sessions[requestID]; ok {
		session.billed = true
	}
	runtime.mu.Unlock()
}

// requestStop marks the live session as user-stopped and cancels it. A
// finished session is past the provider call, so it is not cancelled; either
// way the returned billed fact lets the stop settlement keep an unknown fee
// pending instead of recording a confirmed zero, and a finished session's
// retained terminal receipt lets it charge the actual usage exactly once. When
// no session exists yet, a finished stop intent is recorded: a fetch that is
// between its last state read and registration then refuses to start the
// provider call after the stop settled, and the sweep can retry a stop
// settlement that failed.
func (runtime *speechStreamRuntime) requestStop(requestID string) (billed bool, receipt speechStreamReceipt) {
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	if runtime.sessions == nil {
		runtime.sessions = make(map[string]*speechStreamSession)
	}
	session, ok := runtime.sessions[requestID]
	if !ok {
		runtime.sessions[requestID] = &speechStreamSession{stopped: true, finished: true, unsettledAt: time.Now()}
		return false, speechStreamReceipt{}
	}
	if !session.finished {
		session.stopped = true
		session.cancel()
	}
	return session.billed, session.receipt
}

// stopped reports whether a stop was requested for the still-live session.
func (runtime *speechStreamRuntime) stopped(requestID string) bool {
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	session, ok := runtime.sessions[requestID]
	return ok && session.stopped
}
