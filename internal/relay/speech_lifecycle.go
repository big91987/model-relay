package relay

import (
	"context"
	"errors"
	"time"
)

// Speech synthesis application use case (design §3, §5). It orders
// authorization, local validation, the key-scoped idempotency claim, the single
// provider call outside any transaction, and the settlement afterwards. The
// operation-level atomic storage sequences live in speech_store.go
// (admitSpeechSynthesis, settleSpeechSynthesis, reconcileSpeechSynthesis); this
// file never opens a transaction or composes accounting writes itself. Rules
// live in speech_policy.go, character amounts in speech_accounting.go, the wire
// in speech_provider.go and transport adaptation in speech_api.go.
//
// The admission gate and its monetary rule (admitReservation/reservationFee in
// accounting.go), the key-scoped generation_operations idempotency record
// (generationOperation/claimGenerationOperation) and the report-visibility rule
// (requestLedgerVisible in ledger_export.go) are the gateway's existing owners.
// Like the video create use case on main, a non-routed capability still owns its
// provider dispatch locally: speech has no candidate routing, attempt fan-out or
// retry semantics to share with the token gateway.

// speechStatusForCode maps a locally produced speech code to its HTTP status.
// Provider failure statuses come from speechFailureStatus.
func speechStatusForCode(code string) int {
	switch code {
	case "not_found", "model_unavailable":
		return 404
	case "unauthorized":
		return 401
	case "model_forbidden", "tenant_paused":
		return 403
	case "route_candidate_required", "speech_price_required", "idempotency_conflict", "revision_conflict", "speech_reconciliation_not_pending", "closed_bill_requires_correction", "amount_overflow", "stream_unavailable", "stream_stopped", "stream_not_opened", "voice_mode_unsupported", "voice_unavailable", "voice_model_mismatch", "voice_upstream_unavailable", "speech_clone_disabled":
		return 409
	case "storage_unavailable":
		return 503
	}
	return 400
}

type speechSynthesisOutcome struct {
	Projection map[string]any
	RequestID  string
	Code       string
	Status     int
}

func speechOutcome(code string) speechSynthesisOutcome {
	return speechSynthesisOutcome{Code: code, Status: speechStatusForCode(code)}
}

// listSpeechVoices authorizes the key/model chain through the storage owner and
// then queries or serves the cached system voices for the bound candidate.
func (server *Server) listSpeechVoices(parent context.Context, principal Principal, tenantID, keyID, alias string, refresh bool) (map[string]any, string, int) {
	upstreamID, code, status, ok := speechVoiceUpstream(server.Store, principal, tenantID, keyID, alias)
	if !ok {
		return nil, code, status
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), speechVoiceTimeout+5*time.Second)
	defer cancel()
	voices, fetchedAt, cached, err := server.speechVoiceListing(ctx, upstreamID, refresh)
	if err != nil {
		var providerFailure *speechProviderFailure
		if errors.As(err, &providerFailure) {
			return nil, providerFailure.Code, speechFailureStatus(providerFailure.Code)
		}
		return nil, "provider_voice_invalid", 502
	}
	return map[string]any{
		"alias":      alias,
		"voices":     voices,
		"fetched_at": fetchedAt.UTC().Format(time.RFC3339Nano),
		"cached":     cached,
	}, "", 200
}

// synthesizeSpeech runs one generation. The committed admission is the durable
// fact the provider call resolves into; a provider failure still returns the
// request id so the caller can read the failed log row.
func (server *Server) synthesizeSpeech(parent context.Context, tenantID, keyID string, principal Principal, operation string, input SpeechSynthesisInput) speechSynthesisOutcome {
	now := server.Store.now()
	admission, code, status := server.admitSpeechSynthesis(principal, tenantID, keyID, operation, input, now)
	if code != "" {
		return speechSynthesisOutcome{Code: code, Status: status}
	}
	// A non-nil replay projection means the key-scoped operation was already
	// claimed: return the earlier request and never call the provider twice.
	// A streamed replay deliberately carries no stream_url: the earlier request
	// may already be terminal or consumed, and a second POST must never open a
	// second upstream stream.
	if admission.Replay != nil {
		return speechSynthesisOutcome{Projection: admission.Replay, RequestID: admission.RequestID}
	}

	// The streamed entry stops after acceptance: the browser fetches the audio
	// from the one-shot stream endpoint, which performs the single provider
	// call. The normalized text is held only in memory for a short TTL measured
	// on elapsed (monotonic) time; it is not a persisted billing window and it
	// must not follow adjustable wall-clock changes. Only the advertised
	// expires_at projection is wall-clock based.
	if admission.Stream {
		expires := server.Store.wallTime().Add(server.speech.streams.lifetime())
		abandoned := server.speech.streams.register(speechStreamInput{
			RequestID: admission.RequestID,
			Creator:   principal.ID,
			TenantID:  tenantID,
			Text:      admission.Text,
			VoiceID:   admission.VoiceID,
			Params:    admission.Params,
			Upstream:  admission.UpstreamID,
			Model:     admission.RemoteModel,
		})
		for _, requestID := range abandoned {
			server.abandonSpeechStream(requestID)
		}
		projection, err := server.readSpeechSynthesisProjection(admission.RequestID, now)
		if err != nil {
			server.storageFailure()
			return speechOutcome("storage_unavailable")
		}
		projection["stream_url"] = "speech/syntheses/" + admission.RequestID + "/stream"
		projection["expires_at"] = expires.UTC().Format(time.RFC3339Nano)
		return speechSynthesisOutcome{Projection: projection, RequestID: admission.RequestID}
	}

	// Provider call strictly outside any transaction and server.mu, detached
	// from the client request context: a browser disconnect must not decide the
	// outcome of a request the provider may already have produced.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), speechSynthesisTimeout+5*time.Second)
	defer cancel()
	started := time.Now()
	var result speechSynthesisResult
	var providerFailure *speechProviderFailure
	provider, err := server.speechProviderFor(admission.UpstreamID)
	if err == nil {
		result, err = provider.Synthesize(ctx, speechSynthesisInput{ProviderModel: admission.RemoteModel, Text: admission.Text, VoiceID: input.VoiceID, Params: admission.Params})
	}
	if err != nil {
		if !errors.As(err, &providerFailure) {
			providerFailure = &speechProviderFailure{Code: "provider_unavailable", Message: "provider call failed"}
		}
		if providerFailure.Auth {
			server.invalidateSpeechVoiceCache(admission.UpstreamID)
		}
	}
	duration := time.Since(started).Milliseconds()
	projection, settleErr := server.settleSpeechSynthesis(admission.RequestID, admission.RemoteModel, duration, result, providerFailure, now)
	if settleErr != nil {
		server.storageFailure()
	}
	if providerFailure != nil {
		return speechSynthesisOutcome{RequestID: admission.RequestID, Code: providerFailure.Code, Status: speechFailureStatus(providerFailure.Code)}
	}
	if settleErr != nil {
		return speechOutcome("storage_unavailable")
	}
	return speechSynthesisOutcome{Projection: projection, RequestID: admission.RequestID}
}

// speechStopSettlement is the use case's fully-decided terminal fact for a
// stop: the charge entry (nil when no provider receipt exists), the pending
// marker for an unknown fee, the provider trace and the observed duration.
// Storage writes this plan verbatim; it never reads rates, derives amounts or
// re-decides whether a stop charges (design §3.2, §5.2).
type speechStopSettlement struct {
	Charge     *speechStopCharge
	Pending    int
	Trace      string
	DurationMS int64
}

// speechStopSettlementFor is the single stop-decision entry point. The
// accounting owner derives the charge entry from one provider receipt and the
// snapshotted rates (speechStopChargeFor); the policy owner's
// speechStopFeePending decides whether an unknown fee keeps the admission
// pending. The lifecycle only orders those rules and passes the result to the
// settlement storage operation.
func (server *Server) speechStopSettlementFor(requestID string, usage *int64, billed bool, trace string, durationMS int64) (speechStopSettlement, error) {
	var charge *speechStopCharge
	if usage != nil {
		costRate, feeRate, err := server.speechAdmissionRatesFor(requestID)
		if err != nil {
			return speechStopSettlement{}, err
		}
		charge, err = speechStopChargeFor(usage, costRate, feeRate)
		if err != nil {
			return speechStopSettlement{}, err
		}
	}
	pending := 0
	if charge == nil {
		pending = speechStopFeePending(billed)
	}
	return speechStopSettlement{Charge: charge, Pending: pending, Trace: trace, DurationMS: durationMS}, nil
}

// speechStreamOutcome is the transport-facing result of one streamed fetch.
// Written reports whether the audio response was already started; when it was
// not, the caller can still answer the typed JSON failure instead of ending an
// empty 200.
type speechStreamOutcome struct {
	Written   bool
	Code      string
	Status    int
	RequestID string
}

// streamSpeechSynthesis is the streamed application use case: consume the
// one-shot in-memory input, re-check visibility/state, perform the single
// provider call while forwarding deltas, then settle exactly one terminal
// state. Every settlement is guarded in storage, so a stop that wins the race
// makes this path discard its result without writing audio or a charge.
func (server *Server) streamSpeechSynthesis(parent context.Context, principal Principal, requestID string, emit func([]byte) error) speechStreamOutcome {
	// Visibility is checked before the in-memory input table so a caller from
	// another tenant always sees the same 404 as for a request that does not
	// exist, whether or not an input is still pending.
	if _, _, _, code, status := server.speechStreamRequest(principal, requestID); code != "" {
		return speechStreamOutcome{Code: code, Status: status, RequestID: requestID}
	}
	now := server.Store.now()
	input, state := server.speech.streams.consume(requestID, principal.ID)
	switch state {
	case "forbidden":
		return speechStreamOutcome{Code: "not_found", Status: 404, RequestID: requestID}
	case "missing":
		return speechStreamOutcome{Code: "stream_unavailable", Status: 409, RequestID: requestID}
	case "expired":
		server.abandonSpeechStream(requestID)
		return speechStreamOutcome{Code: "stream_unavailable", Status: 409, RequestID: requestID}
	}
	if code, status := server.prepareSpeechStream(principal, requestID, input.TenantID); code != "" {
		return speechStreamOutcome{Code: code, Status: status, RequestID: requestID}
	}
	if hook := server.Config.SpeechStreamPreDispatch; hook != nil {
		hook()
	}
	provider, err := server.speechProviderFor(input.Upstream)
	if err != nil {
		failure := &speechProviderFailure{Code: "provider_unavailable", Message: "provider credential unavailable"}
		if _, settleErr := server.settleSpeechSynthesis(requestID, input.Model, 0, speechSynthesisResult{}, failure, now); settleErr != nil && !errors.Is(settleErr, errSettlementLost) {
			server.storageFailure()
		}
		return speechStreamOutcome{Code: failure.Code, Status: speechFailureStatus(failure.Code), RequestID: requestID}
	}

	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	started := time.Now()
	session, code, status := server.speech.streams.beginIfStarted(requestID, cancel, started, func() (bool, string, int) {
		// Re-read the ledger state under the registration lock: a stop that
		// committed after the use case's earlier check (or that recorded its
		// intent) owns the request from here on.
		state, _, _, code, status := server.speechStreamRequest(principal, requestID)
		if code != "" {
			return false, code, status
		}
		return state == "started", "", 0
	})
	if session == nil {
		// The stop settled between the last state read and registration; never
		// register a live session or start the provider call for it.
		if code == "" {
			code, status = "stream_stopped", speechStatusForCode("stream_stopped")
		}
		return speechStreamOutcome{Code: code, Status: status, RequestID: requestID}
	}
	var audio []byte
	emitted := false
	var emitErr error
	tooLarge := false
	result, callErr := provider.SynthesizeStream(ctx, speechSynthesisInput{
		ProviderModel: input.Model,
		Text:          input.Text,
		VoiceID:       input.VoiceID,
		Params:        input.Params,
	}, func(delta []byte) error {
		if len(audio)+len(delta) > speechAudioMaxBytes {
			tooLarge = true
			return errSpeechAudioTooLarge
		}
		audio = append(audio, delta...)
		if err := emit(delta); err != nil {
			emitErr = err
			return err
		}
		emitted = true
		return nil
	}, func() {
		server.speech.streams.markBilled(requestID)
	})
	duration := time.Since(started).Milliseconds()
	billed, stopped := server.speech.streams.endWithReceipt(requestID, speechStreamReceipt{
		Usage:      result.UsageCharacters,
		Trace:      result.TraceID,
		DurationMS: duration,
	})
	// The finished session stays registered until this path has committed a
	// terminal settlement (or lost the guard to one), so a concurrent stop can
	// still observe that the provider was dispatched and settle the retained
	// terminal receipt exactly once. If no terminal state commits, retain()
	// keeps the facts for the cleanup retry instead of dropping them and letting
	// a later stop settle a confirmed zero.
	terminal := false
	defer func() {
		if terminal {
			server.speech.streams.complete(requestID)
		} else {
			server.speech.streams.retain(requestID)
		}
	}()
	now = server.Store.now()
	written := emitted
	result.Audio = audio
	result.Billed = result.Billed || billed

	// A user stop (POST stop) and a browser disconnect both settle as stopped;
	// either way the provider context was cancelled by the caller, so no
	// further audio or charge can appear from this path.
	if stopped || parent.Err() != nil || emitErr != nil {
		settlement, decisionErr := server.speechStopSettlementFor(requestID, result.UsageCharacters, result.Billed, result.TraceID, duration)
		if decisionErr != nil {
			server.storageFailure()
		} else if _, _, settleErr := server.settleSpeechStop(requestID, settlement, now); settleErr != nil {
			server.storageFailure()
		} else {
			terminal = true
		}
		if written {
			return speechStreamOutcome{Written: true, RequestID: requestID}
		}
		return speechStreamOutcome{Code: "stream_stopped", Status: 409, RequestID: requestID}
	}
	if callErr == nil {
		_, settleErr := server.settleSpeechSynthesis(requestID, input.Model, duration, result, nil, now)
		terminal = settleErr == nil || errors.Is(settleErr, errSettlementLost)
		if !terminal {
			server.storageFailure()
		}
		return speechStreamOutcome{Written: written, RequestID: requestID}
	}
	failure := speechStreamFailure(callErr, tooLarge, result.Billed)
	_, settleErr := server.settleSpeechSynthesis(requestID, input.Model, duration, result, failure, now)
	terminal = settleErr == nil || errors.Is(settleErr, errSettlementLost)
	if !terminal {
		server.storageFailure()
	}
	return speechStreamOutcome{Written: written, Code: failure.Code, Status: speechFailureStatus(failure.Code), RequestID: requestID}
}

// speechStreamFailure maps a provider seam error to the typed product failure.
func speechStreamFailure(err error, tooLarge, billed bool) *speechProviderFailure {
	if tooLarge {
		return &speechProviderFailure{Code: "speech_audio_too_large", Message: "stream exceeds the audio bound", Billed: true}
	}
	var failure *speechProviderFailure
	if errors.As(err, &failure) {
		return failure
	}
	return &speechProviderFailure{Code: "provider_unavailable", Message: "provider stream failed", Billed: billed}
}

// stopSpeechSynthesis settles a user stop. A stop before the fetch removes the
// pending input and is answered as stopped without an upstream call; a stop
// racing a live fetch cancels the upstream context and the guarded settlement
// makes exactly one terminal state win. Repeated stops answer the existing
// terminal projection.
func (server *Server) stopSpeechSynthesis(principal Principal, requestID string) (map[string]any, string, int) {
	_, stream, _, code, status := server.speechStreamRequest(principal, requestID)
	if code != "" {
		return nil, code, status
	}
	if !stream {
		return nil, "stream_unavailable", 409
	}
	server.speech.streams.remove(requestID)
	billed, receipt := server.speech.streams.requestStop(requestID)
	now := server.Store.now()
	// A stop that races a terminal settlement charges the receipt the stream
	// goroutine already observed (design D-7); without a valid usage it keeps
	// the unknown fee pending. Both classes stay distinguishable.
	settlement, err := server.speechStopSettlementFor(requestID, receipt.Usage, billed, receipt.Trace, receipt.DurationMS)
	if err != nil {
		return nil, "storage_unavailable", 503
	}
	projection, _, err := server.settleSpeechStop(requestID, settlement, now)
	if err != nil {
		return nil, "storage_unavailable", 503
	}
	// A terminal state exists now (either this stop or the concurrent winner),
	// so a finished tombstone can be dropped. A still-live session is kept: its
	// own goroutine still needs to settle and complete it.
	server.speech.streams.complete(requestID)
	return projection, "", 200
}

// settleRetainedSpeechStream retries the terminal settlement of a finished
// stream whose earlier settlement did not commit. The provider was already
// dispatched: a retained valid usage is charged once, otherwise the request
// leaves 'started' as stopped with the unknown fee pending (never a confirmed
// zero). The tombstone is removed only once a terminal state exists and is kept
// for the next sweep otherwise.
func (server *Server) settleRetainedSpeechStream(stream speechUnsettledStream) {
	now := server.Store.now()
	settlement, err := server.speechStopSettlementFor(stream.RequestID, stream.Receipt.Usage, stream.Billed, stream.Receipt.Trace, stream.Receipt.DurationMS)
	if err != nil {
		server.storageFailure()
		return
	}
	if _, _, err := server.settleSpeechStop(stream.RequestID, settlement, now); err != nil {
		server.storageFailure()
		return
	}
	server.speech.streams.complete(stream.RequestID)
}

// prepareSpeechStream re-checks, immediately before the provider call, that the
// caller can see a still-started streamed request whose accepted input belongs
// to the same admission tenant. It only orders the checks; the visibility read
// stays in the storage primitive.
func (server *Server) prepareSpeechStream(principal Principal, requestID, tenantID string) (string, int) {
	state, stream, ledgerTenant, code, status := server.speechStreamRequest(principal, requestID)
	if code != "" {
		return code, status
	}
	// The in-memory input is bound to the creator and its admission tenant; a
	// mismatch cannot be served even when the caller can see the ledger row.
	if ledgerTenant != tenantID {
		return "not_found", 404
	}
	if !stream || state != "started" {
		return "stream_unavailable", 409
	}
	return "", 200
}
