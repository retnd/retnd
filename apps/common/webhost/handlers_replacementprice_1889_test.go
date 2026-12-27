package webhost

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/apicontract"
)

func TestDrivesSettings_TheReplacementPriceReachesTheBackendAndComesBack_1889(t *testing.T) {
	var settings apicontract.DrivesSettings
	if err := json.Unmarshal([]byte(`{"enabled":true,"devices":[{"path":"/dev/sda","bought_for":80,"replacement_price":110,"currency":"USD"}]}`), &settings); err != nil {
		t.Fatal(err)
	}
	backend := &drivesFakeBackend{syncFakeBackend: newSyncFakeBackend(), settings: settings}
	rec := doGet(t, newTestRouterForStorage(t, backend), "/api/v1/settings/drives")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"replacement_price":110`) {
		t.Errorf("GET: status %d: %s", rec.Code, rec.Body.String())
	}
	patch := httptest.NewRequest(http.MethodPatch, "/api/v1/settings/drives", strings.NewReader(`{"devices":[{"path":"/dev/sda","bought_for":80,"replacement_price":120.5,"currency":"USD"}]}`))
	patch.Header.Set("Content-Type", "application/json")
	attachValidCSRF(patch)
	rec = httptest.NewRecorder()
	newTestRouterForStorage(t, backend).ServeHTTP(rec, patch)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH: status %d: %s", rec.Code, rec.Body.String())
	}
	got, err := json.Marshal(backend.patched)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), `"replacement_price":120.5`) || !strings.Contains(string(got), `"bought_for":80`) {
		t.Errorf("the patch did not arrive: %s", got)
	}
}
