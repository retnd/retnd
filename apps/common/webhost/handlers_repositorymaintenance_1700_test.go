package webhost

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/service"
)

func runMaintenance(t *testing.T, router http.Handler, domain, body string, csrf bool) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/repositories/"+domain+"/maintenance/run", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if csrf {
		attachValidCSRF(req)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestRunRepositoryMaintenance_RunsTheModeAskedFor_1700(t *testing.T) {
	tr := newOperationsTestRouter(t, alwaysPassGate{})
	snapshotsOf(tr.backend).maintenanceRun = service.RepositoryMaintenanceRun{
		Domain: "production-vault", Mode: "full", Attempted: true, Ran: true, ReclaimedBytes: 4096,
		Maintenance: service.RepositoryMaintenance{Domain: "production-vault", Owner: "deployment-a", Runs: 3, Scheduled: true},
	}

	rec := runMaintenance(t, tr.router, "production-vault", `{"full":true}`, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body: %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Domain         string `json:"domain"`
		Mode           string `json:"mode"`
		Ran            bool   `json:"ran"`
		Failed         bool   `json:"failed"`
		ReclaimedBytes int64  `json:"reclaimed_bytes"`
		Maintenance    struct {
			Owner     string `json:"owner"`
			Runs      int64  `json:"runs"`
			Scheduled bool   `json:"scheduled"`
		} `json:"maintenance"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Domain != "production-vault" || got.Mode != "full" || !got.Ran || got.Failed || got.ReclaimedBytes != 4096 {
		t.Errorf("response %+v, want the full window that ran", got)
	}
	if got.Maintenance.Owner != "deployment-a" || got.Maintenance.Runs != 3 || !got.Maintenance.Scheduled {
		t.Errorf("maintenance %+v, want the record as it stands after the window", got.Maintenance)
	}
	if last := snapshotsOf(tr.backend).lastMaintenanceRun; last.Domain != "production-vault" || !last.Full {
		t.Errorf("the backend was handed %+v, want the routed domain and full", last)
	}

	rec = runMaintenance(t, tr.router, "production-vault", `{}`, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body: %s", rec.Code, rec.Body.String())
	}
	if last := snapshotsOf(tr.backend).lastMaintenanceRun; last.Full {
		t.Errorf("an empty body asked for full maintenance; absent means quick")
	}
}

func TestRunRepositoryMaintenance_NeedsCSRF_1700(t *testing.T) {
	tr := newOperationsTestRouter(t, alwaysPassGate{})
	rec := runMaintenance(t, tr.router, "production-vault", `{}`, false)
	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d without a CSRF token, want 403", rec.Code)
	}
	if last := snapshotsOf(tr.backend).lastMaintenanceRun; last.Domain != "" {
		t.Errorf("the backend was reached without a CSRF token: %+v", last)
	}
}

func TestRunRepositoryMaintenance_RefusalsKeepTheirCodes_1700(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"an undeclared domain", fmt.Errorf("%w: nope", service.ErrRepositoryDomainNotFound), http.StatusNotFound, "REPOSITORY_DOMAIN_NOT_FOUND"},
		{"another instance owns it", fmt.Errorf("%w: deployment-b holds maintenance for production-vault", service.ErrRepositoryDomainMaintainedElsewhere), http.StatusConflict, "REPOSITORY_DOMAIN_MAINTAINED_ELSEWHERE"},
		{"the gate is shut", service.ErrIncrementalEngineDisabled, http.StatusConflict, "INCREMENTAL_ENGINE_DISABLED"},
		{"the repository would not open", errors.New("service: maintenance of production-vault did not start"), http.StatusInternalServerError, "INTERNAL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := newOperationsTestRouter(t, alwaysPassGate{})
			snapshotsOf(tr.backend).errOnMaintenanceRun = tc.err
			rec := runMaintenance(t, tr.router, "production-vault", `{"full":true}`, true)
			if rec.Code != tc.status || codeOf(rec) != tc.code {
				t.Errorf("status %d code %q, want %d %q; body: %s", rec.Code, codeOf(rec), tc.status, tc.code, rec.Body.String())
			}
		})
	}
}
