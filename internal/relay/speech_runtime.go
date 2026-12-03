package relay

// speechRuntime is the single owner of the speech capability's mutable runtime
// state: the audio retention loop and the per-upstream system-voice cache.
// Server holds exactly one speech component, mirroring the dedicated
// videoPollWorker component on main, instead of exposing unrelated speech state
// as loose fields (architecture review: state_ownership). The cache and the
// worker keep their own internal synchronisation; no caller reaches into
// another capability's state.
type speechRuntime struct {
	retention speechRetentionWorker
	voices    speechVoiceCache
}
