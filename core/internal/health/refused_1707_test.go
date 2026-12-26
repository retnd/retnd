package health

import (
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/state"
)

func refusedMove(artifact, medium string, since time.Time) state.Move {
	return state.Move{
		Artifact:          mustArtifact(artifact),
		DestinationMedium: medium,
		DestinationKey:    "retnd/" + artifact,
		Phase:             state.MoveAbandoned,
		Error:             "the destination key is taken by an object this journal has no record of. That object may be the only copy of an older backup.",
		CreatedAt:         since,
		UpdatedAt:         since,
	}
}

func TestARefusedOffsiteCopyTurnsAHealthySetDegradedAndStaysOneSteadyState_1707(t *testing.T) {
	now := time.Now().UTC()
	records := freshSet(now)

	control := ComputeBackupSetHealth(testSet, records, nil, PlacementEvidence{}, day, BackupSetInputs{}, now)
	if control.State != Healthy {
		t.Fatalf("control State = %s (%s), want %s", control.State, control.Reason, Healthy)
	}

	since := now.Add(-30 * time.Hour)
	got := ComputeBackupSetHealth(testSet, records, nil, PlacementEvidence{
		Refused: []state.Move{refusedMove("nightly.dump", "cold_offsite", since)},
	}, day, BackupSetInputs{}, now)

	if got.State != Degraded {
		t.Fatalf("State = %s (%s), want %s: the local copy is the only one and the set reads as if nothing needed attention", got.State, got.Reason, Degraded)
	}
	if got.Placement.RefusedCopies != 1 {
		t.Errorf("Placement.RefusedCopies = %d, want 1", got.Placement.RefusedCopies)
	}
	if got.Placement.OldestRefusedAge == nil || *got.Placement.OldestRefusedAge < 30*time.Hour {
		t.Errorf("Placement.OldestRefusedAge = %v, want the age of the first refusal (30h), not of the latest", got.Placement.OldestRefusedAge)
	}
	if !strings.Contains(got.Reason, "only one") || !strings.Contains(got.Reason, "only copy of an older backup") {
		t.Errorf("Reason = %q, want it to say the local copy is the only one and carry the move's own reason", got.Reason)
	}
	if got.Placement.FailedMoves != 0 || got.Placement.OpenMoves != 0 {
		t.Errorf("a refusal was counted as an open or failing move: %+v", got.Placement)
	}

	later := ComputeBackupSetHealth(testSet, records, nil, PlacementEvidence{
		Refused: []state.Move{refusedMove("nightly.dump", "cold_offsite", since)},
	}, day, BackupSetInputs{}, now.Add(12*time.Hour))
	if later.State != got.State || later.Placement.RefusedCopies != got.Placement.RefusedCopies {
		t.Errorf("twelve hours later (two more refusals) the set reads %s with %d refused, want the same steady %s with %d",
			later.State, later.Placement.RefusedCopies, got.State, got.Placement.RefusedCopies)
	}
}

func TestARefusalDoesNotSoftenAWorseVerdict_1707(t *testing.T) {
	now := time.Now().UTC()
	stale := []state.Record{rec("nightly.dump", "COMPLETE", now.AddDate(0, 0, -30), now.AddDate(0, 0, -30))}
	got := ComputeBackupSetHealth(testSet, stale, nil, PlacementEvidence{
		Refused: []state.Move{refusedMove("nightly.dump", "cold_offsite", now.Add(-time.Hour))},
	}, day, BackupSetInputs{}, now)
	if got.State == Healthy || got.State == Degraded && strings.Contains(got.Reason, "offsite") {
		t.Errorf("State = %s (%s): a refusal replaced the explanation of a worse state", got.State, got.Reason)
	}
}
