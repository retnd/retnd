package webhost

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/retnd/retnd/core/service"
)

func TestSnapshotRetentionPreviewCarriesTheRestorePointRead_1844(t *testing.T) {
	tr := newOperationsTestRouter(t, alwaysPassGate{})
	snapshotsOf(tr.backend).retention = service.SnapshotRetentionPreview{PlanID: "snapplan_1", RestorePointRead: "Before the first delete, m-d0 is read in full."}

	rec := httptest.NewRecorder()
	tr.router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/backup-sets/production/uploads-tree/snapshot-retention", nil))

	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	if got["restore_point_read"] != "Before the first delete, m-d0 is read in full." {
		t.Errorf("restore_point_read = %v in %s", got["restore_point_read"], rec.Body.String())
	}
}

func TestSnapshotRetentionApplyThatIsStillReadingAnswers202WithItsOperation_1844(t *testing.T) {
	tr := newOperationsTestRouter(t, alwaysPassGate{})
	snapshotsOf(tr.backend).applied = service.SnapshotRetentionPreview{
		PlanID: "snapplan_1", OperationID: "op_1", Running: true,
		RestorePointRead: "Before the first delete, m-d0 is read in full.",
	}

	rec := applySnapshotRetention(t, tr.router, "production", "uploads-tree", `{"plan_id":"snapplan_1"}`)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("status %d: %s, want 202 while the restore point is still being read", rec.Code, rec.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	if got["running"] != true || got["operation_id"] != "op_1" || got["restore_point_read"] == "" {
		t.Errorf("body %s, want running, the operation and the restore point sentence", rec.Body.String())
	}
	if !snapshotsOf(tr.backend).lastApply.Detach {
		t.Error("the handler did not ask the backend to detach, so a read longer than the UI host's cut would die with the request")
	}
}

func TestSnapshotRetentionApplyThatFinishedAnswers200_1844(t *testing.T) {
	tr := newOperationsTestRouter(t, alwaysPassGate{})
	snapshotsOf(tr.backend).applied = service.SnapshotRetentionPreview{PlanID: "snapplan_1", OperationID: "op_1"}

	rec := applySnapshotRetention(t, tr.router, "production", "uploads-tree", `{"plan_id":"snapplan_1"}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s, want 200", rec.Code, rec.Body.String())
	}
}
