package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func generatedPassphraseOf(t *testing.T, configPath, domain string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(configPath), "repository_passphrases", domain+".passphrase")) //nolint:gosec // a path this test's deployment owns.
	if err != nil {
		t.Fatalf("reading the generated passphrase: %v", err)
	}
	return strings.TrimSpace(string(raw))
}

func runCaptured(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var code int
	var stdout string
	stderr := captureStderr(t, func() {
		stdout = captureStdout(t, func() { code = run(args) })
	})
	return code, stdout, stderr
}

func TestRepositoryGeneratePassphrase_RefusesAMalformedInvocation_1701(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"a generated passphrase with no isolation", []string{"repository", "create", "vault", "--generate-passphrase"}},
		{"a generated passphrase and a passphrase file", []string{"repository", "create", "vault", "--isolation", "shared", "--generate-passphrase", "--passphrase-file", "/etc/retnd/p"}},
		{"a generated passphrase and a passphrase command", []string{"repository", "create", "vault", "--isolation", "shared", "--generate-passphrase", "--passphrase-command", "/bin/echo"}},
		{"passphrase with no verb", []string{"repository", "passphrase"}},
		{"passphrase with a verb it does not have", []string{"repository", "passphrase", "show", "vault"}},
		{"an export with nowhere to write", []string{"repository", "passphrase", "export", "vault"}},
		{"an export with no domain", []string{"repository", "passphrase", "export", "--to", "/tmp/x"}},
		{"a confirmation of two domains", []string{"repository", "passphrase", "confirm-export", "a", "b"}},
		{"a confirmation with a destination", []string{"repository", "passphrase", "confirm-export", "vault", "--to", "/tmp/x"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append(append([]string{}, tc.args...), "--config", "/nonexistent/no-such-config.yaml")
			code, _, stderr := runCaptured(t, args...)
			if code != exitUsage {
				t.Fatalf("%s = %d, want %d\n%s", tc.name, code, exitUsage, stderr)
			}
			if !strings.Contains(stderr, "repository") {
				t.Errorf("the usage refusal does not say which verb it is about:\n%s", stderr)
			}
		})
	}
}

func TestRepositoryGeneratePassphrase_CreateExportConfirmFromTheTerminal_1701(t *testing.T) {
	configPath := aDeploymentWithSnapshots(t)

	code, stdout, stderr := runCaptured(t, "repository", "--config", configPath, "create", "vault", "--isolation", "isolated", "--generate-passphrase")
	if code != exitOK {
		t.Fatalf("repository create --generate-passphrase = %d\n%s%s", code, stdout, stderr)
	}
	passphrase := generatedPassphraseOf(t, configPath, "vault")
	if strings.Contains(stdout+stderr, passphrase) {
		t.Fatal("the create printed the passphrase it generated")
	}
	if !strings.Contains(stdout, "repository passphrase export vault") {
		t.Errorf("the create does not tell the operator how to export the passphrase:\n%s", stdout)
	}

	_, health, _ := runCaptured(t, "repository", "--config", configPath, "health")
	if !strings.Contains(health, "not yet exported") {
		t.Errorf("repository health does not say the generated passphrase has not been exported:\n%s", health)
	}

	code, _, stderr = runCaptured(t, "repository", "--config", configPath, "passphrase", "confirm-export", "vault")
	if code != exitFailure {
		t.Fatalf("confirming before an export = %d, want %d\n%s", code, exitFailure, stderr)
	}

	dest := filepath.Join(t.TempDir(), "vault.passphrase")
	code, stdout, stderr = runCaptured(t, "repository", "--config", configPath, "passphrase", "export", "vault", "--to", dest)
	if code != exitOK {
		t.Fatalf("repository passphrase export = %d\n%s%s", code, stdout, stderr)
	}
	if strings.Contains(stdout+stderr, passphrase) {
		t.Fatal("the export printed the passphrase as well as writing it")
	}
	if got := strings.TrimSpace(readFile(t, dest)); got != passphrase {
		t.Error("the exported file does not hold the generated passphrase")
	}
	if !strings.Contains(stdout, "confirm-export vault") {
		t.Errorf("the export does not say what to run once the file is kept somewhere else:\n%s", stdout)
	}

	code, stdout, stderr = runCaptured(t, "repository", "--config", configPath, "passphrase", "confirm-export", "vault")
	if code != exitOK {
		t.Fatalf("repository passphrase confirm-export = %d\n%s%s", code, stdout, stderr)
	}
	_, health, _ = runCaptured(t, "repository", "--config", configPath, "health")
	if !strings.Contains(health, "export confirmed") {
		t.Errorf("repository health does not report the confirmed export:\n%s", health)
	}
	if strings.Contains(health, passphrase) {
		t.Fatal("repository health printed the passphrase")
	}
}

type passphraseRefusal struct {
	name    string
	prepare func(t *testing.T, configPath string)
	args    func(configPath, scratch string) []string
}

func generateVault(t *testing.T, configPath string) {
	t.Helper()
	if code, out, errOut := runCaptured(t, "repository", "--config", configPath, "create", "vault", "--isolation", "isolated", "--generate-passphrase"); code != exitOK {
		t.Fatalf("preparing a generated domain = %d\n%s%s", code, out, errOut)
	}
}

var passphraseRefusals = []passphraseRefusal{
	{
		name: "generate into a directory another account can write",
		prepare: func(t *testing.T, configPath string) {
			dir := filepath.Join(filepath.Dir(configPath), "repository_passphrases")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dir, 0o777); err != nil {
				t.Fatal(err)
			}
		},
		args: func(configPath, _ string) []string {
			return []string{"repository", "--config", configPath, "create", "vault", "--isolation", "isolated", "--generate-passphrase"}
		},
	},
	{
		name:    "confirm an export that never happened",
		prepare: generateVault,
		args: func(configPath, _ string) []string {
			return []string{"repository", "--config", configPath, "passphrase", "confirm-export", "vault"}
		},
	},
	{
		name: "export a passphrase this deployment did not generate",
		args: func(configPath, scratch string) []string {
			return []string{"repository", "--config", configPath, "passphrase", "export", "production", "--to", filepath.Join(scratch, "out")}
		},
	},
	{
		name: "export a domain this deployment does not declare",
		args: func(configPath, scratch string) []string {
			return []string{"repository", "--config", configPath, "passphrase", "export", "nosuch", "--to", filepath.Join(scratch, "out")}
		},
	},
	{
		name:    "export over a file that is already there",
		prepare: generateVault,
		args: func(configPath, scratch string) []string {
			taken := filepath.Join(scratch, "taken")
			_ = os.WriteFile(taken, []byte("somebody else's file"), 0o600)
			return []string{"repository", "--config", configPath, "passphrase", "export", "vault", "--to", taken}
		},
	},
}

func TestRepositoryPassphraseRefusalsAreTheSameOnBothRoutes_1701(t *testing.T) {
	for _, in := range passphraseRefusals {
		t.Run(in.name, func(t *testing.T) {
			direct := aDeploymentWithSnapshots(t)
			if in.prepare != nil {
				in.prepare(t, direct)
			}
			directCode, _, directErr := runCaptured(t, in.args(direct, t.TempDir())...)

			cli := aDeploymentWithSnapshots(t)
			engineConfig := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(engineConfig, []byte(readFile(t, cli)), 0o600); err != nil {
				t.Fatal(err)
			}
			engine := startFakeEngine(t, engineConfig)
			engine.attach(t)
			if in.prepare != nil {
				if strings.Contains(in.name, "another account") {
					in.prepare(t, engineConfig)
				} else {
					in.prepare(t, cli)
				}
			}
			engineCode, _, engineErr := runCaptured(t, in.args(cli, t.TempDir())...)

			if directCode != exitFailure || engineCode != exitFailure {
				t.Fatalf("want exit %d on both routes, got %d directly and %d through the engine\ndirect: %s\nengine: %s", exitFailure, directCode, engineCode, directErr, engineErr)
			}
			reason := refusalReason(directErr)
			if reason == "" {
				t.Fatalf("the direct route printed no refusal:\n%s", directErr)
			}
			if !strings.Contains(engineErr, strings.TrimPrefix(reason, "service: ")) {
				t.Errorf("the routes refused for different reasons\ndirect: %s\nengine: %s", reason, engineErr)
			}
		})
	}
}
