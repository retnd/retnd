package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/model"
)

type freshInstall struct {
	config string
	state  string
	src    string
	root   string
}

func aFreshInstall(t *testing.T) freshInstall {
	t.Helper()
	t.Setenv("RETND_INCREMENTAL_ENGINE", "")
	dir := t.TempDir()
	f := freshInstall{
		config: filepath.Join(dir, "config", "config.yaml"),
		state:  filepath.Join(dir, "state", "state.db"),
		src:    filepath.Join(dir, "sources", "docs"),
		root:   filepath.Join(dir, "backups"),
	}
	if err := os.MkdirAll(filepath.Join(f.src, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(f.config), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.src, "a", "one.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f freshInstall) create(extra ...string) []string {
	return append([]string{
		"backup-set", "--config", f.config, "create", "nas/docs",
		"--remote-type", "local", "--remote-path", f.src,
		"--state-database", f.state,
	}, extra...)
}

func TestBackupSetCreate_TheFirstCreateDeclaresTheDomainItNames_1707(t *testing.T) {
	f := aFreshInstall(t)

	code, stdout, stderr := runCaptured(t, f.create(
		"--repository-domain", "home",
		"--repository-isolation", "isolated",
		"--generate-repository-passphrase",
		"--repository-location", f.root,
	)...)
	if code != exitOK {
		t.Fatalf("the first create naming a domain with its answers = %d\n%s%s", code, stdout, stderr)
	}
	for _, want := range []string{"engine: kopia", "home", "DEGRADED", "repository passphrase export home"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("the first create does not say %q:\n%s", want, stdout)
		}
	}
	passphrase := generatedPassphraseOf(t, f.config, "home")
	if strings.Contains(stdout+stderr, passphrase) {
		t.Fatal("the first create printed the passphrase it generated")
	}
	if code, out, errOut := runCaptured(t, "check", "--config", f.config); code != exitOK {
		t.Fatalf("check against the first configuration = %d\n%s%s", code, out, errOut)
	}
	_, health, _ := runCaptured(t, "repository", "--config", f.config, "health")
	if !strings.Contains(health, "not yet exported") {
		t.Errorf("repository health does not say the generated passphrase has not been exported:\n%s", health)
	}
	if strings.Contains(health, passphrase) {
		t.Fatal("repository health printed the passphrase")
	}
}

func TestBackupSetCreate_TheFirstCreateSaysWhatToType_1707(t *testing.T) {
	for _, tc := range []struct {
		name  string
		extra []string
		wants []string
	}{
		{"no domain on the default engine", nil, []string{"--repository-domain", "--repository-isolation", "--generate-repository-passphrase", "--repository-location"}},
		{"a domain with no answers", []string{"--repository-domain", "home"}, []string{"home", "--repository-isolation", "--generate-repository-passphrase"}},
		{"no isolation", []string{"--repository-domain", "home", "--generate-repository-passphrase", "--repository-location", "LOCATION"}, []string{"--repository-isolation", "shared", "isolated"}},
		{"no passphrase", []string{"--repository-domain", "home", "--repository-isolation", "isolated", "--repository-location", "LOCATION"}, []string{"--generate-repository-passphrase", "--repository-passphrase-file"}},
		{"nowhere to put it", []string{"--repository-domain", "home", "--repository-isolation", "isolated", "--generate-repository-passphrase"}, []string{"--repository-location"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := aFreshInstall(t)
			extra := make([]string, len(tc.extra))
			for i, a := range tc.extra {
				extra[i] = strings.ReplaceAll(a, "LOCATION", f.root)
			}
			code, stdout, stderr := runCaptured(t, f.create(extra...)...)
			if code == exitOK {
				t.Fatalf("the create succeeded:\n%s", stdout)
			}
			for _, want := range tc.wants {
				if !strings.Contains(stderr, want) {
					t.Errorf("the refusal does not say %q:\n%s", want, stderr)
				}
			}
			if _, err := os.Stat(f.config); err == nil {
				t.Errorf("a refused first create wrote %s", f.config)
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(f.config), "repository_passphrases", "home.passphrase")); err == nil {
				t.Error("a refused first create generated a passphrase")
			}
		})
	}
}

func TestBackupSetCreate_ACleanMachineDeclaresTheDomainADeadMachineMaintained_1707(t *testing.T) {
	f := aFreshInstall(t)
	dir, err := backupengine.ReservedLocalStateDir(f.root)
	if err != nil {
		t.Fatal(err)
	}
	store, err := backupengine.NewFileMaintenanceOwnershipStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(context.Background(), backupengine.MaintenanceOwnership{Domain: model.RepositoryDomainID("home"), Owner: backupengine.MaintenanceOwner("the-machine-that-died")}); err != nil {
		t.Fatal(err)
	}
	answers := []string{"--repository-domain", "home", "--repository-isolation", "isolated", "--generate-repository-passphrase", "--repository-location", f.root}

	code, stdout, stderr := runCaptured(t, f.create(answers...)...)
	if code == exitOK {
		t.Fatalf("the first create claimed a repository the dead machine's record names:\n%s", stdout)
	}
	if !strings.Contains(stderr, "--repository-owner another-instance") {
		t.Errorf("the refusal does not say what a deployment with no configuration can type:\n%s", stderr)
	}

	existing := filepath.Join(t.TempDir(), "dead.passphrase")
	if err := os.WriteFile(existing, []byte("the dead machine's passphrase\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	named := []string{"--repository-domain", "home", "--repository-isolation", "isolated", "--repository-passphrase-file", existing, "--repository-location", f.root}
	code, stdout, stderr = runCaptured(t, f.create(append(named, "--repository-owner", "another-instance")...)...)
	if code != exitOK {
		t.Fatalf("the first create declaring the domain as another instance's = %d\n%s%s", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "another instance maintains") {
		t.Errorf("the first create does not say this deployment will not maintain the repository:\n%s", stdout)
	}
}

func TestBackupSetCreate_RefusesAGeneratedPassphraseForARepositoryAnotherInstanceMade_1707(t *testing.T) {
	f := aFreshInstall(t)
	answers := []string{"--repository-domain", "home", "--repository-isolation", "isolated", "--generate-repository-passphrase", "--repository-location", f.root, "--repository-owner", "another-instance"}

	code, stdout, stderr := runCaptured(t, f.create(answers...)...)
	if code == exitOK {
		t.Fatalf("the create generated a passphrase for a repository another instance made:\n%s", stdout)
	}
	for _, want := range []string{"another instance", "--repository-passphrase-file", "--repository-passphrase-env", "passphrase it already has"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("the refusal does not say %q:\n%s", want, stderr)
		}
	}
	if _, err := os.Stat(f.config); err == nil {
		t.Errorf("a refused create wrote %s", f.config)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(f.config), "repository_passphrases", "home.passphrase")); err == nil {
		t.Error("a refused create generated a passphrase")
	}
	if _, err := os.Stat(f.root); err == nil {
		t.Errorf("a refused create made %s", f.root)
	}
}
