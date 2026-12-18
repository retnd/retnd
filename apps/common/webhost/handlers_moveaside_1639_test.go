package webhost

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/service"
)

const asideListPath1639 = "/api/v1/backup-sets/production/postgres/aside"

func mismatchRefusal1639() error {
	return &service.RetryRefusal{Code: "RETRY_OWN_COPY_MISMATCH", OverridableWith: "move_copy_aside",
		Sentence: "This backup's own copy does not match the object on the source. Move that file aside and retry."}
}

func TestTheRetryRouteCarriesTheMoveAsideAcknowledgement_1639(t *testing.T) {
	rt := newReadSurfaceRouter(t)
	mustStatus(t, rt.post(t, ownCopyRetryPath, `{"move_copy_aside":true,"note":"move it"}`), http.StatusNoContent)
	if !rt.backend.lastRetryFailedMoveCopyAside || rt.backend.lastRetryFailedNote != "move it" {
		t.Errorf("the engine was asked move_copy_aside=%v note=%q, want true and the note", rt.backend.lastRetryFailedMoveCopyAside, rt.backend.lastRetryFailedNote)
	}

	rt = newReadSurfaceRouter(t)
	mustStatus(t, rt.post(t, ownCopyRetryPath, `{}`), http.StatusNoContent)
	if rt.backend.lastRetryFailedMoveCopyAside {
		t.Error("a retry without the acknowledgement reached the engine with it")
	}
}

func TestTheMismatchRefusalNamesItsAcknowledgement_1639(t *testing.T) {
	rt := newReadSurfaceRouter(t)
	rt.backend.errOnRetryFailed = mismatchRefusal1639()
	rec := rt.post(t, ownCopyRetryPath, "")
	mustStatus(t, rec, http.StatusConflict)
	var got struct {
		Error struct {
			Code            string `json:"code"`
			OverridableWith string `json:"overridable_with"`
		} `json:"error"`
	}
	decodeInto(t, rec, &got)
	if got.Error.Code != "RETRY_OWN_COPY_MISMATCH" || got.Error.OverridableWith != "move_copy_aside" {
		t.Errorf("refusal = %+v, want RETRY_OWN_COPY_MISMATCH overridable with move_copy_aside; body %s", got.Error, rec.Body.String())
	}

	rt = newReadSurfaceRouter(t)
	rt.backend.errOnRetryFailed = unverifiedCopyRefusal()
	rec = rt.post(t, ownCopyRetryPath, "")
	mustStatus(t, rec, http.StatusConflict)
	if strings.Contains(rec.Body.String(), "overridable_with") {
		t.Errorf("the unverified refusal offers an acknowledgement: %s", rec.Body.String())
	}
}

func TestAnAgentCannotProposeTheMoveAside_1639(t *testing.T) {
	for _, body := range []string{`{"move_copy_aside":true}`, `{"Move_Copy_Aside":true}`} {
		rig := retireRig(t)
		rec := serve(rig.router, toolCall(http.MethodPost, "/api/v1/backups/src/set-1/dump.tar/retry", body, operateToken, "retry_backup"))
		if rec.Code != http.StatusForbidden || responseErrorCode(rec.Body.String()) != "AGENT_RETIRE_ACK_REFUSED" {
			t.Errorf("%s = %d %s, want 403 AGENT_RETIRE_ACK_REFUSED", body, rec.Code, rec.Body.String())
		}
		if n := len(rig.backend.created); n != 0 {
			t.Errorf("%s created %d confirmations; a refused proposal must ask nobody", body, n)
		}
	}
	rig := retireRig(t)
	rec := serve(rig.router, toolCall(http.MethodPost, "/api/v1/backups/src/set-1/dump.tar/retry", `{}`, operateToken, "retry_backup"))
	if rec.Code != http.StatusConflict || responseErrorCode(rec.Body.String()) != "AGENT_CONFIRMATION_REQUIRED" {
		t.Errorf("the plain retry proposal = %d %s, want 409 AGENT_CONFIRMATION_REQUIRED", rec.Code, rec.Body.String())
	}
}

func TestAReplayedAgentRetryCannotCarryTheMoveAside_1639(t *testing.T) {
	rt := newReadSurfaceRouter(t)
	req := httptest.NewRequest(http.MethodPost, ownCopyRetryPath, strings.NewReader(`{"move_copy_aside":true}`))
	req.Header.Set("Content-Type", "application/json")
	attachValidCSRF(req)
	req = req.WithContext(context.WithValue(req.Context(), replayContextKey{}, service.AgentPrincipal{Name: "triage"}))
	rec := httptest.NewRecorder()
	rt.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || responseErrorCode(rec.Body.String()) != "AGENT_RETIRE_ACK_REFUSED" {
		t.Errorf("replayed move aside = %d %s, want 403 AGENT_RETIRE_ACK_REFUSED", rec.Code, rec.Body.String())
	}
	if rt.backend.lastRetriedFailed != "" || rt.backend.lastRetryFailedMoveCopyAside {
		t.Errorf("the replay reached the engine: %q move=%v", rt.backend.lastRetriedFailed, rt.backend.lastRetryFailedMoveCopyAside)
	}
}

func TestTheAsideListRoute_1639(t *testing.T) {
	rt := newReadSurfaceRouter(t)
	moved := time.Date(2026, 12, 18, 9, 30, 0, 0, time.UTC)
	rt.backend.asideFiles = []service.AsideFile{
		{BackupSetID: "production/postgres", Name: "bad.dump.20261218T093000Z", Path: "/srv/backups/postgres/.aside/bad.dump.20261218T093000Z", Bytes: 294, MovedAt: moved},
		{BackupSetID: "production/postgres", Name: "bad.dump.manifest.json.20261218T093000Z", Path: "/srv/backups/postgres/.aside/bad.dump.manifest.json.20261218T093000Z", Bytes: 52, MovedAt: moved},
	}
	rec := rt.get(t, asideListPath1639)
	mustStatus(t, rec, http.StatusOK)
	if rt.backend.lastAsideSet != "production/postgres" {
		t.Errorf("the engine was asked about %q, want production/postgres", rt.backend.lastAsideSet)
	}
	var got struct {
		Files []struct {
			Name    string `json:"name"`
			Path    string `json:"path"`
			Bytes   int64  `json:"bytes"`
			MovedAt string `json:"moved_at"`
		} `json:"files"`
	}
	decodeInto(t, rec, &got)
	if len(got.Files) != 2 || got.Files[0].Name != "bad.dump.20261218T093000Z" || got.Files[0].Path != "/srv/backups/postgres/.aside/bad.dump.20261218T093000Z" ||
		got.Files[0].Bytes != 294 || got.Files[0].MovedAt != "2026-12-18T09:30:00Z" {
		t.Errorf("listed %+v", got.Files)
	}

	rt = newReadSurfaceRouter(t)
	rec = rt.get(t, asideListPath1639)
	mustStatus(t, rec, http.StatusOK)
	var raw map[string]json.RawMessage
	decodeInto(t, rec, &raw)
	if string(raw["files"]) != "[]" {
		t.Errorf("an empty aside directory lists %s, want []", raw["files"])
	}

	rt = newReadSurfaceRouter(t)
	rt.backend.errOnAside = fmt.Errorf("%w: production/postgres", service.ErrBackupSetNotFound)
	rec = rt.get(t, asideListPath1639)
	mustStatus(t, rec, http.StatusNotFound)
	if got := responseErrorCode(rec.Body.String()); got != "BACKUP_SET_NOT_FOUND" {
		t.Errorf("an unknown set = %q, want BACKUP_SET_NOT_FOUND", got)
	}
}

func TestTheAsideRemoveRouteSitsBehindTheDestructiveGate_1639(t *testing.T) {
	const target = asideListPath1639 + "/bad.dump.20261218T093000Z"
	backend := newSyncFakeBackend()
	shut := NewRouter(RouterConfig{Platform: allowingPlatform("alice"), Backend: backend, Gate: NotYetImplementedGate{}, BinaryVersion: "test", Commit: "test"})
	req := httptest.NewRequest(http.MethodDelete, target, nil)
	attachValidCSRF(req)
	rec := serve(shut, req)
	if rec.Code != http.StatusForbidden || responseErrorCode(rec.Body.String()) != "DESTRUCTIVE_OPERATIONS_DISABLED" {
		t.Errorf("DELETE on a shut gate = %d %s, want 403 DESTRUCTIVE_OPERATIONS_DISABLED", rec.Code, rec.Body.String())
	}
	if backend.lastAsideRemoved != "" {
		t.Errorf("a shut gate let %q be removed", backend.lastAsideRemoved)
	}

	rt := newReadSurfaceRouter(t)
	mustStatus(t, rt.delete(t, target), http.StatusNoContent)
	if rt.backend.lastAsideSet != "production/postgres" || rt.backend.lastAsideRemoved != "bad.dump.20261218T093000Z" {
		t.Errorf("the engine was asked to remove %q from %q", rt.backend.lastAsideRemoved, rt.backend.lastAsideSet)
	}

	rt = newReadSurfaceRouter(t)
	rt.backend.errOnAside = fmt.Errorf("%w: bad.dump", service.ErrAsideFileNotFound)
	rec = rt.delete(t, target)
	mustStatus(t, rec, http.StatusNotFound)
	if got := responseErrorCode(rec.Body.String()); got != "ASIDE_FILE_NOT_FOUND" {
		t.Errorf("a name that is not aside = %q, want ASIDE_FILE_NOT_FOUND", got)
	}

	rt = newReadSurfaceRouter(t)
	req = httptest.NewRequest(http.MethodDelete, target, nil)
	rec = httptest.NewRecorder()
	rt.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || rt.backend.lastAsideRemoved != "" {
		t.Errorf("a DELETE without CSRF = %d, removed %q", rec.Code, rt.backend.lastAsideRemoved)
	}
}
