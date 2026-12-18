package snapshotretention

import (
	"strings"
	"testing"

	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

// TestADeleteWhoseSlotHolderIsNotInTheLookupIsRefused is the case the
// review of #1709 found in plan: under selection: additional a Delete
// rests on the newer snapshot that took its slot, and Apply re-reads that
// snapshot's run only when the Delete carries its run id. A slot holder
// missing from the lookup left the Delete with no run id, so it went
// through unchecked. It can only happen when the inputs are already
// inconsistent, which is the moment a delete path has to refuse.
func TestADeleteWhoseSlotHolderIsNotInTheLookupIsRefused(t *testing.T) {
	set, err := model.NewBackupSetID("prod", "db")
	if err != nil {
		t.Fatalf("NewBackupSetID: %v", err)
	}
	holder, err := model.NewArtifactID(set, "snap-newer")
	if err != nil {
		t.Fatalf("NewArtifactID: %v", err)
	}
	planned := Verdict{Run: "run-older", Snapshot: "snap-older", Set: set, Action: Delete, Reason: "no tier selects it"}
	byManifest := map[string]state.SnapshotRun{"snap-older": {RunID: "run-older", SnapshotID: "snap-older"}}

	got := bindSlotHolder(planned, &holder, byManifest)
	if got.Action != Refuse {
		t.Fatalf("bindSlotHolder = %s (%s, DisplacedBy %q), want REFUSE: nothing could re-check the snapshot that took its slot", got.Action, got.Reason, got.DisplacedBy)
	}
	if !strings.Contains(got.Reason, "snap-newer") {
		t.Errorf("the refusal does not name the snapshot that took the slot: %s", got.Reason)
	}
}

// TestASlotHolderInTheLookupIsBoundToItsRun is the other half: the run id
// Apply re-reads is the slot holder's, and the Delete stays a Delete.
func TestASlotHolderInTheLookupIsBoundToItsRun(t *testing.T) {
	set, err := model.NewBackupSetID("prod", "db")
	if err != nil {
		t.Fatalf("NewBackupSetID: %v", err)
	}
	holder, err := model.NewArtifactID(set, "snap-newer")
	if err != nil {
		t.Fatalf("NewArtifactID: %v", err)
	}
	planned := Verdict{Run: "run-older", Snapshot: "snap-older", Set: set, Action: Delete, Reason: "no tier selects it"}
	byManifest := map[string]state.SnapshotRun{"snap-newer": {RunID: "run-newer", SnapshotID: "snap-newer"}}

	got := bindSlotHolder(planned, &holder, byManifest)
	if got.Action != Delete || got.DisplacedBy != "run-newer" {
		t.Errorf("bindSlotHolder = %s, DisplacedBy %q, want DELETE bound to run-newer", got.Action, got.DisplacedBy)
	}
}
