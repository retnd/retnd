package revalidate

import (
	"fmt"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

func deletedRecords1707(t *testing.T, n int) []state.Record {
	t.Helper()
	set, err := model.NewBackupSetID("production", "postgres-primary")
	if err != nil {
		t.Fatal(err)
	}
	out := make([]state.Record, n)
	for i := range out {
		id, err := model.NewArtifactID(set, fmt.Sprintf("aaa-deleted-%03d.dump", i))
		if err != nil {
			t.Fatal(err)
		}
		out[i] = state.Record{
			Artifact: id, State: "COMPLETE", DeletedByRetention: true,
			Placements: []state.Placement{{Medium: state.MediumLocal, Status: state.PlacementGone}},
		}
	}
	return out
}

func TestDeletedBackupsDoNotStarveTheLiveOnesInEverySelector_1707(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	live := copyDue(t, "live.dump", "COMPLETE", timePtr(now.Add(-300*time.Hour)), now)
	cfg := scrubCfg
	cfg.MaxPerCycle = 5
	records := append(deletedRecords1707(t, 55), live)
	changed := map[model.ArtifactID]time.Time{records[0].Artifact: now.Add(-time.Hour)}

	if got := SelectDue(records, cfg, now); len(got) != 1 || got[0].Artifact != live.Artifact {
		t.Fatalf("SelectDue = %v, want only the live copy", names(got))
	}
	if got := SelectDueChangedFirst(records, cfg, now, changed); len(got) != 1 || got[0].Artifact != live.Artifact {
		t.Fatalf("SelectDueChangedFirst = %v, want only the live copy", names(got))
	}
	if got := SelectEligible(records); len(got) != 1 || got[0].Artifact != live.Artifact {
		t.Fatalf("SelectEligible = %v, want only the live copy", names(got))
	}
	if OthersDue(deletedRecords1707(t, 55), cfg, now, nil) {
		t.Fatal("OthersDue counted deleted backups as work waiting")
	}
}
