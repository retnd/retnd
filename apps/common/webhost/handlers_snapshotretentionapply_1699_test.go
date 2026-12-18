package webhost

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/service"
)

func applySnapshotRetention(t *testing.T, router http.Handler, source, set, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/backup-sets/"+source+"/"+set+"/snapshot-retention/apply", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	attachValidCSRF(req)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestSnapshotRetentionPreview_CarriesThePlanTheApplyNames_1699(t *testing.T) {
	tr := newOperationsTestRouter(t, alwaysPassGate{})
	snapshotsOf(tr.backend).retention = service.SnapshotRetentionPreview{
		GeneratedAt: time.Date(2026, 9, 12, 12, 0, 0, 0, time.UTC), PlanID: "snapplan_1", ExpiresAt: time.Date(2026, 9, 12, 12, 10, 0, 0, time.UTC),
		ConfigRevision: "cfg_1", InventoryRevision: "inv_1", KeepCount: 2, DeleteCount: 3,
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/backup-sets/production/uploads-tree/snapshot-retention", nil)
	rec := httptest.NewRecorder()
	tr.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body: %s", rec.Code, rec.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	for key, want := range map[string]any{"plan_id": "snapplan_1", "config_revision": "cfg_1", "inventory_revision": "inv_1", "keep_count": float64(2), "delete_count": float64(3)} {
		if got[key] != want {
			t.Errorf("%s = %v, want %v", key, got[key], want)
		}
	}
	if got["expires_at"] == nil || got["expires_at"] == "" {
		t.Error("the preview carries no expires_at")
	}
}

func TestApplySnapshotRetention_AppliesThePlanItNames_1699(t *testing.T) {
	tr := newOperationsTestRouter(t, alwaysPassGate{})
	snapshotsOf(tr.backend).applied = service.SnapshotRetentionPreview{
		PlanID: "snapplan_1", OperationID: "op_1", KeepCount: 2, DeleteCount: 3,
		Verdicts: []service.SnapshotRetentionVerdict{{RunID: "run-d4", SnapshotID: "m-d4", Action: "DELETE", Reason: "r", DisplacedBy: "run-d1"}},
	}
	rec := applySnapshotRetention(t, tr.router, "production", "uploads-tree", `{"plan_id":"snapplan_1"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body: %s", rec.Code, rec.Body.String())
	}
	var got struct {
		PlanID      string `json:"plan_id"`
		OperationID string `json:"operation_id"`
		Verdicts    []struct {
			RunID  string `json:"run_id"`
			Action string `json:"action"`
		} `json:"verdicts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.PlanID != "snapplan_1" || got.OperationID != "op_1" || len(got.Verdicts) != 1 || got.Verdicts[0].Action != "DELETE" {
		t.Errorf("response %+v, want the applied plan with its operation and verdicts", got)
	}
	last := snapshotsOf(tr.backend).lastApply
	if last.PlanID != "snapplan_1" || last.Source != "production" || last.Set != "uploads-tree" || last.Actor != "alice" {
		t.Errorf("the backend was handed %+v, want the plan, the routed set and the session actor", last)
	}
}

func TestApplySnapshotRetention_IsGatedAndNeedsCSRF_1699(t *testing.T) {
	path := "/api/v1/backup-sets/production/uploads-tree/snapshot-retention/apply"

	shut := newOperationsTestRouter(t, NotYetImplementedGate{})
	rec := applySnapshotRetention(t, shut.router, "production", "uploads-tree", `{"plan_id":"snapplan_1"}`)
	if rec.Code != http.StatusForbidden || errorCodeOf(t, rec) != "DESTRUCTIVE_OPERATIONS_DISABLED" {
		t.Errorf("a shut gate: %d %s, want 403 DESTRUCTIVE_OPERATIONS_DISABLED", rec.Code, rec.Body.String())
	}
	if got := snapshotsOf(shut.backend).lastApply; got.PlanID != "" {
		t.Errorf("a refused apply reached the backend with %+v", got)
	}

	open := newOperationsTestRouter(t, alwaysPassGate{})
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"plan_id":"snapplan_1"}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	open.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("no CSRF token: %d, want 403", rec.Code)
	}
	if got := snapshotsOf(open.backend).lastApply; got.PlanID != "" {
		t.Errorf("an apply without CSRF reached the backend with %+v", got)
	}
}

func TestApplySnapshotRetention_MapsEveryRefusalToItsOwnCode_1699(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"stale", service.ErrRetentionPlanStale, http.StatusConflict, "RETENTION_PLAN_STALE"},
		{"busy", service.ErrRetentionApplyBusy, http.StatusConflict, "RETENTION_APPLY_BUSY"},
		{"unknown plan", service.ErrRetentionPlanNotFound, http.StatusNotFound, "RETENTION_PLAN_NOT_FOUND"},
		{"unknown set", service.ErrBackupSetNotFound, http.StatusNotFound, "BACKUP_SET_NOT_FOUND"},
		{"artifact set", service.ErrSnapshotRestoreUnsupported, http.StatusBadRequest, "BACKUP_SET_NOT_INCREMENTAL"},
		{"engine off", service.ErrIncrementalEngineDisabled, http.StatusConflict, "INCREMENTAL_ENGINE_DISABLED"},
		{"wrong set", service.ErrInvalidRequest, http.StatusBadRequest, "INVALID_REQUEST"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := newOperationsTestRouter(t, alwaysPassGate{})
			snapshotsOf(tr.backend).errOnApplyPlan = tc.err
			rec := applySnapshotRetention(t, tr.router, "production", "uploads-tree", `{"plan_id":"snapplan_1"}`)
			if rec.Code != tc.status || errorCodeOf(t, rec) != tc.code {
				t.Errorf("%d %s, want %d %s", rec.Code, rec.Body.String(), tc.status, tc.code)
			}
		})
	}
}

func TestApplySnapshotRetention_RefusesAMalformedBody_1699(t *testing.T) {
	tr := newOperationsTestRouter(t, alwaysPassGate{})
	rec := applySnapshotRetention(t, tr.router, "production", "uploads-tree", `{not json`)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
	if got := snapshotsOf(tr.backend).lastApply; got.PlanID != "" || got.Source != "" {
		t.Errorf("a malformed body reached the backend with %+v", got)
	}
}
