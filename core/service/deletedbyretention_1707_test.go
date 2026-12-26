package service

import (
	"context"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

func TestABackupRetentionDeletedTellsOneStoryEverywhere_1707(t *testing.T) {
	set, err := model.NewBackupSetID("production", "postgres-primary")
	if err != nil {
		t.Fatal(err)
	}
	id, err := model.NewArtifactID(set, "old.dump")
	if err != nil {
		t.Fatal(err)
	}
	rec := state.Record{
		Artifact: id, State: "COMPLETE", DeletedByRetention: true,
		Placements: []state.Placement{{Medium: state.MediumLocal, Status: state.PlacementGone}},
	}
	a := toServiceArtifact(rec, mediumsConfig(t), noConfiguredSets())

	if !a.DeletedByRetention || a.Quarantined || a.QuarantineIrrecoverable {
		t.Fatalf("service artifact = %+v, want deleted by retention and neither quarantined nor lost", a)
	}
	if !ArtifactWire(a).DeletedByRetention {
		t.Fatal("the API wire form lost deleted_by_retention")
	}

	item, err := (&BackupService{}).planManyItem(context.Background(), a, "")
	if err != nil {
		t.Fatal(err)
	}
	if item.Status != RecoverManyDeletedByRetention || item.Message != DeletedByRetentionSentence {
		t.Fatalf("recover --set row = %q %q, want its own status and the shared sentence", item.Status, item.Message)
	}
	totals := totalsOf([]RecoverManyItem{item})
	if totals.DeletedByRetention != 1 || totals.Unrecoverable != 0 || totals.Failed != 0 || totals.Skipped != 0 {
		t.Fatalf("totals = %+v, want it counted on its own line and nowhere else", totals)
	}
	if !strings.HasPrefix(DeletedByRetentionSentence, "deleted by retention") || strings.Contains(DeletedByRetentionSentence, "lost:") {
		t.Fatalf("sentence = %q", DeletedByRetentionSentence)
	}
}
