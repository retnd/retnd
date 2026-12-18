package webhost

// Issue #1699: retention.selection crosses both retention write routes
// and comes back on the reads, so a form that reads a policy and saves it
// whole cannot turn an additional chain into an overlapping one.

import (
	"net/http"
	"testing"
)

func TestSetBackupSetRetention_SelectionRoundTripsThroughTheRoute_1699(t *testing.T) {
	backend := newSyncFakeBackend()
	router := retentionRouterWith(t, backend)

	rec := doRetention(t, router, http.MethodPut, `{"selection":"additional","tiers":[
		{"name":"daily","granularity":"day","keep":7},
		{"name":"weekly","granularity":"week","keep":5},
		{"name":"monthly","granularity":"month","keep":12}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT with a selection: status %d, want 200, body: %s", rec.Code, rec.Body.String())
	}
	override, _ := decodeRetention(t, rec)["override"].(map[string]any)
	if override["selection"] != "additional" {
		t.Errorf("the PUT response's override.selection = %v, want additional", override["selection"])
	}

	// The read a form pre-fills from, after the write.
	override, _ = decodeRetention(t, doRetention(t, router, http.MethodGet, ""))["override"].(map[string]any)
	if override["selection"] != "additional" {
		t.Errorf("a GET after the PUT reports override.selection = %v, want additional: the route dropped it on the way in", override["selection"])
	}
}

func TestPatchSettings_ASelectionReachesTheBackendAndComesBack_1699(t *testing.T) {
	tr := newSettingsTestRouter(t)

	rec := tr.patch(t, `{"retention":{"selection":"additional"}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH with only a selection: status %d, want 200, body: %s", rec.Code, rec.Body.String())
	}
	body := decodeRetention(t, rec)
	retention, _ := body["retention"].(map[string]any)
	if retention["selection"] != "additional" {
		t.Errorf("the PATCH response's retention.selection = %v, want additional", retention["selection"])
	}
	schema, _ := body["schema"].(map[string]any)
	rs, _ := schema["retention"].(map[string]any)
	if values, _ := rs["selections"].([]any); len(values) != 2 {
		t.Errorf("schema.retention.selections = %v, want overlapping and additional", rs["selections"])
	}
}
