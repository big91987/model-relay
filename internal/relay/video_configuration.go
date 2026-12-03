package relay

// Video model configuration application use case (design §4.2, R1/R2, AC-1.4).
// A video route write must bind every candidate to one provider and, for
// Seedance, to the fixed remote model. Deciding that needs two owners: the
// storage owner supplies each referenced upstream's declared provider, and the
// policy owner (videoConfiguredRouteCode) applies the frozen rule. This file is
// the single operation that composes them, so neither the configuration
// transport nor the service-import path sequences a provider read with the rule
// itself (architecture review: saas_responsibilities). The operation never
// consults availability facts (enabled flags, upstream state, credentials):
// those decide whether a stored configuration can carry traffic later, and the
// submission path asks that different question (R1, §4.2).

// videoModelWriteCandidate is one candidate exactly as a model write submits
// it: the referenced upstream and the remote model being configured. It is the
// transport-neutral input of the write-side video gate.
type videoModelWriteCandidate struct {
	upstreamID  int64
	remoteModel string
}

// videoModelWriteGate is the single owning operation of the write-side video
// configuration gate. It loads each candidate's declared provider through the
// storage owner and asks the policy owner whether the whole configuration may
// be stored, returning a field-level dictionary code ("" when accepted). The
// route editor and the service import both call this operation; a rejection
// leaves the store untouched.
func videoModelWriteGate(store *Store, candidates []videoModelWriteCandidate) string {
	configured := make([]videoConfiguredCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		provider, err := store.upstreamProvider(candidate.upstreamID)
		if err != nil {
			return "storage_unavailable"
		}
		configured = append(configured, videoConfiguredCandidate{remoteModel: candidate.remoteModel, provider: provider})
	}
	return videoConfiguredRouteCode(configured)
}
