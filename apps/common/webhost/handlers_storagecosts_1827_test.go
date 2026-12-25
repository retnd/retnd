package webhost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/service"
)

type storageCostsFakeBackend struct {
	*syncFakeBackend
	set  string
	body apicontract.StorageCostsResponse
	err  error
}

func (f *storageCostsFakeBackend) StorageCosts(_ context.Context, set string) (apicontract.StorageCostsResponse, error) {
	f.set = set
	return f.body, f.err
}

func TestStorageCosts_AnswersWithTheSetAndKeepsNullsNull_1827(t *testing.T) {
	reason := "the price per read is not published"
	set := "src/set"
	backend := &storageCostsFakeBackend{syncFakeBackend: newSyncFakeBackend(), body: apicontract.StorageCostsResponse{
		Set: &set, Currency: "USD", Columns: []apicontract.StorageCostColumn{{
			ID: "x/y", Kind: "provider", Label: "X", Currency: "EUR",
			Cells: apicontract.StorageCostCells{MonthlyForSet: apicontract.StorageCostCell{Reason: &reason}},
		}},
	}}
	rec := doGet(t, newTestRouterForStorage(t, backend), "/api/v1/storage-costs?set=src%2Fset")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if backend.set != "src/set" {
		t.Fatalf("the set query did not reach the backend: %q", backend.set)
	}
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	cell := raw["columns"].([]any)[0].(map[string]any)["cells"].(map[string]any)["monthly_for_set"].(map[string]any)
	if value, present := cell["value"]; !present || value != nil || cell["reason"] != reason {
		t.Fatalf("an unknown figure must be a present null with its reason, got %v", cell)
	}
}

func TestStorageCosts_WithoutASetMeansEverything_1827(t *testing.T) {
	backend := &storageCostsFakeBackend{syncFakeBackend: newSyncFakeBackend(), set: "unset"}
	rec := doGet(t, newTestRouterForStorage(t, backend), "/api/v1/storage-costs")
	if rec.Code != http.StatusOK || backend.set != "" {
		t.Fatalf("status %d, set %q", rec.Code, backend.set)
	}
}

func TestStorageCosts_RefusesASetThatDoesNotExistAndHidesInternalErrors_1827(t *testing.T) {
	backend := &storageCostsFakeBackend{syncFakeBackend: newSyncFakeBackend(), err: service.ErrBackupSetNotFound}
	rec := doGet(t, newTestRouterForStorage(t, backend), "/api/v1/storage-costs?set=no%2Fsuch")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	backend.err = errors.New("open /var/lib/retnd/state.db: boom")
	rec = doGet(t, newTestRouterForStorage(t, backend), "/api/v1/storage-costs")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); strings.Contains(body, "state.db") || strings.Contains(body, "boom") {
		t.Fatalf("the internal error leaked: %s", body)
	}
}

type storageCostSettingsFake struct {
	*syncFakeBackend
	got apicontract.UpdateStorageCostSettingsRequest
	err error
}

func (f *storageCostSettingsFake) UpdateStorageCostSettings(_ context.Context, req apicontract.UpdateStorageCostSettingsRequest) (apicontract.StorageCostSettings, error) {
	f.got = req
	return apicontract.StorageCostSettings{Currency: "EUR", Compare: []string{}, AvailableProviders: []apicontract.StorageCostProvider{}}, f.err
}

func patchStorageCostSettings(t *testing.T, backend BackupServiceClient, body string) *httptest.ResponseRecorder {
	t.Helper()
	router := retentionRouterWith(t, backend)
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/settings/storage-costs", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	attachValidCSRF(req)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestStorageCostSettings_ThePatchReachesTheBackendAndAnUnsetKeyStaysUnset_1827(t *testing.T) {
	backend := &storageCostSettingsFake{syncFakeBackend: newSyncFakeBackend()}
	rec := patchStorageCostSettings(t, backend, `{"currency":"EUR","power_price_per_kwh":0.3}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if backend.got.Currency == nil || *backend.got.Currency != "EUR" || *backend.got.PowerPricePerKwh != 0.3 {
		t.Fatalf("the patch did not arrive: %+v", backend.got)
	}
	if backend.got.HostSharePerMonth != nil || backend.got.Compare != nil || backend.got.PriceFile != nil {
		t.Fatalf("a key the caller never named arrived as set: %+v", backend.got)
	}
}

func TestStorageCostSettings_AnInvalidPatchIs400AndAnInternalErrorIsHidden_1827(t *testing.T) {
	backend := &storageCostSettingsFake{syncFakeBackend: newSyncFakeBackend(), err: service.ErrInvalidRequest}
	if rec := patchStorageCostSettings(t, backend, `{"currency":"dollars"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	backend.err = errors.New("open /etc/retnd/config.yaml: boom")
	rec := patchStorageCostSettings(t, backend, `{"currency":"EUR"}`)
	if body := rec.Body.String(); strings.Contains(body, "config.yaml") || strings.Contains(body, "boom") {
		t.Fatalf("the internal error leaked: %s", body)
	}
}
