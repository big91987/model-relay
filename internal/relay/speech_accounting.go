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

// speechStopCharge is the accounting owner's complete decision for a stop that
// received a provider receipt: whether a charge entry exists and, when it does,
// its exact characters, amounts, reason and evidence. The stop use case hands
// this plan to storage, which writes it verbatim (design §3.2, §5.2).
type speechStopCharge struct {
	Characters int64
	Cost       int64
	Fee        int64
	Reason     string
	Evidence   string
}

// speechStopChargeFor derives the stop charge entry from one provider receipt
// and the snapshotted character rates. A stop without a receipt returns nil:
// the fee stays unknown instead of being presented as zero (design D-7).
func speechStopChargeFor(usage *int64, costRate, feeRate int64) (*speechStopCharge, error) {
	if usage == nil {
		return nil, nil
	}
	cost, fee, err := speechChargeAmountsFor(*usage, costRate, feeRate)
	if err != nil {
		return nil, err
	}
	return &speechStopCharge{Characters: *usage, Cost: cost, Fee: fee, Reason: "speech_stopped", Evidence: "provider_usage_characters"}, nil
}

// Clone-creation charge reasons. The preview-character receipt and the optional
// configured per-voice price are always distinct entries, and the reconciliation
// entry is written by the shared operator path.
const (
	speechCloneDemoReason      = "speech_clone_demo"
	speechCloneVoiceFeeReason  = "speech_clone_voice_fee"
	speechCloneReconcileReason = "speech_clone_reconciliation"
)

// speechCloneCharge is one planned charge entry for a created voice. Storage
// writes it verbatim: the accounting owner alone decides the ordinal, amounts,
// reason and evidence literals.
type speechCloneCharge struct {
	Ordinal    int
	Cost       int64
	Fee        int64
	Characters int64
	Reason     string
	Evidence   string
}

// speechCloneChargePlan is the accounting owner's complete decision for one
// creation settlement: the entries to write and the admission's pending flag. A
// provider character receipt is charged with the snapshotted character rates; an
// absent receipt leaves the fee pending (never a confirmed zero). A configured
// voice price is a second, always-known entry.
type speechCloneChargePlan struct {
	Charges []speechCloneCharge
	Pending int
}

func speechCloneChargesFor(usage *int64, voicePrice *int64, costRate, feeRate int64) (speechCloneChargePlan, error) {
	plan := speechCloneChargePlan{}
	if usage != nil {
		cost, fee, err := speechChargeAmountsFor(*usage, costRate, feeRate)
		if err != nil {
			return plan, err
		}
		plan.Charges = append(plan.Charges, speechCloneCharge{
			Ordinal:    1,
			Cost:       cost,
			Fee:        fee,
			Characters: *usage,
			Reason:     speechCloneDemoReason,
			Evidence:   "provider_usage_characters",
		})
	} else {
		plan.Pending = 1
	}
	if voicePrice != nil {
		ordinal := 1
		if usage != nil {
			ordinal = 2
		}
		plan.Charges = append(plan.Charges, speechCloneCharge{
			Ordinal:  ordinal,
			Fee:      *voicePrice,
			Reason:   speechCloneVoiceFeeReason,
			Evidence: "configured_voice_price",
		})
	}
	return plan, nil
}

// Voice-design charge reasons. The preview-character receipt and the optional
// configured per-voice design price are always distinct entries; the
// reconciliation entry is written by the shared operator path.
const (
	speechDesignPreviewReason   = "speech_design_preview"
	speechDesignVoiceFeeReason  = "speech_design_voice_fee"
	speechDesignReconcileReason = "speech_design_reconciliation"
)

// speechDesignChargesFor derives the design settlement plan from one provider
// character receipt and the optional configured per-voice design price. An
// absent receipt leaves the preview-character fee pending (never a confirmed
// zero); a configured price is a second, always-known entry.
func speechDesignChargesFor(usage *int64, voicePrice *int64, costRate, feeRate int64) (speechDesignChargePlan, error) {
	plan := speechDesignChargePlan{}
	if usage != nil {
		cost, fee, err := speechChargeAmountsFor(*usage, costRate, feeRate)
		if err != nil {
			return plan, err
		}
		plan.Charges = append(plan.Charges, speechDesignChargeEntry{
			Ordinal:    1,
			Cost:       cost,
			Fee:        fee,
			Characters: *usage,
			Reason:     speechDesignPreviewReason,
			Evidence:   "provider_usage_characters",
		})
	} else {
		plan.Pending = 1
	}
	if voicePrice != nil {
		ordinal := 1
		if usage != nil {
			ordinal = 2
		}
		plan.Charges = append(plan.Charges, speechDesignChargeEntry{
			Ordinal:  ordinal,
			Fee:      *voicePrice,
			Reason:   speechDesignVoiceFeeReason,
			Evidence: "configured_voice_price",
		})
	}
	return plan, nil
}

// speechOperationFingerprint is the canonical idempotency fingerprint. It
// includes the capability namespace, alias, voice, the text digest (never the
// text) and the normalized parameters. The streamed entry uses its own
// namespace so an operation id claimed by one entry can never replay the other.
func speechOperationFingerprint(alias, voiceID, text string, params speechParams) []byte {
	return speechOperationFingerprintFor(false, alias, voiceID, text, params)
}

func speechOperationFingerprintFor(stream bool, alias, voiceID, text string, params speechParams) []byte {
	namespace := "speech.synthesis:"
	if stream {
		namespace = "speech.stream:"
	}
	canonical, _ := canonicalSpeechParams(params)
	return digest(namespace + alias + ":" + voiceID + ":" + string(speechTextDigest(text)) + ":" + canonical)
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
		"error_code":           row.ProviderCode,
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
