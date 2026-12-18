package snapshotretention_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/snapshotretention"
	"github.com/retnd/retnd/core/internal/state"
)

type lastKnownGoodFailingCatalog struct {
	*state.Journal
	failing *atomic.Bool
}

func (c lastKnownGoodFailingCatalog) LastKnownGoodSnapshot(ctx context.Context, setUUID string) (state.SnapshotRun, error) {
	if c.failing.Load() {
		return state.SnapshotRun{}, errors.New("the catalog went away")
	}
	return c.Journal.LastKnownGoodSnapshot(ctx, setUUID)
}

func TestApplyReportsWhatItDeletedWhenTheCatalogFailsMidPass_1711(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-midpass")
	repo := newFakeRepository()
	var failing atomic.Bool
	repo.onDelete = func(backupengine.SnapshotID) { failing.Store(true) }
	p := snapshotretention.Pruner{Catalog: lastKnownGoodFailingCatalog{Journal: j, failing: &failing}, Repository: repo}

	plan, err := p.Decide(ctx, pruneNow, bs)
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if got := deletes(plan); !reflect.DeepEqual(got, manifests("d2", "d3", "d4")) {
		t.Fatalf("the plan deletes %v, want d2, d3 and d4", got)
	}

	applied, err := p.Apply(ctx, pruneNow, bs, plan)
	if err != nil {
		t.Fatalf("Apply = %v, want the verdicts of a pass that deleted d4 before the catalog failed", err)
	}
	if got := repo.deletedIDs(); !reflect.DeepEqual(got, manifests("d4")) {
		t.Fatalf("the repository removed %v, want only d4", got)
	}
	if got := deletes(applied); !reflect.DeepEqual(got, manifests("d4")) {
		t.Errorf("the applied plan still says it deleted %v, want only d4", got)
	}
	for _, v := range applied {
		if v.Run != "run-d2" && v.Run != "run-d3" {
			continue
		}
		if v.Action != snapshotretention.Refuse || v.DisplacedBy != "" || v.HoldReason == "" {
			t.Errorf("%s is %s displaced by %q with hold %q, want a REFUSE with a hold reason and no displaced_by", v.Run, v.Action, v.DisplacedBy, v.HoldReason)
		}
	}
	rows := runStates(t, j, bs.UUID)
	if rows["run-d4"].Phase != state.PhaseDeleted {
		t.Errorf("run-d4 is %s, want DELETED", rows["run-d4"].Phase)
	}
	for _, id := range []string{"run-d2", "run-d3"} {
		if rows[id].Phase == state.PhaseDeleted || rows[id].DeleteRequestedAt != nil {
			t.Errorf("%s is %s with intent %v, want it untouched", id, rows[id].Phase, rows[id].DeleteRequestedAt)
		}
	}
}

func TestApplyDoesNotBookALostManifestAsARetentionDelete_1711(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-lost")
	repo := newFakeRepository()
	p := snapshotretention.Pruner{Catalog: j, Repository: repo}

	plan, err := p.Decide(ctx, pruneNow, bs)
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	repo.missing[backupengine.SnapshotID("m-d3")] = true

	applied, err := p.Apply(ctx, pruneNow, bs, plan)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if got := repo.deletedIDs(); !reflect.DeepEqual(got, manifests("d2", "d4")) {
		t.Errorf("the repository removed %v, want d2 and d4 and nothing for the lost d3", got)
	}
	for _, v := range applied {
		if v.Run != "run-d3" {
			continue
		}
		if v.Action == snapshotretention.Delete {
			t.Errorf("run-d3 is reported as a delete retention made, want it refused: its manifest was lost, not deleted")
		}
		if !strings.Contains(v.Reason, "m-d3") {
			t.Errorf("the reason %q does not name the lost manifest m-d3", v.Reason)
		}
	}
	row := runStates(t, j, bs.UUID)["run-d3"]
	if row.Phase == state.PhaseDeleted || row.DeleteRequestedAt != nil {
		t.Errorf("run-d3 is %s with intent %v, want it left for reconciliation as it was", row.Phase, row.DeleteRequestedAt)
	}
}
