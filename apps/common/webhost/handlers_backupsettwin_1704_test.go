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

func postTwin(t *testing.T, router http.Handler, id, body string, csrf bool) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/backup-sets/"+id+"/twin", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if csrf {
		attachValidCSRF(req)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestTwinBackupSet_AnswersThePlanAndPassesWhatTheRequestSaid_1704(t *testing.T) {
	tr := newOperationsTestRouter(t, alwaysPassGate{})
	snapshotsOf(tr.backend).twin = service.BackupSetTwin{
		SourceID:         "api/uploads",
		TwinID:           "api/uploads-incremental",
		RepositoryDomain: "vault",
		Carries:          []service.TwinItem{{Key: "source", Detail: "/srv/uploads"}},
		CannotCarry:      []service.TwinItem{{Key: "include", Detail: "the incremental engine reads the whole tree"}},
		FirstRun:         "reads all of it",
		ArtifactsStaying: 4,
	}

	rec := postTwin(t, tr.router, "api/uploads", `{"repository_domain":"vault","name":"uploads-incremental","apply":false}`, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body: %s", rec.Code, rec.Body.String())
	}
	var got struct {
		SourceID         string `json:"source_id"`
		TwinID           string `json:"twin_id"`
		Applied          bool   `json:"applied"`
		ArtifactsStaying int    `json:"artifacts_staying"`
		Carries          []struct{ Key, Detail string }
		CannotCarry      []struct{ Key, Detail string } `json:"cannot_carry"`
		Created          *json.RawMessage               `json:"created"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.SourceID != "api/uploads" || got.TwinID != "api/uploads-incremental" || got.Applied || got.ArtifactsStaying != 4 {
		t.Errorf("response %+v, want the plan", got)
	}
	if len(got.Carries) != 1 || got.Carries[0].Key != "source" || len(got.CannotCarry) != 1 || got.CannotCarry[0].Key != "include" {
		t.Errorf("carries %+v, cannot_carry %+v", got.Carries, got.CannotCarry)
	}
	if got.Created != nil {
		t.Errorf("a plan carries a created set: %s", *got.Created)
	}
	last := snapshotsOf(tr.backend).lastTwin
	if last.SourceID != "api/uploads" || last.RepositoryDomain != "vault" || last.Name != "uploads-incremental" || last.Apply {
		t.Errorf("the backend was handed %+v", last)
	}
}

func TestTwinBackupSet_ApplyAnswersTheCreatedSet_1704(t *testing.T) {
	tr := newOperationsTestRouter(t, alwaysPassGate{})
	snapshotsOf(tr.backend).twin = service.BackupSetTwin{
		SourceID: "api/uploads", TwinID: "api/uploads-incremental", RepositoryDomain: "vault", Applied: true,
		Created: &service.BackupSet{ID: "api/uploads-incremental", SourceName: "api", Name: "uploads-incremental", Engine: "kopia", UUID: "0a1b2c3d-0000-4000-8000-000000000001"},
	}

	rec := postTwin(t, tr.router, "api/uploads", `{"repository_domain":"vault","apply":true}`, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body: %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Applied bool `json:"applied"`
		Created struct {
			ID     string `json:"id"`
			Engine string `json:"engine"`
			UUID   string `json:"uuid"`
		} `json:"created"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !got.Applied || got.Created.ID != "api/uploads-incremental" || got.Created.Engine != "kopia" || got.Created.UUID == "" {
		t.Errorf("response %+v, want the created kopia set", got)
	}
	if !snapshotsOf(tr.backend).lastTwin.Apply {
		t.Errorf("apply was not passed to the backend")
	}
}

func TestTwinBackupSet_NeedsCSRF_1704(t *testing.T) {
	tr := newOperationsTestRouter(t, alwaysPassGate{})
	rec := postTwin(t, tr.router, "api/uploads", `{"repository_domain":"vault"}`, false)
	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d without a CSRF token, want 403", rec.Code)
	}
	if last := snapshotsOf(tr.backend).lastTwin; last.SourceID != "" {
		t.Errorf("the backend was reached without a CSRF token: %+v", last)
	}
}

func TestTwinBackupSet_RefusalsKeepTheirCodes_1704(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"no such set", fmt.Errorf("%w: nope/set", service.ErrBackupSetNotFound), http.StatusNotFound, "BACKUP_SET_NOT_FOUND"},
		{"an sftp source", fmt.Errorf("%w: backend: this backend cannot list a directory in bounded memory", service.ErrTwinSourceNotWalkable), http.StatusConflict, "BACKUP_SET_TWIN_SOURCE_NOT_WALKABLE"},
		{"the gate is shut", service.ErrIncrementalEngineDisabled, http.StatusConflict, "INCREMENTAL_ENGINE_DISABLED"},
		{"a bad request", fmt.Errorf("%w: repository_domain is required", service.ErrInvalidRequest), http.StatusBadRequest, "INVALID_REQUEST"},
		{"the write failed", errors.New("service: persisting configuration"), http.StatusInternalServerError, "INTERNAL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := newOperationsTestRouter(t, alwaysPassGate{})
			snapshotsOf(tr.backend).errOnTwin = tc.err
			rec := postTwin(t, tr.router, "api/uploads", `{"repository_domain":"vault"}`, true)
			if rec.Code != tc.status || codeOf(rec) != tc.code {
				t.Errorf("status %d code %q, want %d %q; body: %s", rec.Code, codeOf(rec), tc.status, tc.code, rec.Body.String())
			}
		})
	}
}

func TestTwinBackupSet_TheNotWalkableSentenceReachesTheCaller_1704(t *testing.T) {
	tr := newOperationsTestRouter(t, alwaysPassGate{})
	snapshotsOf(tr.backend).errOnTwin = fmt.Errorf("%w: backend: this backend cannot list a directory in bounded memory: %q. Mount the tree", service.ErrTwinSourceNotWalkable, "sftp")
	rec := postTwin(t, tr.router, "api/uploads", `{"repository_domain":"vault"}`, true)
	if !strings.Contains(rec.Body.String(), "cannot list a directory in bounded memory") || !strings.Contains(rec.Body.String(), "Mount the tree") {
		t.Errorf("the refusal dropped the capability sentence or the advice: %s", rec.Body.String())
	}
}
