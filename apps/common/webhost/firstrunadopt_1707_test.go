package webhost

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/service"
)

type adoptingFirstRun struct {
	*fakeFirstRun
	adopted             []service.BackupSet
	activatedAtAdoption int
	adoptErr            error
}

func (f *adoptingFirstRun) AdoptRepositorySnapshots(_ context.Context, set service.BackupSet) error {
	f.adopted = append(f.adopted, set)
	f.activatedAtAdoption = f.activated
	return f.adoptErr
}

func adoptingRouter(fr *adoptingFirstRun) http.Handler {
	return NewRouter(RouterConfig{
		Platform:      allowingPlatform("alice"),
		FirstRun:      fr,
		OnConfigured:  fr.activate,
		BinaryVersion: "test",
		Commit:        "test",
	})
}

func TestCompleteFirstRun_AdoptsTheRepositorysPointsForTheSetItCreated_1707(t *testing.T) {
	fr := &adoptingFirstRun{fakeFirstRun: &fakeFirstRun{}}
	rec := postFirstRun(t, adoptingRouter(fr), declaringFirstRunBody, true)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (%s)", rec.Code, rec.Body.String())
	}

	if len(fr.adopted) != 1 {
		t.Fatalf("the first-run route adopted %d times, want once for the set it created", len(fr.adopted))
	}

	if fr.adopted[0].ID != "api/docs" {
		t.Errorf("the route adopted for %q, want the set it created, api/docs", fr.adopted[0].ID)
	}

	if fr.activatedAtAdoption != 0 || fr.activated != 1 {
		t.Errorf("adoption ran with %d activations behind it and %d in all, want it between the write and the one activation", fr.activatedAtAdoption, fr.activated)
	}
}

func TestCompleteFirstRun_AFailedAdoptionStillAnswersWithTheCreatedSet_1707(t *testing.T) {
	fr := &adoptingFirstRun{fakeFirstRun: &fakeFirstRun{}, adoptErr: errors.New("adoption pending, a run will do it: the repository would not open")}
	rec := postFirstRun(t, adoptingRouter(fr), declaringFirstRunBody, true)
	if rec.Code != http.StatusCreated {
		t.Fatalf("a failed adoption turned the first run into status %d, want 201 with the set it created (%s)", rec.Code, rec.Body.String())
	}

	if len(fr.adopted) != 1 {
		t.Fatalf("the first-run route adopted %d times, want once", len(fr.adopted))
	}

	var body completeFirstRunResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}

	if body.BackupSet.ID != "api/docs" || body.RestartRequired {
		t.Errorf("the response after a failed adoption is %+v, want the created set and no restart", body)
	}

	if fr.activated != 1 {
		t.Errorf("a failed adoption left %d activations, want the one that serves the set", fr.activated)
	}
}

type contextRecordingFirstRun struct {
	*fakeFirstRun
	errAtEntry  error
	waited      time.Duration
	hasDeadline bool
}

func (f *contextRecordingFirstRun) AdoptRepositorySnapshots(ctx context.Context, _ service.BackupSet) error {
	f.errAtEntry = ctx.Err()
	_, f.hasDeadline = ctx.Deadline()
	started := time.Now()
	select {
	case <-ctx.Done():
	case <-time.After(30 * time.Second):
	}
	f.waited = time.Since(started)
	return ctx.Err()
}

func TestCompleteFirstRun_AClosedTabDoesNotCancelTheAdoption_1707(t *testing.T) {
	fr := &contextRecordingFirstRun{fakeFirstRun: &fakeFirstRun{}}
	router := NewRouter(RouterConfig{
		Platform:      allowingPlatform("alice"),
		FirstRun:      fr,
		OnConfigured:  fr.activate,
		BinaryVersion: "test",
		Commit:        "test",
	})

	gone, closeTab := context.WithCancel(context.Background())
	closeTab()
	req := httptest.NewRequestWithContext(gone, http.MethodPost, "/api/v1/system/first-run", strings.NewReader(declaringFirstRunBody))
	req.Header.Set("Content-Type", "application/json")
	attachValidCSRF(req)
	router.ServeHTTP(httptest.NewRecorder(), req)

	if fr.errAtEntry != nil {
		t.Errorf("the adoption started on a context the closed tab had already cancelled (%v), so it verified nothing", fr.errAtEntry)
	}
}

func TestCompleteFirstRun_ASlowAdoptionStillAnswersWithinServeUIsBudget_1707(t *testing.T) {
	fr := &contextRecordingFirstRun{fakeFirstRun: &fakeFirstRun{}}
	router := NewRouter(RouterConfig{
		Platform:      allowingPlatform("alice"),
		FirstRun:      fr,
		OnConfigured:  fr.activate,
		BinaryVersion: "test",
		Commit:        "test",
	})

	started := time.Now()
	rec := postFirstRun(t, router, declaringFirstRunBody, true)
	answered := time.Since(started)

	if rec.Code != http.StatusCreated {
		t.Fatalf("a slow adoption turned the first run into status %d, want 201 (%s)", rec.Code, rec.Body.String())
	}

	if !fr.hasDeadline {
		t.Error("the first-run adoption has no deadline, so a big repository holds the setup answer for as long as verifying every point takes")
	}

	if answered >= 5*time.Second {
		t.Errorf("the setup answer took %s behind a slow adoption, and serve-ui's proxy gives the engine 5s to start answering", answered)
	}

	if fr.activated != 1 {
		t.Errorf("a slow adoption left %d activations, want 1", fr.activated)
	}
}
