package main

import (
	"os"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/apicontract"
)

func mintTestDeploymentIdentity(t *testing.T, configPath string) {
	t.Helper()
	db := journalNamedByTestConfig(t, configPath)
	if err := os.WriteFile(db+".deployment-id", []byte("0123456789abcdef0123456789abcdef\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRepositoryMaintenanceRun_RunsAFullWindowNow_1700(t *testing.T) {
	configPath := aDeploymentWithARepository(t)
	mintTestDeploymentIdentity(t, configPath)

	out, code := cliJSON(t, "repository", "maintenance", "run", "--full", "--json", "--config", configPath, "production")
	if code != exitOK {
		t.Fatalf("code = %d:\n%s", code, out)
	}
	var got apicontract.RepositoryMaintenanceRun
	strictDecode(t, out, &got)
	if got.Domain != "production" || got.Mode != "full" || !got.Attempted || got.Failed {
		t.Errorf("run = %+v, want a full window that was attempted and did not fail", got)
	}
	if got.Maintenance.Runs != 1 || got.Maintenance.LastFullAt == "" || got.Maintenance.Owner != "0123456789abcdef0123456789abcdef" {
		t.Errorf("maintenance = %+v, want the one window recorded under this deployment's identity", got.Maintenance)
	}
	if !got.Maintenance.Scheduled {
		t.Errorf("a deployment that never turned maintenance off reads scheduled=false")
	}

	text, code := cliJSON(t, "repository", "maintenance", "--config", configPath, "production")
	if code != exitOK || !strings.Contains(text, "runs:          1 (0 failed)") {
		t.Errorf("the read after the window does not show it (code %d):\n%s", code, text)
	}
}

func TestRepositoryMaintenanceRun_RefusesWhatItCannotRun_1700(t *testing.T) {
	configPath := aDeploymentWithARepository(t)

	if out, code := cliJSON(t, "repository", "maintenance", "run", "--config", configPath, "production"); code != exitFailure {
		t.Errorf("a deployment with no identity exited %d, want 1: nothing can claim maintenance without one:\n%s", code, out)
	}

	mintTestDeploymentIdentity(t, configPath)
	if out, code := cliJSON(t, "repository", "maintenance", "run", "--config", configPath, "nope"); code != exitFailure || strings.TrimSpace(out) != "" {
		t.Errorf("an undeclared domain exited %d and printed:\n%s", code, out)
	}
	if _, code := cliJSON(t, "repository", "maintenance", "--full", "--config", configPath, "production"); code != 2 {
		t.Errorf("--full on the read exited %d, want the usage error", code)
	}
}
