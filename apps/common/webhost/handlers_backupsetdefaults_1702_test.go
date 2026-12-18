package webhost

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/service"
)

var errDefaultsUnreadable = errors.New("the bundled backend registry did not load")

func (f *syncFakeBackend) NewBackupSetDefaults(context.Context) ([]service.NewSetDefaults, error) {
	fx := snapshotsOf(f)
	return fx.newSetDefaults, fx.errOnNewSetDefaults
}

func (f *asyncFakeBackend) NewBackupSetDefaults(context.Context) ([]service.NewSetDefaults, error) {
	fx := snapshotsOf(f)
	return fx.newSetDefaults, fx.errOnNewSetDefaults
}

func TestNewBackupSetDefaults_ServesWhatTheServiceDecided_1702(t *testing.T) {
	tr := newOperationsTestRouter(t, alwaysPassGate{})
	snapshotsOf(tr.backend).newSetDefaults = []service.NewSetDefaults{{
		RemoteType:                    "local",
		Backend:                       "local_volume",
		BoundedListing:                true,
		Engine:                        "kopia",
		EngineReason:                  "a local_volume source can be walked in bounded memory",
		SourceConsistency:             "live_best_effort",
		VerificationLevel:             "content_sample",
		VerificationSamplePercent:     5,
		VerificationFullEvery:         7 * 24 * time.Hour,
		VerificationRestoreDrillEvery: 30 * 24 * time.Hour,
	}}

	rec := httptest.NewRecorder()
	tr.router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/backup-sets/defaults", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /backup-sets/defaults = %d: %s", rec.Code, rec.Body.String())
	}
	var got apicontract.NewBackupSetDefaultsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decoding %s: %v", rec.Body.String(), err)
	}
	want := apicontract.NewBackupSetDefaults{
		RemoteType:                           "local",
		Backend:                              "local_volume",
		BoundedListing:                       true,
		Engine:                               "kopia",
		EngineReason:                         "a local_volume source can be walked in bounded memory",
		SourceConsistency:                    "live_best_effort",
		VerificationLevel:                    "content_sample",
		VerificationSamplePercent:            5,
		VerificationFullEverySeconds:         604800,
		VerificationRestoreDrillEverySeconds: 2592000,
	}
	if len(got.Defaults) != 1 || got.Defaults[0] != want {
		t.Errorf("the route served %+v, want exactly %+v", got.Defaults, want)
	}
}

func TestNewBackupSetDefaults_AFailureIsAnInternalRefusal_1702(t *testing.T) {
	tr := newOperationsTestRouter(t, alwaysPassGate{})
	snapshotsOf(tr.backend).errOnNewSetDefaults = errDefaultsUnreadable

	rec := httptest.NewRecorder()
	tr.router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/backup-sets/defaults", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("GET /backup-sets/defaults with a failing service = %d, want 500: %s", rec.Code, rec.Body.String())
	}
}
