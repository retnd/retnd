package service

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/retnd/retnd/core/internal/app"
	"github.com/retnd/retnd/core/internal/config"
)

func openAdoptionDeployment(t *testing.T, backupRoot, passphrase, tree string, logTo io.Writer) *BackupService {
	t.Helper()

	configPath := writeTestConfigFileWithRetention(t,
		"retention:\n  timezone: UTC\n  week_starts_on: monday\n"+
			"incremental_engine:\n  enabled: true\n"+
			"capacity:\n  backup_root: "+backupRoot+"\n"+
			"repository_domains:\n"+
			"  - id: production\n"+
			"    isolation: shared\n"+
			"    passphrase:\n"+
			"      file: "+passphrase+"\n")

	if tree != "" {
		existing, err := os.ReadFile(configPath) //nolint:gosec // a path this test just created.
		if err != nil {
			t.Fatalf("reading the fixture configuration: %v", err)
		}

		source := "sources:\n  - id: production\n    backup_sets:\n"
		incremental := "      - id: uploads-tree\n" +
			"        uuid: 6f1d2b7a-1c4e-4f8b-9a2d-3e5c7b9d1f00\n" +
			"        engine: kopia\n" +
			"        repository_domain: production\n" +
			"        source_consistency: live_best_effort\n" +
			"        verification_level: structural\n" +
			"        remote:\n" +
			"          type: local\n" +
			"        remote_path: " + tree + "\n" +
			"        stale_after: 24h\n"

		if !strings.Contains(string(existing), source) {
			t.Fatalf("the fixture configuration no longer declares %q", source)
		}

		if err := os.WriteFile(configPath, []byte(strings.Replace(string(existing), source, source+incremental, 1)), 0o600); err != nil {
			t.Fatalf("writing the fixture configuration: %v", err)
		}
	}

	svc, cleanup, err := OpenWith(context.Background(), configPath, OpenOptions{LogTo: logTo})
	if err != nil {
		t.Fatalf("OpenWith: %v", err)
	}

	t.Cleanup(func() { _ = cleanup() })

	return svc
}

func TestDeclaringASetOnACleanMachineFindsTheRepositorysRestorePoints_1707(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	ctx := context.Background()

	backupRoot := t.TempDir()
	passphrase := filepath.Join(t.TempDir(), "exported.passphrase")
	if err := os.WriteFile(passphrase, []byte("a-passphrase-long-enough-to-be-a-passphrase"), 0o600); err != nil {
		t.Fatalf("writing the exported passphrase: %v", err)
	}

	tree := t.TempDir()
	dying := openAdoptionDeployment(t, backupRoot, passphrase, tree, nil)

	for _, body := range []string{"the first point\n", "the newest point\n"} {
		if err := os.WriteFile(filepath.Join(tree, "notes.txt"), []byte(body), 0o600); err != nil {
			t.Fatalf("writing the source: %v", err)
		}

		report := dying.state.Load().inner.RunCycle(ctx)
		for _, set := range report.Sets {
			if set.Set.String() == snapshotSetID && (set.Snapshot == nil || !set.Snapshot.Succeeded()) {
				t.Fatalf("the machine that dies did not reach a restore point: %v %+v", set.Err, set.Snapshot)
			}
		}
	}

	before, err := dying.ListSnapshots(ctx, snapshotSetID)
	if err != nil {
		t.Fatalf("ListSnapshots on the machine that dies: %v", err)
	}

	var newest string
	for _, s := range before {
		if s.LastKnownGood {
			newest = s.SnapshotID
		}
	}

	if len(before) != 2 || newest == "" {
		t.Fatalf("the machine that dies holds %d snapshots and last known good %q, want 2 and one of them", len(before), newest)
	}

	clean := openAdoptionDeployment(t, backupRoot, passphrase, "", nil)
	if _, err := clean.CreateBackupSet(ctx, localBackupSetCreate("uploads-tree", t.TempDir())); err != nil {
		t.Fatalf("declaring the set on the clean machine: %v", err)
	}

	found, err := clean.ListSnapshots(ctx, snapshotSetID)
	if err != nil {
		t.Fatalf("ListSnapshots on the clean machine: %v", err)
	}

	var verified int
	var restorePoint string
	for _, s := range found {
		if s.Phase == "SUCCESS" && s.VerificationStatus == "passed" {
			verified++
		}

		if s.LastKnownGood {
			restorePoint = s.SnapshotID
		}
	}

	if verified != 2 {
		t.Errorf("the clean machine lists %d verified restore points of the 2 the repository holds for %s: %+v", verified, snapshotSetID, found)
	}

	if restorePoint != newest {
		t.Errorf("the clean machine's last known good is %q, want the newest point %q", restorePoint, newest)
	}

	target := t.TempDir()
	result, err := clean.state.Load().inner.RestoreSnapshot(ctx, app.SnapshotRestoreRequest{
		SourceName: "production",
		SetName:    "uploads-tree",
		TargetPath: target,
	})
	if err != nil {
		t.Fatalf("a restore without a snapshot id on the clean machine failed: %v", err)
	}

	if result.SnapshotID != newest {
		t.Errorf("the restore read %s, want the newest point %s", result.SnapshotID, newest)
	}

	body, err := os.ReadFile(filepath.Join(target, "notes.txt")) //nolint:gosec // a path this test just created.
	if err != nil {
		t.Fatalf("reading what the restore wrote: %v", err)
	}

	if string(body) != "the newest point\n" {
		t.Errorf("the restore wrote %q, want the newest point's content", body)
	}
}

type configLockProbe struct {
	mu   sync.Mutex
	svc  *BackupService
	seen int
	held int
}

func (p *configLockProbe) Write(line []byte) (int, error) {
	if !bytes.Contains(line, []byte("adopted:")) {
		return len(line), nil
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if p.svc == nil {
		return len(line), nil
	}

	free := p.svc.configMu.TryLock()
	if free {
		p.svc.configMu.Unlock()
	}

	p.seen++

	if !free {
		p.held++
	}

	return len(line), nil
}

func TestDeclaringASetOnACleanMachineAdoptsWithoutHoldingTheConfigurationLock_1707(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	ctx := context.Background()

	backupRoot := t.TempDir()
	passphrase := filepath.Join(t.TempDir(), "exported.passphrase")
	if err := os.WriteFile(passphrase, []byte("a-passphrase-long-enough-to-be-a-passphrase"), 0o600); err != nil {
		t.Fatalf("writing the exported passphrase: %v", err)
	}

	tree := t.TempDir()
	if err := os.WriteFile(filepath.Join(tree, "notes.txt"), []byte("the only point\n"), 0o600); err != nil {
		t.Fatalf("writing the source: %v", err)
	}

	dying := openAdoptionDeployment(t, backupRoot, passphrase, tree, nil)
	for _, set := range dying.state.Load().inner.RunCycle(ctx).Sets {
		if set.Set.String() == snapshotSetID && (set.Snapshot == nil || !set.Snapshot.Succeeded()) {
			t.Fatalf("the machine that dies did not reach a restore point: %v %+v", set.Err, set.Snapshot)
		}
	}

	probe := &configLockProbe{}
	clean := openAdoptionDeployment(t, backupRoot, passphrase, "", probe)

	probe.mu.Lock()
	probe.svc = clean
	probe.mu.Unlock()

	if _, err := clean.CreateBackupSet(ctx, localBackupSetCreate("uploads-tree", t.TempDir())); err != nil {
		t.Fatalf("declaring the set on the clean machine: %v", err)
	}

	probe.mu.Lock()
	defer probe.mu.Unlock()

	if probe.seen == 0 {
		t.Fatal("the declare adopted nothing, so this test can't say what it held while adopting")
	}

	if probe.held != 0 {
		t.Errorf("%d of the %d adoption log lines were written while the declare held the configuration lock: every other configuration write waits on verifying the repository's points", probe.held, probe.seen)
	}
}
