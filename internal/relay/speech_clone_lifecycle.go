package relay

import (
	"context"
	"os"
	"strings"
	"time"
)

// Voice-clone application lifecycle (issue #182). It orders authorization, the
// bounded provider calls and the final verdict. Storage owns every statement
// and money write (speech_clone_store.go), the accounting owner decides the
// charge entries (speech_accounting.go), the wire lives in
// speech_clone_provider.go and the worker only schedules. No SQL belongs here.

// speechCloneProvider is the narrow upstream seam for voice-clone work. The
// lifecycle coordinates through this interface; the concrete MiniMax adapter
// owns every wire detail below it.
type speechCloneProvider interface {
	uploadSample(ctx context.Context, path, format string) (string, speechCloneOutcome)
	cloneVoice(ctx context.Context, fileID, voiceID, text, model string) (speechCloneResult, speechCloneOutcome)
	fetchDemo(ctx context.Context, rawURL string) ([]byte, speechCloneOutcome)
	deleteVoice(ctx context.Context, voiceID string) speechCloneOutcome
	deleteFile(ctx context.Context, fileID string) speechCloneOutcome
	listCloneVoices(ctx context.Context) ([]string, speechCloneOutcome)
}

// processSpeechCloneJobs runs one bounded round of accepted/uploaded jobs. Each
// job performs at most one upload and one clone in this order; network calls are
// never inside a transaction.
func (server *Server) processSpeechCloneJobs(ctx context.Context) {
	if server.Store.Schema < speechCloneSchemaLevel {
		return
	}
	ids, err := speechCloneDue(server.Store.DB, speechCloneBatch)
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
		job, err := speechCloneJobByID(server.Store.DB, id)
		if err != nil {
			server.storageFailure()
			continue
		}
		switch job.State {
		case "accepted":
			server.processSpeechCloneUpload(ctx, job)
		case "uploaded":
			server.processSpeechCloneClone(ctx, job)
		}
	}
}

// processSpeechCloneUpload moves one accepted row through the single sample
// upload. The local bytes are deleted immediately after the provider call,
// whatever its verdict. The sample path is derived from the request id, so the
// worker holds no per-attempt state that restart recovery could disagree with.
func (server *Server) processSpeechCloneUpload(ctx context.Context, job speechCloneJob) {
	now := server.Store.now()
	samplePath, err := server.speechCloneSamplePath(job.RequestID)
	if err != nil {
		server.settleSpeechCloneInterrupted(job.RequestID, "speech_clone_interrupted", now)
		return
	}
	if info, statErr := os.Stat(samplePath); statErr != nil || info.IsDir() {
		server.settleSpeechCloneInterrupted(job.RequestID, "speech_clone_interrupted", now)
		return
	}
	defer os.Remove(samplePath)
	won, err := guardSpeechCloneState(server.Store.DB, job.RequestID, "accepted", "uploading", "", now)
	if err != nil {
		server.storageFailure()
		return
	}
	if !won {
		return
	}
	provider, err := server.cloneProvider(job.UpstreamID)
	if err != nil {
		server.settleSpeechCloneUnknown(job.RequestID, "speech_clone_creation_unknown", "upstream credential unavailable", "none", now)
		return
	}
	fileID, outcome := provider.uploadSample(ctx, samplePath, job.SampleFormat)
	if outcome.Unknown {
		// The provider may have created a file without returning an id: record
		// that the sample-file cleanup result is unknown, never "none".
		server.settleSpeechCloneUnknown(job.RequestID, "speech_clone_creation_unknown", outcome.Message, "unknown", now)
		return
	}
	if !outcome.OK {
		server.settleSpeechCloneRejected(job.RequestID, outcome.Code, outcome.Message, now)
		return
	}
	now = server.Store.now()
	won, err = markSpeechCloneUploaded(server.Store.DB, job.RequestID, fileID, now)
	if err != nil {
		server.storageFailure()
		return
	}
	if !won {
		return
	}
	updated, err := speechCloneJobByID(server.Store.DB, job.RequestID)
	if err != nil {
		server.storageFailure()
		return
	}
	server.processSpeechCloneClone(ctx, updated)
}

// processSpeechCloneClone performs the single voice-clone call, then the
// server-side preview retrieval. A preview failure never changes the created
// voice: it is recorded as unavailable.
func (server *Server) processSpeechCloneClone(ctx context.Context, job speechCloneJob) {
	now := server.Store.now()
	won, err := guardSpeechCloneState(server.Store.DB, job.RequestID, "uploaded", "cloning", "", now)
	if err != nil {
		server.storageFailure()
		return
	}
	if !won {
		return
	}
	if err := markSpeechCloneCloningStarted(server.Store.DB, job.RequestID, now); err != nil {
		server.storageFailure()
		return
	}
	demoText, err := server.speechCloneDemoText(job.RequestID)
	if err != nil {
		server.settleSpeechCloneRejected(job.RequestID, "speech_clone_interrupted", "preview text is not decryptable", now)
		return
	}
	provider, err := server.cloneProvider(job.UpstreamID)
	if err != nil {
		server.settleSpeechCloneUnknown(job.RequestID, "speech_clone_creation_unknown", "upstream credential unavailable", "retained_unknown", now)
		return
	}
	result, outcome := provider.cloneVoice(ctx, job.ProviderFileID, job.VoiceID, demoText, job.ProviderModel)
	// The preview text is single-use: clear it for every verdict.
	clearSpeechCloneDemoText(server.Store.DB, job.RequestID)
	if outcome.Unknown {
		server.settleSpeechCloneUnknown(job.RequestID, "speech_clone_creation_unknown", outcome.Message, "retained_unknown", server.Store.now())
		return
	}
	if !outcome.OK {
		server.settleSpeechCloneRejected(job.RequestID, outcome.Code, outcome.Message, server.Store.now())
		return
	}
	now = server.Store.now()
	won, err = markSpeechCloneCloned(server.Store.DB, job.RequestID, result.UsageCharacters, result.TraceID, now)
	if err != nil {
		server.storageFailure()
		return
	}
	if !won {
		// Another path already settled this clone; do not fetch or bill twice.
		return
	}
	var demo []byte
	demoState, demoError := "unavailable", "speech_clone_demo_unavailable"
	if strings.TrimSpace(result.DemoURL) != "" {
		data, fetchOutcome := provider.fetchDemo(ctx, result.DemoURL)
		if fetchOutcome.OK {
			demo = data
			demoState, demoError = "ready", ""
		} else {
			demoError = fetchOutcome.Code
		}
	}
	server.settleSpeechCloneCreated(job.RequestID, result.UsageCharacters, demo, demoState, demoError, server.Store.now())
}

// processSpeechCloneCleanup removes the provider-side sample files whose retry
// time is due. The store selects pending rows; this lifecycle owns the wall
// clock comparison and the exponential backoff. Each observation is
// independent, and a failure keeps a visible state until the next attempt.
func (server *Server) processSpeechCloneCleanup(ctx context.Context) {
	if server.Store.Schema < speechCloneSchemaLevel {
		return
	}
	now := server.Store.now()
	candidates, err := speechCloneCleanupCandidates(server.Store.DB, speechCloneBatch)
	if err != nil {
		server.storageFailure()
		return
	}
	for _, candidate := range candidates {
		select {
		case <-ctx.Done():
			return
		default:
		}
		// Rows are ordered by retry time, so the first future row ends the round.
		if !speechCloneCleanupDue(candidate.RetryAt, now) {
			return
		}
		job, err := speechCloneJobByID(server.Store.DB, candidate.RequestID)
		if err != nil {
			server.storageFailure()
			continue
		}
		server.cleanupSpeechCloneFile(ctx, job)
	}
}

// cleanupSpeechCloneFile performs one delete-file call and records the
// observation. The next retry time is derived here from the attempt count.
func (server *Server) cleanupSpeechCloneFile(ctx context.Context, job speechCloneJob) {
	if job.ProviderFileID == "" {
		return
	}
	now := server.Store.now()
	provider, err := server.cloneProvider(job.UpstreamID)
	if err != nil {
		server.recordSpeechCloneCleanupFailure(job, "upstream credential unavailable", now)
		return
	}
	outcome := provider.deleteFile(ctx, job.ProviderFileID)
	if outcome.Unknown {
		server.recordSpeechCloneCleanupFailure(job, "provider outcome unknown", now)
		return
	}
	if !outcome.OK {
		server.recordSpeechCloneCleanupFailure(job, outcome.Code, now)
		return
	}
	server.recordSpeechCloneFileCleanup(job, true, "", time.Time{})
}

// recordSpeechCloneCleanupFailure schedules the next attempt with the policy
// backoff for the observed attempt count.
func (server *Server) recordSpeechCloneCleanupFailure(job speechCloneJob, code string, now time.Time) {
	next := now.Add(speechCloneRetryDelay(job.SampleFileAttempts + 1))
	server.recordSpeechCloneFileCleanup(job, false, code, next)
}

// deleteSpeechClone is the creator-only deletion use case. The voice's external
// identity is never reused after a definite success; a failed delete leaves the
// voice usable; an unknown delete blocks synthesis until reconciled.
func (server *Server) deleteSpeechClone(principal Principal, tenantID, keyID, operation, requestID string) (map[string]any, string, int) {
	job, code, status := server.speechCloneVisibleJob(principal, tenantID, requestID)
	if code != "" {
		return nil, code, status
	}
	if job.CreatedBy != principal.ID {
		return nil, "not_found", 404
	}
	// A repeated request with the same operation id is a replay of the existing
	// delete attempt, including after a definite failure or unknown outcome. A
	// retry must use a new operation id, which is what lets the provider be
	// called again.
	if job.State == "deleted" || (job.DeleteOperation == operation && (job.State == "deleting" || job.State == "delete_failed" || job.State == "delete_unknown")) {
		projection, err := server.speechCloneReadProjection(requestID)
		if err != nil {
			return nil, "storage_unavailable", 503
		}
		return projection, "", 200
	}
	if job.State == "creation_unknown" {
		return nil, "speech_clone_check_unavailable", 409
	}
	if job.State == "deleting" {
		if job.DeleteOperation == operation {
			projection, err := server.speechCloneReadProjection(requestID)
			if err != nil {
				return nil, "storage_unavailable", 503
			}
			return projection, "", 200
		}
		return nil, "delete_in_progress", 409
	}
	if !speechCloneDeletable(job.State) {
		return nil, "voice_unavailable", 409
	}
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		return nil, "storage_unavailable", 503
	}
	defer transaction.Rollback()
	if _, err := scopedRole(transaction, principal, tenantID); err != nil {
		return nil, "not_found", 404
	}
	exists, usable := consoleKeyAccess(transaction, principal, tenantID, keyID, server.Store.now())
	if !exists || !usable {
		return nil, "unauthorized", 401
	}
	won, err := beginSpeechCloneDeletion(transaction, requestID, operation, server.Store.now())
	if err != nil {
		return nil, "storage_unavailable", 503
	}
	if !won {
		transaction.Rollback()
		current, readErr := server.speechCloneReadProjection(requestID)
		if readErr != nil {
			return nil, "delete_in_progress", 409
		}
		return current, "", 200
	}
	if transaction.Commit() != nil {
		return nil, "storage_unavailable", 503
	}
	provider, err := server.cloneProvider(job.UpstreamID)
	if err != nil {
		server.settleSpeechCloneDeletion(requestID, "delete_unknown", "upstream credential unavailable", server.Store.now())
		return server.speechCloneDeletionResult(requestID)
	}
	outcome := provider.deleteVoice(context.WithoutCancel(context.Background()), job.VoiceID)
	now := server.Store.now()
	switch {
	case outcome.Unknown:
		server.settleSpeechCloneDeletion(requestID, "delete_unknown", "provider outcome unknown", now)
	case !outcome.OK:
		server.settleSpeechCloneDeletion(requestID, "delete_failed", outcome.Code, now)
	default:
		server.settleSpeechCloneDeletion(requestID, "deleted", "", now)
	}
	return server.speechCloneDeletionResult(requestID)
}

func (server *Server) speechCloneDeletionResult(requestID string) (map[string]any, string, int) {
	projection, err := server.speechCloneReadProjection(requestID)
	if err != nil {
		return nil, "storage_unavailable", 503
	}
	return projection, "", 200
}

// checkSpeechClone performs the read-only existence check for an unknown
// creation. A listed voice confirms the creation and unblocks the voice; an
// absent voice never proves failure and leaves the state untouched.
func (server *Server) checkSpeechClone(principal Principal, tenantID, requestID string) (map[string]any, string, int) {
	job, code, status := server.speechCloneVisibleJob(principal, tenantID, requestID)
	if code != "" {
		return nil, code, status
	}
	if job.State != "creation_unknown" {
		return nil, "speech_clone_check_unavailable", 409
	}
	provider, err := server.cloneProvider(job.UpstreamID)
	if err != nil {
		server.recordSpeechCloneCheck(requestID, "failed", "upstream credential unavailable")
	} else {
		ids, outcome := provider.listCloneVoices(context.WithoutCancel(context.Background()))
		switch {
		case outcome.Unknown || !outcome.OK:
			server.recordSpeechCloneCheck(requestID, "failed", firstNonEmpty(outcome.Code, "provider_voice_invalid"))
		case containsString(ids, job.VoiceID):
			server.settleSpeechCloneCheckListed(requestID, server.Store.now())
			server.recordSpeechCloneCheck(requestID, "listed", "")
		default:
			server.recordSpeechCloneCheck(requestID, "absent", "")
		}
	}
	projection, err := server.speechCloneReadProjection(requestID)
	if err != nil {
		return nil, "storage_unavailable", 503
	}
	return projection, "", 200
}

// abandonSpeechClone cancels an accepted creation that no worker has claimed.
func (server *Server) abandonSpeechClone(principal Principal, tenantID, requestID string) (map[string]any, string, int) {
	job, code, status := server.speechCloneVisibleJob(principal, tenantID, requestID)
	if code != "" {
		return nil, code, status
	}
	if job.State != "accepted" {
		return nil, "speech_clone_abandon_unavailable", 409
	}
	won, err := guardSpeechCloneState(server.Store.DB, requestID, "accepted", "failed", "speech_clone_abandoned", server.Store.now())
	if err != nil {
		return nil, "storage_unavailable", 503
	}
	if !won {
		return nil, "speech_clone_abandon_unavailable", 409
	}
	server.discardSpeechCloneSample(requestID)
	server.settleSpeechCloneAbandoned(requestID)
	projection, err := server.speechCloneReadProjection(requestID)
	if err != nil {
		return nil, "storage_unavailable", 503
	}
	return projection, "", 200
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
