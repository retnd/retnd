package webhost

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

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
