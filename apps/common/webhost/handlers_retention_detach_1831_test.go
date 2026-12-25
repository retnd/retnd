package webhost

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestIssue1831_ApplyRetentionAnswersAcceptedWithTheOperationWhenTheReadIsStillGoingOn(t *testing.T) {
	tr := newOperationsTestRouter(t, alwaysPassGate{})
	tr.backend.applyStillRunning = true
	plan := decodePlan(t, previewRetention(t, tr.router, "production", "postgres-primary"))
	var planID string
	if err := json.Unmarshal(plan["plan_id"], &planID); err != nil {
		t.Fatal(err)
	}

	rec := applyRetention(t, tr.router, "production", "postgres-primary", `{"plan_id":"`+planID+`"}`)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d, body: %s", rec.Code, http.StatusAccepted, rec.Body.String())
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if _, ok := body["operation_id"]; !ok {
		t.Errorf("the response names no operation to follow: %s", rec.Body.String())
	}
	tr.backend.mu.Lock()
	detached := tr.backend.lastApply.Detach
	tr.backend.mu.Unlock()
	if !detached {
		t.Error("the handler waited for the apply instead of detaching it from the request")
	}
}
