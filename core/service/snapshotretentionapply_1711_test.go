package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/obs"
	"github.com/retnd/retnd/core/internal/state"
)

type snapshotLastKnownGoodFailing struct {
	*state.Journal
	failing *atomic.Bool
}

func (j snapshotLastKnownGoodFailing) LastKnownGoodSnapshot(ctx context.Context, setUUID string) (state.SnapshotRun, error) {
	if j.failing.Load() {
		return state.SnapshotRun{}, errors.New("the catalog went away")
	}
	return j.Journal.LastKnownGoodSnapshot(ctx, setUUID)
}

func failTheCatalogAfterTheFirstDelete(svc *BackupService, engine *snapshotApplyEngine) {
	var failing atomic.Bool
	svc.state.Load().inner.Journal = snapshotLastKnownGoodFailing{Journal: svc.journal, failing: &failing}
	engine.onDelete = func() { failing.Store(true) }
}

func snapshotApplyLines(t *testing.T, stream *bytes.Buffer, event string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, raw := range strings.Split(strings.TrimSpace(stream.String()), "\n") {
		if raw == "" {
			continue
		}
		var line map[string]any
		if err := json.Unmarshal([]byte(raw), &line); err != nil {
			t.Fatalf("a log line is not JSON: %q: %v", raw, err)
		}
		if line["event"] == event {
			out = append(out, line)
		}
	}
	return out
}

func TestSnapshotRetention_ACatalogFailureMidApplyReportsWhatWasDeletedAndHoldsTheRest_1711(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	failTheCatalogAfterTheFirstDelete(svc, engine)
	ctx := context.Background()
	plan, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatalf("SnapshotRetention: %v", err)
	}
	other, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatalf("SnapshotRetention: %v", err)
	}

	applied, err := svc.ApplySnapshotRetentionPlan(ctx, snapshotApplyRequest(plan))
	if err != nil {
		t.Fatalf("ApplySnapshotRetentionPlan = %v, want the partial result: a delete already happened", err)
	}
	if got := engine.deletedIDs(); !reflect.DeepEqual(got, wantDeleted("d4")) {
		t.Fatalf("the repository removed %v, want only d4", got)
	}
	if applied.DeleteCount != 1 {
		t.Errorf("the applied plan says %d deleted, want 1", applied.DeleteCount)
	}
	for _, v := range applied.Verdicts {
		switch v.RunID {
		case "run-d4":
			if v.Action != "DELETE" {
				t.Errorf("run-d4 was deleted and is reported as %s", v.Action)
			}
		case "run-d3", "run-d2":
			if v.Action != "REFUSE" || v.DisplacedBy != "" {
				t.Errorf("%s never got deleted and is reported as %s displaced by %q, want REFUSE with no displaced_by", v.RunID, v.Action, v.DisplacedBy)
			}
		}
	}

	op, err := svc.GetOperation(ctx, applied.OperationID)
	if err != nil {
		t.Fatalf("GetOperation: %v", err)
	}
	if op.Status != "completed" {
		t.Errorf("the operation is %q (%s), want completed with a summary of what was deleted", op.Status, op.Result)
	}
	var summary struct {
		DeletedRuns []string `json:"deleted_runs"`
		RefusedRuns []string `json:"refused_runs"`
	}
	if err := json.Unmarshal([]byte(op.Result), &summary); err != nil {
		t.Fatalf("the operation result %q is not a summary: %v", op.Result, err)
	}
	sort.Strings(summary.RefusedRuns)
	if !reflect.DeepEqual(summary.DeletedRuns, []string{"run-d4"}) || !reflect.DeepEqual(summary.RefusedRuns, []string{"run-d2", "run-d3"}) {
		t.Errorf("the summary lists deleted %v and refused %v, want [run-d4] and [run-d2 run-d3]", summary.DeletedRuns, summary.RefusedRuns)
	}

	if _, err := svc.ApplySnapshotRetentionPlan(ctx, snapshotApplyRequest(other)); !errors.Is(err, ErrRetentionPlanNotFound) {
		t.Errorf("another plan for the set after a pass that deleted = %v, want ErrRetentionPlanNotFound", err)
	}
}

func TestSnapshotRetention_EveryApplyAttemptWritesOneCatalogedEvent_1711(t *testing.T) {
	const event = "snapshot_retention_apply"
	cases := []struct {
		name    string
		prepare func(t *testing.T, svc *BackupService, engine *snapshotApplyEngine)
		result  string
		outcome string
		deleted float64
		refused float64
	}{
		{"applied", func(*testing.T, *BackupService, *snapshotApplyEngine) {}, "success", "applied", 3, 0},
		{"partial", func(_ *testing.T, svc *BackupService, engine *snapshotApplyEngine) {
			failTheCatalogAfterTheFirstDelete(svc, engine)
		}, "warn", "partial", 1, 2},
		{"refused as stale", func(t *testing.T, svc *BackupService, _ *snapshotApplyEngine) {
			recordApplyRun(t, svc, "late", snapshotApplyNow.Add(-time.Hour))
		}, "warn", "refused", 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, engine := openSnapshotApplyService(t)
			var stream bytes.Buffer
			svc.logger = obs.New(&stream, obs.LevelInfo)
			ctx := context.Background()
			plan, err := svc.SnapshotRetention(ctx, snapshotSetID)
			if err != nil {
				t.Fatalf("SnapshotRetention: %v", err)
			}
			tc.prepare(t, svc, engine)
			_, _ = svc.ApplySnapshotRetentionPlan(ctx, snapshotApplyRequest(plan))

			lines := snapshotApplyLines(t, &stream, event)
			if len(lines) != 1 {
				t.Fatalf("%d %s lines, want exactly one per apply attempt; stream: %s", len(lines), event, stream.String())
			}
			got := lines[0]
			if got["result"] != tc.result || got["outcome"] != tc.outcome || got["deleted"] != tc.deleted || got["refused"] != tc.refused {
				t.Errorf("line %v, want result %s, outcome %s, deleted %v, refused %v", got, tc.result, tc.outcome, tc.deleted, tc.refused)
			}
			if got["backup_set"] != snapshotSetID || got["plan_id"] != plan.PlanID || got["actor"] != "alice" {
				t.Errorf("line %v, want the set, the plan and the actor on it", got)
			}
			for _, old := range []string{"snapshot_retention_deleted", "snapshot_retention_delete_refused"} {
				if n := len(snapshotApplyLines(t, &stream, old)); n != 0 {
					t.Errorf("%d uncatalogued %s lines, want none", n, old)
				}
			}
		})
	}
}

func tickEveryCall() {
	var ticks time.Duration
	now = func() time.Time {
		ticks++
		return snapshotApplyNow.Add(ticks * time.Second)
	}
}

func TestSnapshotRetention_ArtifactPreviewsDoNotEvictAnOperatorsSnapshotPlan_1711(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	tickEveryCall()
	ctx := context.Background()
	plan, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatalf("SnapshotRetention: %v", err)
	}
	for i := 0; i < maxRetentionPlans+6; i++ {
		if _, err := svc.PreviewRetention(ctx, "production", "postgres-primary"); err != nil {
			t.Fatalf("PreviewRetention: %v", err)
		}
	}
	if _, err := svc.ApplySnapshotRetentionPlan(ctx, snapshotApplyRequest(plan)); err != nil {
		t.Fatalf("the snapshot plan was pushed out by artifact previews: %v", err)
	}
	if len(engine.deletedIDs()) != 3 {
		t.Errorf("the repository removed %v, want three", engine.deletedIDs())
	}
}

func TestSnapshotRetention_SnapshotPlansAreBoundedOnTheirOwn_1711(t *testing.T) {
	svc, _ := openSnapshotApplyService(t)
	tickEveryCall()
	ctx := context.Background()
	first, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatalf("SnapshotRetention: %v", err)
	}
	var last SnapshotRetentionPreview
	for i := 0; i < maxRetentionPlans+6; i++ {
		if last, err = svc.SnapshotRetention(ctx, snapshotSetID); err != nil {
			t.Fatalf("SnapshotRetention: %v", err)
		}
	}
	svc.retentionMu.Lock()
	held := len(svc.retentionPlans)
	svc.retentionMu.Unlock()
	if held > maxRetentionPlans {
		t.Errorf("%d plans held, want at most %d", held, maxRetentionPlans)
	}
	if _, err := svc.ApplySnapshotRetentionPlan(ctx, snapshotApplyRequest(first)); !errors.Is(err, ErrRetentionPlanNotFound) {
		t.Errorf("the oldest plan after the cap = %v, want ErrRetentionPlanNotFound", err)
	}
	if _, err := svc.ApplySnapshotRetentionPlan(ctx, snapshotApplyRequest(last)); err != nil {
		t.Errorf("the newest plan: %v", err)
	}
}

func TestSnapshotRetentionWire_AlwaysCarriesBothCounts_1711(t *testing.T) {
	raw, err := json.Marshal(SnapshotRetentionWire(SnapshotRetentionPreview{}))
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	for _, key := range []string{"keep_count", "delete_count"} {
		if v, ok := got[key]; !ok || v != float64(0) {
			t.Errorf("%s = %v (present %v), want an explicit 0 in %s", key, v, ok, raw)
		}
	}
}
