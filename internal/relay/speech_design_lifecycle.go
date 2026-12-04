package relay

import (
	"context"
	"strings"
)

// Voice-design application lifecycle (issue #184). It orders authorization, the
// bounded provider calls and the final verdict. Storage owns every statement
// and money write (speech_design_store.go), the accounting owner decides the
// charge entries (speech_accounting.go), the wire lives in
// speech_design_provider.go and the worker only schedules. No SQL belongs here.

// speechDesignOutcome is one classified provider answer. Unknown means the
// provider may have acted: the product must never retry automatically.
type speechDesignOutcome struct {
	OK      bool
	Unknown bool
	Code    string
	Message string
	Status  int
	Auth    bool
}

// speechDesignProvider is the narrow upstream seam for voice-design work. The
// lifecycle coordinates through this interface; the concrete MiniMax adapter
// owns every wire detail below it.
type speechDesignProvider interface {
	designVoice(ctx context.Context, prompt, previewText string) (speechDesignResult, speechDesignOutcome)
	deleteDesignVoice(ctx context.Context, voiceID string) speechDesignOutcome
	listDesignVoices(ctx context.Context) ([]string, speechDesignOutcome)
}

// processSpeechDesignJobs runs one bounded round of accepted designs. The single
// provider call is never inside a transaction.
func (server *Server) processSpeechDesignJobs(ctx context.Context) {
	if server.Store.Schema < speechDesignSchemaLevel {
		return
	}
	ids, err := speechDesignDue(server.Store.DB, speechDesignBatch)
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
		row, err := speechDesignByID(server.Store.DB, id)
		if err != nil {
			server.storageFailure()
			continue
		}
		if row.State == "accepted" {
			server.processSpeechDesignGenerate(ctx, row)
		}
	}
}

// processSpeechDesignGenerate performs exactly one design call. The encrypted
// description and preview text are consumed at dispatch: they are cleared
// before the provider call so no restart or retry can reuse them.
func (server *Server) processSpeechDesignGenerate(ctx context.Context, row speechDesignRow) {
	now := server.Store.now()
	won, err := guardSpeechDesignState(server.Store.DB, row.RequestID, "accepted", "generating", "", now)
	if err != nil {
		server.storageFailure()
		return
	}
	if !won {
		return
	}
	if err := markSpeechDesignGenerating(server.Store.DB, row.RequestID, now); err != nil {
		server.storageFailure()
		return
	}
	prompt, preview, err := server.speechDesignTexts(row.RequestID)
	if err != nil {
		server.settleSpeechDesignInterrupted(row.RequestID, "speech_design_interrupted", now)
		return
	}
	// From here on the two texts exist only in this call's memory.
	clearSpeechDesignTexts(server.Store.DB, row.RequestID)
	provider, err := server.designProvider(row.UpstreamID)
	if err != nil {
		// Nothing was dispatched: this is a local failure, not an unknown result.
		server.settleSpeechDesignRejected(row.RequestID, "provider_unavailable", "upstream credential unavailable", server.Store.now())
		return
	}
	result, outcome := provider.designVoice(ctx, prompt, preview)
	prompt, preview = "", ""
	if outcome.Unknown {
		server.settleSpeechDesignUnknown(row.RequestID, "speech_design_creation_unknown", outcome.Message, result.VoiceID, server.Store.now())
		return
	}
	if !outcome.OK {
		server.settleSpeechDesignRejected(row.RequestID, outcome.Code, outcome.Message, server.Store.now())
		return
	}
	now = server.Store.now()
	// A provider identifier already bound by another local row cannot be
	// attributed safely. Record the unknown outcome instead of attempting the
	// unique write (design §5.2 collision rule).
	if taken, takenErr := speechDesignVoiceTakenForRow(server.Store.DB, server.Store.Schema, row.RequestID, result.VoiceID); takenErr != nil {
		server.storageFailure()
		return
	} else if taken {
		server.settleSpeechDesignUnknown(row.RequestID, "speech_design_conflict", "provider voice id is already bound", "", now)
		return
	}
	won, err = markSpeechDesignPreviewing(server.Store.DB, row.RequestID, result.VoiceID, result.UsageCharacters, result.TraceID, now)
	if err != nil {
		// The unique guard is the last line of defence if two rows race for the
		// same identifier between the read and the write.
		if strings.Contains(err.Error(), "UNIQUE") {
			server.settleSpeechDesignUnknown(row.RequestID, "speech_design_conflict", "provider voice id is already bound", "", server.Store.now())
			return
		}
		server.storageFailure()
		return
	}
	if !won {
		return
	}
	demo, format, demoCode := decodeSpeechDesignTrial(result.Trial)
	demoState, demoError := "ready", ""
	if demoCode != "" {
		demo, demoState, demoError = nil, "unavailable", demoCode
	}
	server.settleSpeechDesignCreated(row.RequestID, result, demo, format, demoState, demoError, server.Store.now())
}

// deleteSpeechDesign is the creator-only deletion use case. The provider's
// external identity is never reused after a definite success; a failed delete
// leaves the candidate usable; an unknown delete blocks synthesis until the
// user re-checks or retries with a new operation id.
func (server *Server) deleteSpeechDesign(principal Principal, tenantID, keyID, operation, requestID string) (map[string]any, string, int) {
	row, code, status := server.speechDesignVisibleJob(principal, tenantID, requestID)
	if code != "" {
		return nil, code, status
	}
	if row.CreatedBy != principal.ID {
		return nil, "not_found", 404
	}
	if row.State == "deleted" || (row.DeleteOperation == operation && (row.State == "deleting" || row.State == "delete_failed" || row.State == "delete_unknown")) {
		return server.speechDesignDeletionResult(requestID)
	}
	if row.State == "creation_unknown" {
		return nil, "speech_design_check_unavailable", 409
	}
	if row.State == "deleting" {
		if row.DeleteOperation == operation {
			return server.speechDesignDeletionResult(requestID)
		}
		return nil, "delete_in_progress", 409
	}
	if !speechDesignDeletable(row.State) {
		return nil, "voice_unavailable", 409
	}
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		return nil, "storage_unavailable", 503
	}
	defer transaction.Rollback()
	role, err := scopedRole(transaction, principal, tenantID)
	if err != nil {
		return nil, "not_found", 404
	}
	if !speechDesignCreationRole(role) {
		return nil, "forbidden", 403
	}
	exists, usable := consoleKeyAccess(transaction, principal, tenantID, keyID, server.Store.now())
	if !exists || !usable {
		return nil, "unauthorized", 401
	}
	won, err := beginSpeechDesignDeletion(transaction, requestID, operation, server.Store.now())
	if err != nil {
		return nil, "storage_unavailable", 503
	}
	if !won {
		transaction.Rollback()
		return server.speechDesignDeletionResult(requestID)
	}
	if transaction.Commit() != nil {
		return nil, "storage_unavailable", 503
	}
	provider, err := server.designProvider(row.UpstreamID)
	if err != nil {
		server.settleSpeechDesignDeletion(requestID, "delete_unknown", "upstream credential unavailable", server.Store.now())
		return server.speechDesignDeletionResult(requestID)
	}
	outcome := provider.deleteDesignVoice(context.WithoutCancel(context.Background()), row.VoiceID)
	now := server.Store.now()
	switch {
	case outcome.Unknown:
		server.settleSpeechDesignDeletion(requestID, "delete_unknown", "provider outcome unknown", now)
	case !outcome.OK:
		server.settleSpeechDesignDeletion(requestID, "delete_failed", outcome.Code, now)
	default:
		server.settleSpeechDesignDeletion(requestID, "deleted", "", now)
	}
	return server.speechDesignDeletionResult(requestID)
}

func (server *Server) speechDesignDeletionResult(requestID string) (map[string]any, string, int) {
	projection, err := server.speechDesignReadProjection(requestID)
	if err != nil {
		return nil, "storage_unavailable", 503
	}
	return projection, "", 200
}

// checkSpeechDesign performs the read-only existence check for an unknown
// creation. A listed voice confirms the creation; an absent voice never proves
// failure and leaves the state untouched.
func (server *Server) checkSpeechDesign(principal Principal, tenantID, requestID string) (map[string]any, string, int) {
	row, code, status := server.speechDesignVisibleJob(principal, tenantID, requestID)
	if code != "" {
		return nil, code, status
	}
	if row.State != "creation_unknown" {
		return nil, "speech_design_check_unavailable", 409
	}
	provider, err := server.designProvider(row.UpstreamID)
	if err != nil {
		server.recordSpeechDesignCheck(requestID, "failed", "upstream credential unavailable")
	} else {
		ids, outcome := provider.listDesignVoices(context.WithoutCancel(context.Background()))
		switch {
		case outcome.Unknown || !outcome.OK:
			server.recordSpeechDesignCheck(requestID, "failed", firstNonEmpty(outcome.Code, "provider_voice_invalid"))
		case containsString(ids, row.VoiceID):
			server.settleSpeechDesignCheckListed(requestID, server.Store.now())
			server.recordSpeechDesignCheck(requestID, "listed", "")
		default:
			server.recordSpeechDesignCheck(requestID, "absent", "")
		}
	}
	projection, err := server.speechDesignReadProjection(requestID)
	if err != nil {
		return nil, "storage_unavailable", 503
	}
	return projection, "", 200
}
