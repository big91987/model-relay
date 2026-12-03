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
	case "route_candidate_required", "speech_price_required", "idempotency_conflict", "revision_conflict", "speech_reconciliation_not_pending", "closed_bill_requires_correction", "amount_overflow":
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
	if admission.Replay != nil {
		return speechSynthesisOutcome{Projection: admission.Replay, RequestID: admission.RequestID}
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
