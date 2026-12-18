package webhost

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/service"
)

func TestSnapshotRetentionResponses_AlwaysCarryBothCounts_1711(t *testing.T) {
	tr := newOperationsTestRouter(t, alwaysPassGate{})
	snapshotsOf(tr.backend).retention = service.SnapshotRetentionPreview{PlanID: "snapplan_1"}
	snapshotsOf(tr.backend).applied = service.SnapshotRetentionPreview{PlanID: "snapplan_1", OperationID: "op_1"}

	preview := httptest.NewRecorder()
	tr.router.ServeHTTP(preview, httptest.NewRequest(http.MethodGet, "/api/v1/backup-sets/production/uploads-tree/snapshot-retention", nil))
	applied := applySnapshotRetention(t, tr.router, "production", "uploads-tree", `{"plan_id":"snapplan_1"}`)

	for name, rec := range map[string]*httptest.ResponseRecorder{"preview": preview, "apply": applied} {
		var got map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("%s: decode %s: %v", name, rec.Body.String(), err)
		}
		for _, key := range []string{"keep_count", "delete_count"} {
			if v, ok := got[key]; !ok || v != float64(0) {
				t.Errorf("%s: %s = %v (present %v), want an explicit 0 in %s", name, key, v, ok, rec.Body.String())
			}
		}
	}
}

func TestApplySnapshotRetention_ASessionThatDisconnectsCannotCutTheApplyShort_1711(t *testing.T) {
	tr := newOperationsTestRouter(t, alwaysPassGate{})
	ctx, disconnect := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodPost, "/api/v1/backup-sets/production/uploads-tree/snapshot-retention/apply", strings.NewReader(`{"plan_id":"snapplan_1"}`)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	attachValidCSRF(req)
	disconnect()

	rec := httptest.NewRecorder()
	tr.router.ServeHTTP(rec, req)

	fx := snapshotsOf(tr.backend)
	if fx.lastApply.PlanID != "snapplan_1" {
		t.Fatalf("the apply never reached the backend (status %d: %s)", rec.Code, rec.Body.String())
	}
	if fx.applyContextErr != nil {
		t.Errorf("the backend was handed a context that was already %v, want one a disconnect cannot cancel", fx.applyContextErr)
	}
}
