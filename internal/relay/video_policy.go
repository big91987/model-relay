package relay

import (
	"bytes"
	"context"
	"crypto/sha256"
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
// metadata the catalog projects, input validation, authorized-model/grant/
// tenant-active rules, candidate binding, mode derivation, canonical
// parameters, first-frame sniffing, the content digest, and the create/cancel
// lifecycle interpretation. None of these rules touch http.Request,
// http.ResponseWriter or storage: the handlers in video_api.go only adapt
// transport, the worker in video_worker.go only schedules and calls the
// adapter seam, and every statement lives in video_store.go / video_schema.go.
// The storage milestone constants are declared in video_schema.go
// (architecture review round 3: dependency_direction).

// Video providers. A provider is a property of the upstream (address,
// credential and video protocol belong together); the task stores the resolved
// provider so a later upstream edit never rewrites an in-flight task.
const (
	videoProviderMinimax  = "minimax"
	videoProviderSeedance = "seedance"
	// seedanceModel is the only remote model the Seedance provider may use
	// (R2). It is never rewritten silently and never comes from the client.
	seedanceModel = "doubao-seedance-2-0-260128"
)

// Frozen input limits (design §6, shared verbatim by controlled tests). The
// values are provider-specific: MiniMax keeps its original v2 contract and
// Seedance uses the Ark Seedance 2.0 contract.
const (
	minimaxPromptLimit  = 7000     // Unicode code points
	seedancePromptLimit = 12000    // transport-safe cap; official suggestion is ~500 hanzi
	videoDurationMin    = 4        // seconds, inclusive
	videoDurationMax    = 15       // seconds, inclusive
	videoImageMaxBytes  = 30 << 20 // 30 MiB
	videoUploadEnvelope = 31 << 20 // image plus multipart overhead
	minimaxSideMin      = 256
	minimaxSideMax      = 5760
	seedanceSideMin     = 300
	seedanceSideMax     = 6000
	videoRatioMin       = 0.4
	videoRatioMax       = 2.5
)

var (
	minimaxResolutions  = []string{"480P", "768P", "2K"}
	seedanceResolutions = []string{"480p", "720p", "1080p", "4k"}
	seedanceRatios      = []string{"16:9", "4:3", "1:1", "3:4", "9:16", "21:9", "adaptive"}
)

// validVideoProvider reports whether the value is one of the two supported
// providers. The empty string means "not declared" and is resolved to MiniMax
// by the callers, matching the legacy upgrade default.
func validVideoProvider(provider string) bool {
	return provider == videoProviderMinimax || provider == videoProviderSeedance
}

// videoPromptLimitFor returns the provider's transport prompt cap.
func videoPromptLimitFor(provider string) int {
	if provider == videoProviderSeedance {
		return seedancePromptLimit
	}
	return minimaxPromptLimit
}

// videoSideBounds returns the provider's first-frame side bounds.
func videoSideBounds(provider string) (int, int) {
	if provider == videoProviderSeedance {
		return seedanceSideMin, seedanceSideMax
	}
	return minimaxSideMin, minimaxSideMax
}

// kindCapabilities reports the management-plane capability metadata the
// console catalog projects per model kind: which wire protocol the kind
// speaks, whether it streams tokens, and which tenant rate unit applies. The
// video branch is provider specific — the MiniMax v2 or Ark Seedance v2
// management-plane protocol, no token stream, no token rate unit, whose fee
// stays unknown until a verified source exists (R6); chat and embeddings
// speak the gateway's token protocol. The catalog projection reads this table
// instead of embedding the rules (architecture review round 2:
// business_rule_ownership).
func kindCapabilities(kind, provider string) (protocol string, stream bool, rateUnit any) {
	switch kind {
	case endpointVideo:
		if provider == videoProviderSeedance {
			return "seedance.video.v2", false, nil
		}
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
	// The rate unit is provider independent (video is unpriced and returns
	// nil), so the empty provider is sufficient to select the MiniMax video
	// branch.
	_, _, rateUnit := kindCapabilities(kind, "")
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
// reference is unreadable). The provider is the one resolved from the model's
// enabled candidates, so MiniMax and Seedance values never cross (R4). It
// returns a field-level dictionary code so the client can point at the exact
// field, and a rejected input never touches a provider (AC-2.1, AC-3.1).
func validateVideoInput(input VideoTaskInput, referenced *videoImageRecord, provider string) string {
	if !validAlias(input.Alias) {
		return "invalid_model"
	}
	if provider == "" {
		provider = videoProviderMinimax
	}
	if runes := len([]rune(input.Prompt)); runes < 1 || runes > videoPromptLimitFor(provider) {
		return "invalid_prompt"
	}
	if input.Duration != nil && (*input.Duration < videoDurationMin || *input.Duration > videoDurationMax) {
		return "invalid_duration"
	}
	if input.Resolution != "" && !validResolution(provider, input.Resolution) {
		return "invalid_resolution"
	}
	if input.Ratio != "" && !validVideoRatio(provider, input.Ratio) {
		return "invalid_ratio"
	}
	if input.ImageID != "" {
		if referenced == nil || referenced.tenantID == "" {
			return "invalid_image_reference"
		}
		// The stored values were validated at upload against the provider
		// selected then; a submission must still honor the provider of the
		// final model (R4).
		if referenced.format != "jpeg" && referenced.format != "png" && referenced.format != "webp" || referenced.bytes < 1 || referenced.bytes > videoImageMaxBytes {
			return "invalid_image_reference"
		}
		sideMin, sideMax := videoSideBounds(provider)
		if referenced.width < int64(sideMin) || referenced.width > int64(sideMax) || referenced.height < int64(sideMin) || referenced.height > int64(sideMax) {
			return "image_dimensions_invalid"
		}
		ratio := float64(referenced.width) / float64(referenced.height)
		if ratio < videoRatioMin || ratio > videoRatioMax {
			return "image_ratio_invalid"
		}
	}
	return ""
}

func validResolution(provider, value string) bool {
	options := minimaxResolutions
	if provider == videoProviderSeedance {
		options = seedanceResolutions
	}
	for _, option := range options {
		if option == value {
			return true
		}
	}
	return false
}

// validVideoRatio checks the provider's documented ratio domain: MiniMax
// accepts the "W:H" shape (the value set itself is decided by the provider and
// lands in the failure mapping), Seedance accepts only its fixed enum.
func validVideoRatio(provider, value string) bool {
	if provider == videoProviderSeedance {
		for _, option := range seedanceRatios {
			if option == value {
				return true
			}
		}
		return false
	}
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

// videoRoute is the resolved submission target: the winning candidate plus
// the provider every enabled candidate must share.
type videoRoute struct {
	upstreamID  int64
	remoteModel string
	provider    string
}

// videoCandidateRow is one usable route candidate as the storage owner loads
// it: the upstream it runs through, the remote model, and the provider the
// upstream declares. The rule below interprets this fact set; the type itself
// carries no storage shape.
type videoCandidateRow struct {
	upstreamID  int64
	remoteModel string
	provider    string
}

// videoAuthorizationFacts is the stored fact set the authorized-model rule
// decides on. It carries no decision of its own.
type videoAuthorizationFacts struct {
	videoModelCount int
	anyKind         string
	granted         int
	active          bool
}

// videoCandidateCode is the single owner of the per-candidate provider rule
// (R1/R2): the provider must be supported, and Seedance must use the fixed
// remote model that never comes from the client. The model editor, the
// service import and the route resolution all call this function instead of
// restating the comparison (architecture review round 3:
// business_rule_ownership).
func videoCandidateCode(provider, remoteModel string) string {
	if !validVideoProvider(provider) {
		return "invalid_video_provider"
	}
	if provider == videoProviderSeedance && remoteModel != seedanceModel {
		return "invalid_seedance_model"
	}
	return ""
}

// videoConfiguredCandidate is one candidate exactly as a route write submits
// it: the upstream's declared provider and the remote model being configured.
// It is deliberately a different fact set from videoCandidateRow: a write
// decides on the configuration being stored, while submission resolves over
// the usable set (enabled candidate, enabled upstream, stored credential).
type videoConfiguredCandidate struct {
	remoteModel string
	provider    string
}

// videoAgreeOnProvider is the single owner of the binding rule's provider
// agreement: a non-empty candidate set must name exactly one provider. The
// caller decides which candidate set the question applies to — the usable set
// at submission, the submitted configuration at write time — so the rule
// itself implies no availability, priority or winner semantics.
func videoAgreeOnProvider(providers []string) (string, string) {
	if len(providers) == 0 {
		return "", "route_candidate_required"
	}
	provider := providers[0]
	for _, other := range providers[1:] {
		if other != provider {
			return "", "mixed_video_providers"
		}
	}
	return provider, ""
}

// videoRouteFor applies the frozen binding rule to the usable candidates the
// storage owner loaded: every candidate must be individually valid and all
// must agree on one provider. The highest priority wins (the storage owner
// returns them in priority order), ties take the smaller upstream id; there is
// no automatic failover (decision D-5) — the correction path is a new
// operation. The returned code is a field-level dictionary code; "" means
// success. A mixed or misconfigured model is refused here, at the server
// boundary, even if it was written before the configuration checks existed
// (AC-1.4).
func videoRouteFor(candidates []videoCandidateRow) (videoRoute, string) {
	providers := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		if code := videoCandidateCode(candidate.provider, candidate.remoteModel); code != "" {
			return videoRoute{}, code
		}
		providers = append(providers, candidate.provider)
	}
	provider, code := videoAgreeOnProvider(providers)
	if code != "" {
		return videoRoute{}, code
	}
	return videoRoute{upstreamID: candidates[0].upstreamID, remoteModel: candidates[0].remoteModel, provider: provider}, ""
}

// videoConfiguredRouteCode applies the same frozen rules to the configuration
// being written rather than to the usable set submission resolves over: every
// submitted candidate must be individually valid and the whole configuration
// must name exactly one provider (R1/R2, AC-1.4). Enabled flags, upstream
// state and credentials are deliberately not consulted — those decide whether
// a candidate can carry traffic later, and a stored configuration may gain a
// credential before submission. Routing the write gate through videoRouteFor
// would make it answer the submission question with a caller-built subset of
// facts and let the two gates drift.
func videoConfiguredRouteCode(candidates []videoConfiguredCandidate) string {
	providers := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		if code := videoCandidateCode(candidate.provider, candidate.remoteModel); code != "" {
			return code
		}
		providers = append(providers, candidate.provider)
	}
	_, code := videoAgreeOnProvider(providers)
	return code
}

// videoCatalogProviderOf projects the provider a video model can truthfully
// advertise: exactly one provider across its usable candidates, and for
// Seedance all enabled candidates must use the fixed model. Anything else
// projects the empty provider so the console never offers an ambiguous or
// misconfigured route (AC-1.3/1.4).
func videoCatalogProviderOf(candidates []videoCandidateRow) string {
	route, code := videoRouteFor(candidates)
	if code != "" {
		return ""
	}
	return route.provider
}

// videoAuthorizedModel applies the authorized-model rule to the facts the
// storage owner loaded (R1): the alias must be an enabled kind=video model
// this tenant is granted, and the tenant must be active. The client-side
// catalog filter is never the border.
func videoAuthorizedModel(facts videoAuthorizationFacts) (bool, string) {
	if facts.videoModelCount != 1 {
		if facts.anyKind != "" {
			return false, "model_not_video"
		}
		return false, "invalid_model"
	}
	if facts.granted != 1 {
		return false, "model_forbidden"
	}
	if !facts.active {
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
