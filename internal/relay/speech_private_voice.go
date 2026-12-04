package relay

import (
	"database/sql"
	"errors"
)

// Composition seam between the shared speech entries and the product's
// private-voice capabilities (designed and cloned voices).
//
// Each capability owns its own voice lookup, tenant/creator ownership rule,
// usability rule, provider binding and bound-identifier set behind
// speechPrivateVoiceSource, and its own reconciliation rule behind
// speechReconciliationOwner. The constructors live in the capability's storage
// module. This file owns exactly one thing: which capabilities exist and in
// which order they are consulted. Neither the synthesis entry nor one
// capability branches on another capability's row shape, identifier space or
// reconciliation tables (architecture review: saas_responsibilities).

// speechPrivateVoiceResolution is what a synthesis admission consumes without
// knowing which private-voice capability answered. Code is the capability's own
// availability refusal ("" when usable); the entry maps it to an HTTP status.
type speechPrivateVoiceResolution struct {
	Access        speechVoiceAccess
	UpstreamID    int64
	ProviderModel string
	Code          string
}

// speechPrivateVoiceSource resolves one voice id for one private-voice
// capability. claimed is false when the id is not part of this capability's
// identifier space. When bind is true and the voice is the caller's own, the
// capability re-checks its usability rule and supplies the creation-time
// provider binding through the same method, so the entry never interprets the
// capability's row.
type speechPrivateVoiceSource interface {
	Resolve(transaction *sql.Tx, tenantID, creatorID, voiceID, alias, keyID string, bind bool) (speechPrivateVoiceResolution, bool, error)
	// VoiceIDTaken reports whether this capability already binds voiceID to a
	// local row other than requestID. The identifier-collision rule consults
	// this method instead of reading another capability's table.
	VoiceIDTaken(transaction *sql.Tx, requestID, voiceID string) (bool, error)
}

// speechPrivateVoiceSources lists the private-voice capabilities in routing
// order. Each constructor belongs to the capability's storage module.
func speechPrivateVoiceSources(schema int) []speechPrivateVoiceSource {
	return []speechPrivateVoiceSource{
		speechDesignPrivateVoiceSource(schema),
		speechClonePrivateVoiceSource(schema),
	}
}

// errSpeechPrivateVoiceAmbiguous reports that two private-voice capabilities
// claim the same voice id. Routing refuses the request instead of silently
// preferring one order, so correctness never depends on the two identifier
// spaces being disjoint.
var errSpeechPrivateVoiceAmbiguous = errors.New("voice id claimed by more than one private-voice capability")

// resolveSpeechPrivateVoice asks each private-voice capability in turn and
// returns the single capability that claims the id. No capability's ownership
// or availability rule is re-derived here.
func resolveSpeechPrivateVoice(transaction *sql.Tx, schema int, tenantID, creatorID, voiceID, alias, keyID string, bind bool) (speechPrivateVoiceResolution, error) {
	return resolveSpeechPrivateVoiceWith(transaction, speechPrivateVoiceSources(schema), tenantID, creatorID, voiceID, alias, keyID, bind)
}

// resolveSpeechPrivateVoiceWith applies the directory rule to an explicit
// capability list so the composition can be verified without two real
// capability storages.
func resolveSpeechPrivateVoiceWith(transaction *sql.Tx, sources []speechPrivateVoiceSource, tenantID, creatorID, voiceID, alias, keyID string, bind bool) (speechPrivateVoiceResolution, error) {
	var resolution speechPrivateVoiceResolution
	claimed := false
	for _, source := range sources {
		candidate, ok, err := source.Resolve(transaction, tenantID, creatorID, voiceID, alias, keyID, bind)
		if err != nil {
			return speechPrivateVoiceResolution{}, err
		}
		if !ok {
			continue
		}
		if claimed {
			return speechPrivateVoiceResolution{}, errSpeechPrivateVoiceAmbiguous
		}
		resolution, claimed = candidate, true
	}
	return resolution, nil
}

// speechPrivateVoiceIDTaken reports whether a private-voice capability other
// than requester already binds voiceID to a local row. The collision rule
// lives with the capabilities that own the identifiers, not with a caller
// reading a neighbour's table (architecture review:
// business_rule_ownership).
func speechPrivateVoiceIDTaken(transaction *sql.Tx, sources []speechPrivateVoiceSource, requester speechPrivateVoiceSource, requestID, voiceID string) (bool, error) {
	for _, source := range sources {
		if source == requester {
			continue
		}
		taken, err := source.VoiceIDTaken(transaction, requestID, voiceID)
		if err != nil {
			return false, err
		}
		if taken {
			return true, nil
		}
	}
	return false, nil
}

// speechReconciliationOwner is one private-voice capability's own rule for an
// operator-confirmed reconciliation. The capability decides whether the ledger
// row belongs to it, which charge reason it writes and how the confirmed usage
// lands on its own row; the shared reconciliation entry only sequences the
// transaction and calls the owner (architecture review: saas_responsibilities).
type speechReconciliationOwner interface {
	Owns(transaction *sql.Tx, requestID string) (bool, error)
	ReasonCode() string
	RecordUsage(transaction *sql.Tx, requestID string, characters int64) error
}

// speechReconciliationOwners lists the private-voice capabilities that can own
// a reconciled ledger row. Each constructor belongs to the capability's storage
// module.
func speechReconciliationOwners(schema int) []speechReconciliationOwner {
	return []speechReconciliationOwner{
		speechDesignReconciliationOwner(schema),
		speechCloneReconciliationOwner(schema),
	}
}

// speechReconciliationOwnerFor returns the one private-voice capability that
// owns the ledger row, or nil when the row is a plain synthesis. A row claimed
// by two capabilities is refused as a storage inconsistency.
func speechReconciliationOwnerFor(transaction *sql.Tx, schema int, requestID string) (speechReconciliationOwner, error) {
	return speechReconciliationOwnerFrom(transaction, speechReconciliationOwners(schema), requestID)
}

// speechReconciliationOwnerFrom applies the owner rule to an explicit
// capability list so the composition can be verified without two real
// capability storages.
func speechReconciliationOwnerFrom(transaction *sql.Tx, owners []speechReconciliationOwner, requestID string) (speechReconciliationOwner, error) {
	var owner speechReconciliationOwner
	for _, candidate := range owners {
		owns, err := candidate.Owns(transaction, requestID)
		if err != nil {
			return nil, err
		}
		if !owns {
			continue
		}
		if owner != nil {
			return nil, errSpeechPrivateVoiceAmbiguous
		}
		owner = candidate
	}
	return owner, nil
}
