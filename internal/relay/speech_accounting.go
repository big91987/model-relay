package relay

import (
	"strconv"
	"time"
)

// Speech character accounting (design §5): the character charge rule and the
// response projection. The character admission adapter and the reservation
// monetary rule live with the gateway's admission owner in accounting.go
// (admitCharacterReservation/reservationFee); this file never implements a
// second limit loop, never derives an admission fee, never touches token
// admission or request_attempts, and holds no SQL: statements live in
// speech_store.go.

type speechPrice struct {
	ID         string
	Upstream   int64
	CostRate   int64 // micro-USD per million characters
	TenantRate int64
}

// speechChargeAmountsFor applies the character charge rule to a confirmed
// count and the snapshotted cost/tenant rates. Storage only writes the amounts
// this rule computes.
func speechChargeAmountsFor(characters, costRate, feeRate int64) (cost, fee int64, err error) {
	cost, err = microCharge(characters, 0, costRate, 0)
	if err != nil {
		return 0, 0, err
	}
	fee, err = microCharge(characters, 0, feeRate, 0)
	return cost, fee, err
}

// speechOperationFingerprint is the canonical idempotency fingerprint. It
// includes the capability namespace, alias, voice, the text digest (never the
// text) and the normalized parameters.
func speechOperationFingerprint(alias, voiceID, text string, params speechParams) []byte {
	canonical, _ := canonicalSpeechParams(params)
	return digest("speech.synthesis:" + alias + ":" + voiceID + ":" + string(speechTextDigest(text)) + ":" + canonical)
}

// speechProjection renders the generation response (design §3.2). Token
// fields are deliberately absent: speech usage is characters only.
func speechProjection(row speechSynthesisRow, state string, now time.Time, feeStatus string, cost, fee *int64) map[string]any {
	audioState := row.AudioState
	if audioState == "ready" && speechAudioExpired(row, now) {
		audioState = "expired"
	}
	value := map[string]any{
		"request_id":           row.RequestID,
		"state":                state,
		"voice_id":             row.VoiceID,
		"voice_name":           row.VoiceName,
		"usage_unit":           "characters",
		"usage_characters":     speechUsageConfirmed(row.UsageCharacters),
		"audio_state":          audioState,
		"audio_format":         row.AudioFormat,
		"audio_bytes":          row.AudioBytes,
		"fee_status":           feeStatus,
		"text_characters":      row.TextCharacters,
		"confirmed_characters": row.ConfirmedChars,
	}
	if row.RetainedUntil != nil {
		value["retained_until"] = *row.RetainedUntil
	} else {
		value["retained_until"] = nil
	}
	if cost != nil {
		value["cost_micro_usd"] = formatMicro(*cost)
	} else {
		value["cost_micro_usd"] = nil
	}
	if fee != nil {
		value["fee_micro_usd"] = formatMicro(*fee)
	} else {
		value["fee_micro_usd"] = nil
	}
	return value
}

func formatMicro(value int64) string {
	return strconv.FormatInt(value, 10)
}
