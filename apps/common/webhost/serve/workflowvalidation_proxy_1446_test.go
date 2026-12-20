package serve_test

import (
	"io"
	"net/http"
	"testing"
	"time"
)

const (
	validationPath = "/api/v1/backup-sets/e2e/workflow-happy/workflow/validation"
	workflowPath   = "/api/v1/backup-sets/e2e/workflow-happy/workflow"
)

func getStatus(t *testing.T, url string) (int, time.Duration) {
	t.Helper()
	start := time.Now()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode, time.Since(start)
}

func TestUI_AWorkflowCheckMayTakeLongerThanTheProxyHeaderTimeoutToBegin(t *testing.T) {
	upstream := fakeUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		_, _ = io.WriteString(w, "{}")
	})
	ui := newUIProxyingTo(t, upstream, 100*time.Millisecond)

	if status, took := getStatus(t, ui.URL+validationPath); status != http.StatusOK {
		t.Fatalf("a workflow check that spends 300ms reaching the runner and the source answered %d after %s, want 200", status, took)
	}
}

func TestUI_TheWorkflowConfigurationReadKeepsTheOrdinaryHeaderTimeout(t *testing.T) {
	upstream := fakeUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		_, _ = io.WriteString(w, "{}")
	})
	ui := newUIProxyingTo(t, upstream, 100*time.Millisecond)

	if status, _ := getStatus(t, ui.URL+workflowPath); status != http.StatusBadGateway {
		t.Fatalf("the configuration read next to the check answered %d after 300ms, want 502: only the check gets the longer budget", status)
	}
}

func TestUI_AWorkflowCheckTheEngineNeverAnswersIsStillBounded(t *testing.T) {
	release := make(chan struct{})
	upstream := fakeUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	t.Cleanup(func() { close(release) })
	ui := newUIProxyingTo(t, upstream, 20*time.Millisecond)

	status, took := getStatus(t, ui.URL+validationPath)
	if status != http.StatusBadGateway {
		t.Fatalf("a check the engine never answers is %d, want 502", status)
	}
	if took > 10*time.Second {
		t.Fatalf("the check waited %s for an engine that never answered", took)
	}
}
