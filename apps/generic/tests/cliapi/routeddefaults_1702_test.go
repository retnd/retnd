package cliapi_test

import (
	"strings"
	"testing"
)

func TestARoutedCreateTakesTheEnginesDefaultsNotTheShells_1702(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs the real binary and engine")
	}
	t.Setenv("RETND_INCREMENTAL_ENGINE", "")
	bin := buildCLI(t, repoRoot(t))
	configPath := deploymentWithADomain(t, "")
	live := startStack(t, configPath)

	env := routeTo(live.engineURL)
	env["RETND_INCREMENTAL_ENGINE"] = "0"
	created := runCLI(t, bin, env,
		"backup-set", "--config", configPath, "create", "files/photos",
		"--remote-type", "local",
		"--remote-path", t.TempDir(),
		"--repository-domain", "production")
	if created.code != 0 {
		t.Fatalf("a routed create on a local source was refused, so the CLI decided the engine from its own shell rather than from the engine it was talking to:\n%s", created)
	}
	if !strings.Contains(created.stdout, "engine: kopia") {
		t.Errorf("the routed create did not report the engine's choice:\n%s", created)
	}
	if photos := storedSet(t, configPath, "files", "photos"); photos["engine"] != "kopia" {
		t.Errorf("the engine stored engine %v for a local source it would have given kopia", photos["engine"])
	}
}
