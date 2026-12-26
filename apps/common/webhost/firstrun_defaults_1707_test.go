package webhost

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/retnd/retnd/core/apicontract"
)

func getBeforeSetup(t *testing.T, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	unconfiguredRouter(&fakeFirstRun{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec
}

func TestUnconfiguredInstanceAnswersWhatANewSetStartsFrom_1707(t *testing.T) {
	rec := getBeforeSetup(t, "/api/v1/backup-sets/defaults")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /backup-sets/defaults status = %d, want 200 (the wizard's Engine step asks it before any configuration exists): %s", rec.Code, rec.Body.String())
	}
	var resp apicontract.NewBackupSetDefaultsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("body is not NewBackupSetDefaultsResponse: %v (%s)", err, rec.Body.String())
	}
	engines := map[string]string{}
	for _, d := range resp.Defaults {
		engines[d.RemoteType] = d.Engine
		if d.EngineReason == "" {
			t.Errorf("%s: no reason given for engine %q", d.RemoteType, d.Engine)
		}
	}
	if engines["local"] != "kopia" || engines["sftp"] != "artifact" {
		t.Errorf("engines by source = %v, want local kopia and sftp artifact", engines)
	}
}

func TestUnconfiguredDefaultsReadNothingTheCallerNames_1707(t *testing.T) {
	plain := getBeforeSetup(t, "/api/v1/backup-sets/defaults")
	named := getBeforeSetup(t, "/api/v1/backup-sets/defaults?path=/etc&remote_type=sftp&directory=/root")
	if plain.Code != http.StatusOK || named.Code != http.StatusOK {
		t.Fatalf("statuses = %d and %d, want 200 and 200", plain.Code, named.Code)
	}
	if plain.Body.String() != named.Body.String() {
		t.Errorf("a caller naming a path changed the answer:\nplain: %s\nnamed: %s", plain.Body.String(), named.Body.String())
	}
}

func TestUnconfiguredDefaultsStayBehindSignIn_1707(t *testing.T) {
	router := NewRouter(RouterConfig{
		Platform:      noAuthWiredAdapter{},
		FirstRun:      &fakeFirstRun{},
		BinaryVersion: "test",
		Commit:        "test",
	})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/backup-sets/defaults", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 for a stranger", rec.Code)
	}
}

func TestUnconfiguredDefaultsAreReadOnlyAndTheListStaysRefused_1707(t *testing.T) {
	router := unconfiguredRouter(&fakeFirstRun{})
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/v1/backup-sets/defaults"},
		{http.MethodPut, "/api/v1/backup-sets/defaults"},
		{http.MethodGet, "/api/v1/backup-sets"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		attachValidCSRF(req)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s %s status = %d, want 503", tc.method, tc.path, rec.Code)
		}
	}
}
