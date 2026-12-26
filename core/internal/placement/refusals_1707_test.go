package placement_test

import (
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/placement"
	"github.com/retnd/retnd/core/internal/state"
)

func TestRefusalsForReadsTheLatestRefusalAndWhenItStarted_1707(t *testing.T) {
	art := model.ArtifactID{Set: model.BackupSetID{Source: "production", Set: "pg"}, Name: "a.dump"}
	at := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	refused := func(i int) state.Move {
		return state.Move{
			Artifact: art, DestinationMedium: "offsite", Phase: state.MoveAbandoned,
			Error: placement.OccupiedReasonPrefix + ": detail", CreatedAt: at.Add(time.Duration(i) * 6 * time.Hour),
		}
	}
	other := state.Move{Artifact: art, DestinationMedium: "offsite", Phase: state.MoveAbandoned, Error: "could not verify", CreatedAt: at.Add(-time.Hour)}
	rec := state.Record{Artifact: art}

	got := placement.RefusalsFor(rec, []state.Move{other, refused(0), refused(1), refused(2)})
	if len(got) != 1 || got[0].Medium != "offsite" || !got[0].Since.Equal(at) || got[0].NextStep != placement.OccupiedAdvice {
		t.Fatalf("refusals = %+v, want one on offsite since %s with the advice", got, at)
	}

	rec.Placements = []state.Placement{{Medium: "offsite", Status: state.PlacementActive}}
	if got := placement.RefusalsFor(rec, []state.Move{refused(0)}); len(got) != 0 {
		t.Errorf("a refusal is listed although an ACTIVE copy is on the medium: %+v", got)
	}
}
