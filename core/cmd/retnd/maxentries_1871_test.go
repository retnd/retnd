package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/internal/app"
	"github.com/retnd/retnd/core/internal/model"
)

func TestRunPrintsAMemoryWarningOnItsOwnLine_1871(t *testing.T) {
	set, err := model.NewBackupSetID("nas", "docs")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	snapshotNotices(&out, app.CycleReport{Sets: []app.BackupSetCycleResult{
		{Set: set, Snapshot: &app.SnapshotSetResult{MemoryWarning: "this run may not fit in memory"}},
		{Set: set, Snapshot: &app.SnapshotSetResult{}},
		{Set: set},
	}})
	if want := "retnd: nas/docs: warning: this run may not fit in memory\n"; out.String() != want {
		t.Errorf("printed %q, want %q", out.String(), want)
	}
}

func TestBackupSetMaxEntriesFromATerminal_1871(t *testing.T) {
	configPath := aDeploymentWithARepositoryDomain(t)
	keyPath := writeTestPrivateKey(t)

	if code, out, errOut := runCLI(t, incrementalCreateArgs(configPath, keyPath, "api/uploads", "--max-entries", "500000")...); code != exitOK {
		t.Fatalf("create --max-entries exited %d\n%s\n%s", code, out, errOut)
	}
	if written := readFile(t, configPath); !strings.Contains(written, "max_entries: 500000") {
		t.Fatalf("create did not write max_entries:\n%s", written)
	}
	if _, out, _ := runCLI(t, "backup-set", "--config", configPath, "show", "api/uploads"); !strings.Contains(out, "\n  max_entries: 500000\n") {
		t.Errorf("show does not print the ceiling:\n%s", out)
	}

	patch := func(value string) (int, string) {
		code, out, errOut := runCLI(t, "backup-set", "--config", configPath, "patch", "api/uploads", "--max-entries", value)
		return code, out + errOut
	}
	if code, out := patch("1000"); code != exitOK {
		t.Fatalf("patch --max-entries 1000 exited %d\n%s", code, out)
	}
	if written := readFile(t, configPath); !strings.Contains(written, "max_entries: 1000\n") {
		t.Errorf("patch did not change max_entries:\n%s", written)
	}
	if code, out := patch("-5"); code == exitOK || !strings.Contains(out, "max_entries") {
		t.Errorf("patch --max-entries -5 exited %d\n%s", code, out)
	}
	if code, out := patch("0"); code != exitOK {
		t.Fatalf("patch --max-entries 0 exited %d\n%s", code, out)
	}
	if written := readFile(t, configPath); strings.Contains(written, "max_entries") {
		t.Errorf("0 did not take the ceiling away:\n%s", written)
	}
}

func TestRunPrintsWhyAnEntryCeilingStoppedIt_1871(t *testing.T) {
	f := aFreshInstall(t)
	if err := os.WriteFile(filepath.Join(f.src, "a", "two.txt"), []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := runCaptured(t, f.create(
		"--repository-domain", "home", "--repository-isolation", "isolated", "--generate-repository-passphrase",
		"--repository-location", f.root, "--max-entries", "2",
	)...); code != exitOK {
		t.Fatalf("create exited %d\n%s%s", code, out, errOut)
	}

	code, _, stderr := runCaptured(t, "run", "--config", f.config)
	if code != exitFailure {
		t.Errorf("run over the ceiling exited %d, want %d", code, exitFailure)
	}
	if !strings.Contains(stderr, "nas/docs: SNAPSHOT_ENTRY_CEILING_EXCEEDED: the source holds more than the 2 files and directories") {
		t.Errorf("run does not print why it stopped:\n%s", stderr)
	}
}
