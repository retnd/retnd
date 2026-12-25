package webhost

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/service"
)

func TestApplySnapshotRetention_AnAbandonedReadStillRunningIsA409WithItsFullMessage_1859(t *testing.T) {
	tr := newOperationsTestRouter(t, alwaysPassGate{})
	snapshotsOf(tr.backend).errOnApplyPlan = fmt.Errorf("service: apply snapshot retention: %w", service.ErrSnapshotReadStillRunning)

	rec := applySnapshotRetention(t, tr.router, "production", "uploads-tree", `{"plan_id":"snapplan_1"}`)

	if rec.Code != http.StatusConflict || errorCodeOf(t, rec) != "RETENTION_READ_STILL_RUNNING" {
		t.Fatalf("%d %s, want 409 RETENTION_READ_STILL_RUNNING", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "still running") || strings.Contains(rec.Body.String(), "an internal error occurred") {
		t.Errorf("body %s, want the full message and not the generic one", rec.Body.String())
	}
}
