package relay

import (
	"context"
	"errors"
	"time"
)

// Background long-text speech application use case (issue #180, design D-2/D-4).
// It orders the committed admission, the single detached provider submission
// and the guarded three-way settlement. Storage sequences live in
// speech_async_store.go, the frozen rules in speech_async_policy.go, the wire in
// speech_async_provider.go and transport adaptation in speech_async_api.go.

type speechAsyncSynthesisOutcome struct {
	Projection map[string]any
	RequestID  string
	Code       string
	Status     int
}

// submitSpeechAsyncSynthesis performs one background submission. The task row
// is durable before the provider is reached, so a refresh or restart can always
// find the true state. The provider context is detached from the browser
// request and bounded; every outcome is classified honestly.
func (server *Server) submitSpeechAsyncSynthesis(parent context.Context, tenantID, keyID string, principal Principal, operation string, input SpeechAsyncInput) speechAsyncSynthesisOutcome {
	now := server.Store.now()
	admission, code, status := server.admitSpeechAsyncSynthesis(principal, tenantID, keyID, operation, input, now)
	if code != "" {
		return speechAsyncSynthesisOutcome{Code: code, Status: status}
	}
	if admission.Replay != nil {
		return speechAsyncSynthesisOutcome{Projection: admission.Replay, RequestID: admission.RequestID}
	}
	outcome := speechAsyncSubmitOutcome{}
	provider, err := server.speechAsyncProviderFor(admission.UpstreamID)
	if err != nil {
		// The submission was never dispatched: this is a definite local
		// failure, not an unknown provider outcome.
		outcome.Code = "provider_unavailable"
		outcome.Message = "provider credential unavailable"
	} else {
		ctx, cancel := context.WithTimeout(contextWithoutCancelAsync(parent), speechAsyncSubmitTimeout+5*time.Second)
		defer cancel()
		result, submitErr := provider.Submit(ctx, speechSynthesisInput{
			ProviderModel: admission.RemoteModel,
			Text:          admission.Text,
			VoiceID:       admission.VoiceID,
			Params:        admission.Params,
		})
		switch {
		case submitErr == nil:
			outcome.Accepted = true
			outcome.ProviderTaskID = result.TaskID
			outcome.TraceID = result.TraceID
		default:
			var rejection *speechAsyncRejection
			var unknown *speechAsyncUnknown
			switch {
			case errors.As(submitErr, &rejection):
				outcome.Code = rejection.Code
				outcome.Message = rejection.Message
			case errors.As(submitErr, &unknown):
				outcome.Unknown = true
				outcome.Message = unknown.Reason
			default:
				outcome.Unknown = true
				outcome.Message = "provider_unavailable"
			}
		}
	}
	if err := server.Store.settleSpeechAsyncSubmission(admission.RequestID, outcome, now); err != nil {
		server.storageFailure()
		return speechAsyncSynthesisOutcome{RequestID: admission.RequestID, Code: "storage_unavailable", Status: 503}
	}
	projection, err := server.readSpeechAsyncProjection(admission.RequestID)
	if err != nil {
		server.storageFailure()
		return speechAsyncSynthesisOutcome{RequestID: admission.RequestID, Code: "storage_unavailable", Status: 503}
	}
	return speechAsyncSynthesisOutcome{Projection: projection, RequestID: admission.RequestID}
}
