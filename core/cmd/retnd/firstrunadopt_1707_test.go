package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func aDeadMachineWithTwoPoints(t *testing.T) (dead freshInstall, exported string) {
	t.Helper()
	dead = aFreshInstall(t)
	if code, stdout, stderr := runCaptured(t, dead.create("--repository-domain", "home", "--repository-isolation", "isolated", "--generate-repository-passphrase", "--repository-location", dead.root)...); code != exitOK {
		t.Fatalf("the first create on the machine that dies = %d\n%s%s", code, stdout, stderr)
	}

	for _, body := range []string{"the first point\n", "the newest point\n"} {
		if err := os.WriteFile(filepath.Join(dead.src, "a", "one.txt"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if code, stdout, stderr := runCaptured(t, "run", "--config", dead.config); code != exitOK {
			t.Fatalf("a run on the machine that dies = %d\n%s%s", code, stdout, stderr)
		}
	}

	exported = filepath.Join(t.TempDir(), "exported.passphrase")
	if code, stdout, stderr := runCaptured(t, "repository", "--config", dead.config, "passphrase", "export", "home", "--to", exported); code != exitOK {
		t.Fatalf("exporting the passphrase on the machine that dies = %d\n%s%s", code, stdout, stderr)
	}

	return dead, exported
}

func (f freshInstall) declareOver(dead freshInstall, passphrase string) []string {
	return []string{
		"backup-set", "--config", f.config, "create", "nas/docs",
		"--remote-type", "local", "--remote-path", filepath.Join(filepath.Dir(f.src), "gone"),
		"--state-database", f.state,
		"--repository-domain", "home",
		"--repository-isolation", "isolated",
		"--repository-passphrase-file", passphrase,
		"--repository-location", dead.root,
		"--repository-owner", "another-instance",
		"--no-verify",
	}
}

func TestBackupSetCreate_TheFirstCreateOnACleanMachineRestoresStraightAway_1707(t *testing.T) {
	dead, exported := aDeadMachineWithTwoPoints(t)

	clean := aFreshInstall(t)
	code, stdout, stderr := runCaptured(t, clean.declareOver(dead, exported)...)
	if code != exitOK {
		t.Fatalf("the first create on the clean machine = %d\n%s%s", code, stdout, stderr)
	}

	if strings.Contains(stdout, "adoption pending") {
		t.Errorf("the first create on the clean machine says adoption is pending, with the repository and its passphrase both in hand:\n%s", stdout)
	}

	code, listed, stderr := runCaptured(t, "snapshot", "--config", clean.config, "list", "nas/docs", "--json")
	if code != exitOK {
		t.Fatalf("snapshot list straight after the first create = %d\n%s%s", code, listed, stderr)
	}

	var body struct {
		Snapshots []struct {
			Phase              string `json:"phase"`
			LastKnownGood      bool   `json:"last_known_good"`
			VerificationStatus string `json:"verification_status"`
		} `json:"snapshots"`
	}
	if err := json.Unmarshal([]byte(listed), &body); err != nil {
		t.Fatalf("snapshot list --json: %v\n%s", err, listed)
	}

	var verified, lastKnownGood int
	for _, s := range body.Snapshots {
		if s.Phase == "SUCCESS" && s.VerificationStatus == "passed" {
			verified++
		}
		if s.LastKnownGood {
			lastKnownGood++
		}
	}

	if verified != 2 || lastKnownGood != 1 {
		t.Errorf("straight after the first create the clean machine lists %d verified points and %d last known good, want the 2 the repository holds and 1:\n%s", verified, lastKnownGood, listed)
	}

	to := filepath.Join(t.TempDir(), "restored")
	if code, out, errOut := runCaptured(t, "snapshot", "--config", clean.config, "restore", "nas/docs", "--to", to); code != exitOK {
		t.Fatalf("a restore without --snapshot straight after the first create = %d\n%s%s", code, out, errOut)
	}

	restored, err := os.ReadFile(filepath.Join(to, "a", "one.txt")) //nolint:gosec // a path this test just created.
	if err != nil {
		t.Fatalf("reading what the restore wrote: %v", err)
	}

	if string(restored) != "the newest point\n" {
		t.Errorf("the restore wrote %q, want the newest point's content", restored)
	}
}

func TestBackupSetCreate_AFirstCreateWhoseAdoptionFailsKeepsTheSet_1707(t *testing.T) {
	dead, _ := aDeadMachineWithTwoPoints(t)

	wrong := filepath.Join(t.TempDir(), "wrong.passphrase")
	if err := os.WriteFile(wrong, []byte("not-the-passphrase-this-repository-was-made-with"), 0o600); err != nil {
		t.Fatal(err)
	}

	clean := aFreshInstall(t)
	code, stdout, stderr := runCaptured(t, clean.declareOver(dead, wrong)...)
	if code != exitOK {
		t.Fatalf("a first create whose adoption cannot open the repository = %d, want the set created anyway\n%s%s", code, stdout, stderr)
	}

	if !strings.Contains(stdout, "adoption pending, a run will do it") {
		t.Errorf("the first create does not say its adoption is pending:\n%s", stdout)
	}

	if code, listed, errOut := runCaptured(t, "backup-set", "--config", clean.config, "show", "nas/docs"); code != exitOK || !strings.Contains(listed, "docs") {
		t.Errorf("the set is not there after a failed adoption = %d\n%s%s", code, listed, errOut)
	}
}

func TestBackupSetCreate_TheFirstCreateOnABrandNewRepositorySaysNothingAboutAdoption_1707(t *testing.T) {
	for name, location := range map[string]func(t *testing.T, f freshInstall) string{
		"a backup root that is not there yet": func(_ *testing.T, f freshInstall) string { return f.root },
		"an empty backup root": func(t *testing.T, f freshInstall) string {
			if err := os.MkdirAll(f.root, 0o755); err != nil {
				t.Fatal(err)
			}
			return f.root
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := aFreshInstall(t)
			code, stdout, stderr := runCaptured(t, f.create(
				"--repository-domain", "home",
				"--repository-isolation", "isolated",
				"--generate-repository-passphrase",
				"--repository-location", location(t, f),
				"--no-verify",
			)...)
			if code != exitOK {
				t.Fatalf("the first create on a brand-new repository = %d\n%s%s", code, stdout, stderr)
			}

			for _, said := range []string{"adoption", "restore points", "repository not found"} {
				if strings.Contains(stdout+stderr, said) {
					t.Errorf("the first create on a brand-new repository mentions %q, but there was nothing to adopt:\n%s%s", said, stdout, stderr)
				}
			}
		})
	}
}
