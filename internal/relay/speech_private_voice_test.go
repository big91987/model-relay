package relay

import (
	"database/sql"
	"errors"
	"strings"
	"testing"
)

// The private-voice directory is deliberately capability-agnostic: it asks
// each capability's own resolver and refuses an id claimed twice. These fakes
// pin the composition rule without building two capability storages.

type fakePrivateVoiceSource struct {
	claimed    bool
	resolution speechPrivateVoiceResolution
	sawBind    bool
	idTaken    bool
}

func (source *fakePrivateVoiceSource) Resolve(transaction *sql.Tx, tenantID, creatorID, voiceID, alias, keyID string, bind bool) (speechPrivateVoiceResolution, bool, error) {
	source.sawBind = bind
	return source.resolution, source.claimed, nil
}

func (source *fakePrivateVoiceSource) VoiceIDTaken(transaction *sql.Tx, requestID, voiceID string) (bool, error) {
	return source.idTaken, nil
}

func TestSpeechPrivateVoiceDirectoryRoutesPerCapability(t *testing.T) {
	design := &fakePrivateVoiceSource{claimed: true, resolution: speechPrivateVoiceResolution{Access: speechVoiceOwned, UpstreamID: 7, ProviderModel: "speech-2.6-hd"}}
	clone := &fakePrivateVoiceSource{}
	resolution, err := resolveSpeechPrivateVoiceWith(nil, []speechPrivateVoiceSource{design, clone}, "tenant", "creator", "design-voice", "voice", "key", true)
	if err != nil {
		t.Fatalf("design route: %v", err)
	}
	if resolution.Access != speechVoiceOwned || resolution.UpstreamID != 7 || resolution.ProviderModel != "speech-2.6-hd" {
		t.Fatalf("design resolution not forwarded: %+v", resolution)
	}
	if !design.sawBind || !clone.sawBind {
		t.Fatalf("bind must be offered to every capability: design=%v clone=%v", design.sawBind, clone.sawBind)
	}

	clone.claimed = true
	clone.resolution = speechPrivateVoiceResolution{Access: speechVoiceOwned, UpstreamID: 9, ProviderModel: "clone-model"}
	design.claimed = false
	resolution, err = resolveSpeechPrivateVoiceWith(nil, []speechPrivateVoiceSource{design, clone}, "tenant", "creator", "clone-voice", "voice", "key", true)
	if err != nil || resolution.UpstreamID != 9 || resolution.ProviderModel != "clone-model" {
		t.Fatalf("clone route: %+v %v", resolution, err)
	}

	clone.claimed = false
	resolution, err = resolveSpeechPrivateVoiceWith(nil, []speechPrivateVoiceSource{design, clone}, "tenant", "creator", "system-voice", "voice", "key", true)
	if err != nil || resolution.Access != speechVoiceSystem {
		t.Fatalf("system voice must stay unclaimed: %+v %v", resolution, err)
	}
}

func TestSpeechPrivateVoiceDirectoryRefusesDoubleClaim(t *testing.T) {
	// A collision is an inconsistency, not a precedence decision: two
	// capabilities claiming the same id must be refused rather than resolved by
	// list order, so routing never assumes disjoint identifier spaces.
	design := &fakePrivateVoiceSource{claimed: true, resolution: speechPrivateVoiceResolution{Access: speechVoiceOwned}}
	clone := &fakePrivateVoiceSource{claimed: true, resolution: speechPrivateVoiceResolution{Access: speechVoiceOwned}}
	if _, err := resolveSpeechPrivateVoiceWith(nil, []speechPrivateVoiceSource{design, clone}, "tenant", "creator", "shared-id", "voice", "key", true); !errors.Is(err, errSpeechPrivateVoiceAmbiguous) {
		t.Fatalf("double claim must be refused: %v", err)
	}
}

// TestSpeechPrivateVoiceIDCollisionStaysBehindCapabilities pins the collision
// rule the architecture review required: the capability creating a design asks
// the directory, which consults each other capability's own row set. It never
// reads another capability's table itself, and the caller's own capability is
// not treated as a collision.
func TestSpeechPrivateVoiceIDCollisionStaysBehindCapabilities(t *testing.T) {
	design := &fakePrivateVoiceSource{idTaken: true}
	clone := &fakePrivateVoiceSource{}
	// The design capability is the requester, so its own binding is excluded;
	// only the clone capability is asked.
	taken, err := speechPrivateVoiceIDTaken(nil, []speechPrivateVoiceSource{design, clone}, design, "request", "voice")
	if err != nil || taken {
		t.Fatalf("requester's own identifier must not count as a collision: taken=%v err=%v", taken, err)
	}

	clone.idTaken = true
	taken, err = speechPrivateVoiceIDTaken(nil, []speechPrivateVoiceSource{design, clone}, design, "request", "voice")
	if err != nil || !taken {
		t.Fatalf("another capability's binding must be a collision: taken=%v err=%v", taken, err)
	}
}

type fakeReconciliationOwner struct {
	owns     bool
	reason   string
	recorded int64
}

func (owner *fakeReconciliationOwner) Owns(transaction *sql.Tx, requestID string) (bool, error) {
	return owner.owns, nil
}

func (owner *fakeReconciliationOwner) ReasonCode() string { return owner.reason }

func (owner *fakeReconciliationOwner) RecordUsage(transaction *sql.Tx, requestID string, characters int64) error {
	owner.recorded = characters
	return nil
}

func TestSpeechReconciliationOwnerStaysBehindCapability(t *testing.T) {
	plainDesign := &fakeReconciliationOwner{owns: false}
	design := &fakeReconciliationOwner{owns: true, reason: speechDesignReconcileReason}
	clone := &fakeReconciliationOwner{owns: false}
	owner, err := speechReconciliationOwnerFrom(nil, []speechReconciliationOwner{design, clone}, "request")
	if err != nil || owner != design {
		t.Fatalf("design owner not selected: %v %v", owner, err)
	}
	if err := owner.RecordUsage(nil, "request", 12); err != nil || design.recorded != 12 {
		t.Fatalf("design owner must write its own usage: %d %v", design.recorded, err)
	}

	design.owns, clone.owns = false, true
	clone.reason = speechCloneReconcileReason
	owner, err = speechReconciliationOwnerFrom(nil, []speechReconciliationOwner{design, clone}, "request")
	if err != nil || owner != clone {
		t.Fatalf("clone owner not selected: %v %v", owner, err)
	}

	design.owns, clone.owns = false, false
	if owner, err := speechReconciliationOwnerFrom(nil, []speechReconciliationOwner{plainDesign, design, clone}, "request"); err != nil || owner != nil {
		t.Fatalf("plain synthesis must have no capability owner: %v %v", owner, err)
	}

	design.owns, clone.owns = true, true
	if _, err := speechReconciliationOwnerFrom(nil, []speechReconciliationOwner{design, clone}, "request"); !errors.Is(err, errSpeechPrivateVoiceAmbiguous) {
		t.Fatalf("double-owned row must be refused: %v", err)
	}
}

// TestSpeechPrivateVoiceRoutingStaysBehindCapabilities pins the boundary the
// architecture review required: the shared speech entry and its reconciliation
// writer never name a private-voice capability, read its table or re-derive its
// ownership/availability rule. Each capability owns that behind its own
// resolver and reconciliation owner.
func TestSpeechPrivateVoiceRoutingStaysBehindCapabilities(t *testing.T) {
	store := readRelaySource(t, "speech_store.go")
	for _, marker := range []string{"speechDesignExists", "speechCloneJobExists", "speechDesignVoiceOwnershipFor", "speechCloneVoiceOwnership", "UPDATE speech_designs", "UPDATE speech_clone_jobs", "speechDesignReconcileReason", "speechCloneReconcileReason", "speech_designs", "markDesignSynthesisSources"} {
		if strings.Contains(store, marker) {
			t.Fatalf("shared speech entry must not own private-voice discrimination: found %q", marker)
		}
	}
	directory := readRelaySource(t, "speech_private_voice.go")
	for _, marker := range []string{"speechDesignPrivateVoiceSource", "speechClonePrivateVoiceSource", "speechDesignReconciliationOwner", "speechCloneReconciliationOwner", "errSpeechPrivateVoiceAmbiguous"} {
		if !strings.Contains(directory, marker) {
			t.Fatalf("private-voice directory must expose %q", marker)
		}
	}
	for _, name := range []string{"speech_design_store.go", "speech_clone_store.go"} {
		source := readRelaySource(t, name)
		for _, marker := range []string{"speechPrivateVoiceSource", "speechReconciliationOwner", "VoiceIDTaken"} {
			if !strings.Contains(source, marker) {
				t.Fatalf("%s must implement its own %q", name, marker)
			}
		}
	}
	// Each capability answers the collision and projection questions from its
	// own rows; neither reaches into the other's table.
	if design := readRelaySource(t, "speech_design_store.go"); strings.Contains(design, "speech_clone_jobs") {
		t.Fatalf("design store must not read the clone capability's rows")
	}
}
