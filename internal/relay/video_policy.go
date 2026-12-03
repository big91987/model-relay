package relay

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"strconv"
	"strings"

	"golang.org/x/image/webp"
)

// Video task policy (architecture review: business_rule_ownership). This file
// owns the frozen local contract of the video capability: the capability
// metadata the catalog projects, the schema level the capability needs, input
// validation, authorized-model/grant/tenant-active rules, candidate binding,
// mode derivation, canonical parameters, first-frame sniffing, the content
// digest, and the create/cancel lifecycle interpretation. None of these rules
// touch http.Request or http.ResponseWriter; the handlers in video_api.go
// only adapt transport to these functions, and the worker in video_worker.go
// reuses digest and the adapter seam. Persistence lives in video_store.go.

// videoKindSchema is the schema level that introduces the video kind domain
// (video_schema.go performs the migration and the storage contract probes).
// The API surface gate, the configuration write gate and the poll worker all
// read this single owner instead of re-declaring the number (architecture
// review round 2: business_rule_ownership).
const videoKindSchema = 6

// Frozen input limits (design §6, shared verbatim by controlled tests):
const (
	videoPromptLimit    = 7000 // Unicode code points
	videoDurationMin    = 4    // seconds, inclusive
	videoDurationMax    = 15   // seconds, inclusive
	videoResolutions    = "480P|768P|2K"
	videoImageMaxBytes  = 30 << 20 // 30 MiB
	videoUploadEnvelope = 31 << 20 // image plus multipart overhead
	videoSideMin        = 256
	videoSideMax        = 5760
	videoRatioMin       = 0.4
	videoRatioMax       = 2.5
)

// kindCapabilities reports the management-plane capability metadata the
// console catalog projects per model kind: which wire protocol the kind
// speaks, whether it streams tokens, and which tenant rate unit applies. The
// video branch is the video capability contract — the MiniMax v2
// management-plane protocol, no token stream, no token rate unit, whose fee
// stays unknown until a verified source exists (R8); chat and embeddings
// speak the gateway's token protocol. The catalog projection reads this table
// instead of embedding the rules (architecture review round 2:
// business_rule_ownership).
func kindCapabilities(kind string) (protocol string, stream bool, rateUnit any) {
	switch kind {
	case endpointVideo:
		return "minimax.video.v2", false, nil
	case endpointSpeech:
		return "minimax.speech.v2", false, "micro_usd_per_million_characters"
	default:
		return "chat.completions", true, "micro_usd_per_million_tokens"
	}
}

// kindTenantRateProjection selects the tenant rate group the catalog
// publishes for a kind: speech publishes the character rate only, token kinds
// the token rates only. The unused group is null instead of a misleading
// zero, so the transport does not encode the per-kind rate rule itself.
func kindTenantRateProjection(kind string, input, output, characters *int64) (*int64, *int64, *int64) {
	if kind == endpointSpeech {
		return nil, nil, characters
	}
	return input, output, nil
}

// kindRateUnit is the price unit string the finance endpoints publish for a
// kind. It derives from the one kind-capability table instead of re-declaring
// the per-kind rule, so the catalog and the finance lists cannot diverge
// (architecture review: business_rule_ownership). Video is not priced yet and
// keeps the token label the console already returned.
func kindRateUnit(kind string) string {
	_, _, rateUnit := kindCapabilities(kind)
	if unit, ok := rateUnit.(string); ok {
		return unit
	}
	return "micro_usd_per_million_tokens"
}

// videoCreateContext detaches the provider create call from the HTTP request
// context (architecture review round 2: gateway_request_lifecycle). A client
// disconnect must never decide the create outcome: the provider may already
// have accepted the task, so the call finishes on its own adapter budget
// (videoCreateTimeout) and the row settles to the real provider result —
// queryable after a refresh — instead of being parked as create_unknown by
// our own client's cancellation.
func videoCreateContext(requestContext context.Context) context.Context {
	return context.WithoutCancel(requestContext)
}

// videoShutdownInterrupt is the owned interpretation of a cancelled provider
// call in the poll loop (architecture review round 2:
// gateway_request_lifecycle): process shutdown is not a provider verdict, so
// the task keeps its state and the annotation names the interruption instead
// of storing transport text. An empty result means the context was not
// cancelled and the caller must interpret the provider error itself.
func videoShutdownInterrupt(ctx context.Context) string {
	if ctx.Err() == nil {
		return ""
	}
	return "worker shutdown interrupted the provider call; state preserved"
}

// VideoTaskInput is the use-case input of a submission; the transport layer
// decodes JSON into it and policy validates it as a whole.
type VideoTaskInput struct {
	Alias         string `json:"alias"`
	Prompt        string `json:"prompt"`
	Duration      *int   `json:"duration"`
	Resolution    string `json:"resolution"`
	Ratio         string `json:"ratio"`
	GenerateAudio *bool  `json:"generate_audio"`
	ImageID       string `json:"image_id"`
}

// canonicalVideoParams builds the stored/fingerprinted params JSON: only the
// provided keys, sorted by the encoder, so equal inputs always fingerprint
// equal regardless of client field order.
func canonicalVideoParams(input VideoTaskInput) (string, error) {
	params := map[string]any{}
	if input.Duration != nil {
		params["duration"] = *input.Duration
	}
	if input.Resolution != "" {
		params["resolution"] = input.Resolution
	}
	if input.Ratio != "" {
		params["ratio"] = input.Ratio
	}
	if input.GenerateAudio != nil {
		params["generate_audio"] = *input.GenerateAudio
	}
	encoded, err := json.Marshal(params)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

// videoTaskMode derives the stored input type from the submission: an image
// reference means first-frame generation, otherwise pure text-to-video.
func videoTaskMode(input VideoTaskInput) string {
	if input.ImageID != "" {
		return "first_frame"
	}
	return "text_to_video"
}

// validateVideoInput applies the frozen local contract to the decoded input
// plus the referenced first-frame record loaded by the caller from the
// storage owner (nil when the submission is pure text-to-video or the
// reference is unreadable). It returns a field-level dictionary code so the
// client can point at the exact field, and a rejected input never touches a
// provider (AC-2.1).
func validateVideoInput(input VideoTaskInput, referenced *videoImageRecord) string {
	if !validAlias(input.Alias) {
		return "invalid_model"
	}
	if runes := len([]rune(input.Prompt)); runes < 1 || runes > videoPromptLimit {
		return "invalid_prompt"
	}
	if input.Duration != nil && (*input.Duration < videoDurationMin || *input.Duration > videoDurationMax) {
		return "invalid_duration"
	}
	if input.Resolution != "" && !validResolution(input.Resolution) {
		return "invalid_resolution"
	}
	if input.Ratio != "" && !validVideoRatio(input.Ratio) {
		return "invalid_ratio"
	}
	if input.ImageID != "" {
		if referenced == nil || referenced.tenantID == "" {
			return "invalid_image_reference"
		}
		// The stored values were validated at upload; a stored row outside the
		// frozen contract must still refuse the submission.
		if referenced.format != "jpeg" && referenced.format != "png" && referenced.format != "webp" || referenced.bytes < 1 || referenced.bytes > videoImageMaxBytes {
			return "invalid_image_reference"
		}
		if referenced.width < videoSideMin || referenced.width > videoSideMax || referenced.height < videoSideMin || referenced.height > videoSideMax {
			return "invalid_image_reference"
		}
		ratio := float64(referenced.width) / float64(referenced.height)
		if ratio < videoRatioMin || ratio > videoRatioMax {
			return "invalid_image_reference"
		}
	}
	return ""
}

func validResolution(value string) bool {
	switch value {
	case "480P", "768P", "2K":
		return true
	}
	return false
}

// validVideoRatio checks the documented "W:H" shape; the value set itself is
// decided by the provider and lands in the failure mapping.
func validVideoRatio(value string) bool {
	parts := strings.Split(value, ":")
	if len(parts) != 2 {
		return false
	}
	for _, part := range parts {
		if part == "" || len(part) > 9 {
			return false
		}
		for _, character := range part {
			if character < '0' || character > '9' {
				return false
			}
		}
		if number, err := strconv.Atoi(part); err != nil || number < 1 {
			return false
		}
	}
	return true
}

// videoCandidate binds one enabled candidate upstream for the alias: highest
// priority wins, ties take the smaller upstream id. There is no automatic
// failover (decision D-5) — the correction path is a new operation.
func videoCandidate(transaction *sql.Tx, alias string) (int64, string, bool) {
	var upstreamID int64
	var remoteModel string
	err := transaction.QueryRow("SELECT c.upstream_id,c.remote_model FROM route_candidates c JOIN upstream u ON u.id=c.upstream_id WHERE c.alias=? AND c.enabled=1 AND u.enabled=1 AND length(u.token)>0 ORDER BY c.priority DESC,c.upstream_id ASC LIMIT 1", alias).Scan(&upstreamID, &remoteModel)
	return upstreamID, remoteModel, err == nil
}

// videoAuthorizedModel verifies the alias is an enabled kind=video model this
// tenant is granted (R1); the client-side catalog filter is never the border.
func videoAuthorizedModel(transaction *sql.Tx, tenantID, alias string) (bool, string) {
	var count int
	if err := transaction.QueryRow("SELECT count(*) FROM models WHERE alias=? AND enabled=1 AND kind='"+endpointVideo+"'", alias).Scan(&count); err != nil {
		return false, "storage_unavailable"
	}
	if count != 1 {
		var anyKind string
		_ = transaction.QueryRow("SELECT kind FROM models WHERE alias=?", alias).Scan(&anyKind)
		if anyKind != "" {
			return false, "model_not_video"
		}
		return false, "invalid_model"
	}
	var granted int
	if err := transaction.QueryRow("SELECT count(*) FROM tenant_model_grants WHERE tenant_id=? AND alias=?", tenantID, alias).Scan(&granted); err != nil {
		return false, "storage_unavailable"
	}
	if granted != 1 {
		return false, "model_forbidden"
	}
	var active bool
	if err := transaction.QueryRow("SELECT active FROM tenants WHERE id=?", tenantID).Scan(&active); err != nil {
		return false, "invalid_model"
	}
	if !active {
		return false, "tenant_paused"
	}
	return true, ""
}

// videoDigest hex-encodes the SHA-256 of image or artifact bytes; it backs
// the dedup key and the artifact byte-consistency assertion (AC-7.3).
func videoDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// sniffVideoImage identifies an uploaded first frame by magic bytes (never the
// client MIME) and decodes its dimensions: jpeg/png via the standard library,
// webp via the locked golang.org/x/image module (decision D-6).
func sniffVideoImage(data []byte) (string, int, int, error) {
	if len(data) < 12 {
		return "", 0, 0, errors.New("image too small to identify")
	}
	var dimensions image.Config
	var format string
	switch {
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}):
		config, err := jpeg.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return "", 0, 0, err
		}
		dimensions, format = config, "jpeg"
	case bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}):
		config, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return "", 0, 0, err
		}
		dimensions, format = config, "png"
	case bytes.HasPrefix(data, []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		config, err := webp.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return "", 0, 0, err
		}
		dimensions, format = config, "webp"
	default:
		return "", 0, 0, errors.New("unsupported image format")
	}
	return format, dimensions.Width, dimensions.Height, nil
}
