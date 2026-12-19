package service

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/retnd/retnd/core/internal/app"
	"github.com/retnd/retnd/core/internal/config"
)

func TestADeadMachinesIncompletePointNeverBecomesTheCleanMachinesRestorePoint_1707(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	ctx := context.Background()

	backupRoot := t.TempDir()
	passphrase := filepath.Join(t.TempDir(), "exported.passphrase")
	if err := os.WriteFile(passphrase, []byte("a-passphrase-long-enough-to-be-a-passphrase"), 0o600); err != nil {
		t.Fatalf("writing the exported passphrase: %v", err)
	}

	tree := t.TempDir()
	dying := openAdoptionDeployment(t, backupRoot, passphrase, tree, nil)

	if err := os.WriteFile(filepath.Join(tree, "notes.txt"), []byte("the complete point\n"), 0o600); err != nil {
		t.Fatalf("writing the source: %v", err)
	}

	for _, set := range dying.state.Load().inner.RunCycle(ctx).Sets {
		if set.Set.String() == snapshotSetID && (set.Snapshot == nil || !set.Snapshot.Succeeded()) {
			t.Fatalf("the first pass did not reach a restore point: %v %+v", set.Err, set.Snapshot)
		}
	}

	if err := os.WriteFile(filepath.Join(tree, `a-name-the-pass-refuses\with-a-backslash.txt`), []byte("left out\n"), 0o600); err != nil {
		t.Fatalf("writing the source: %v", err)
	}

	if err := os.WriteFile(filepath.Join(tree, "notes.txt"), []byte("the pass that missed a file\n"), 0o600); err != nil {
		t.Fatalf("writing the source: %v", err)
	}

	dying.state.Load().inner.RunCycle(ctx)

	before, err := dying.ListSnapshots(ctx, snapshotSetID)
	if err != nil {
		t.Fatalf("ListSnapshots on the machine that dies: %v", err)
	}

	var complete, incomplete string
	for _, s := range before {
		switch {
		case s.LastKnownGood:
			complete = s.SnapshotID
		case s.SnapshotID != "" && s.SourceComplete != nil && !*s.SourceComplete:
			incomplete = s.SnapshotID
		}
	}

	if complete == "" || incomplete == "" {
		t.Fatalf("the machine that dies holds complete point %q and incomplete kept point %q, want both: %+v", complete, incomplete, before)
	}

	clean := openAdoptionDeployment(t, backupRoot, passphrase, "", nil)
	if _, err := clean.CreateBackupSet(ctx, localBackupSetCreate("uploads-tree", t.TempDir())); err != nil {
		t.Fatalf("declaring the set on the clean machine: %v", err)
	}

	found, err := clean.ListSnapshots(ctx, snapshotSetID)
	if err != nil {
		t.Fatalf("ListSnapshots on the clean machine: %v", err)
	}

	var restorePoint string
	var listed bool
	for _, s := range found {
		if s.LastKnownGood {
			restorePoint = s.SnapshotID
		}

		if s.SnapshotID == incomplete {
			listed = true
		}
	}

	if restorePoint != complete {
		t.Errorf("the clean machine's last known good is %q, want the older complete point %q and never the incomplete %q", restorePoint, complete, incomplete)
	}

	if !listed {
		t.Errorf("the clean machine doesn't list the incomplete point %q, so nobody can restore it by name", incomplete)
	}

	result, err := clean.state.Load().inner.RestoreSnapshot(ctx, app.SnapshotRestoreRequest{
		SourceName: "production",
		SetName:    "uploads-tree",
		TargetPath: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("a restore without a snapshot id on the clean machine failed: %v", err)
	}

	if result.SnapshotID != complete {
		t.Errorf("the restore read %s, want the complete point %s", result.SnapshotID, complete)
	}

	named := t.TempDir()
	if _, err := clean.state.Load().inner.RestoreSnapshot(ctx, app.SnapshotRestoreRequest{
		SourceName: "production",
		SetName:    "uploads-tree",
		SnapshotID: incomplete,
		TargetPath: named,
	}); err != nil {
		t.Fatalf("restoring the incomplete point by name failed, and it may be the only copy of what it holds: %v", err)
	}

	body, err := os.ReadFile(filepath.Join(named, "notes.txt")) //nolint:gosec // a path this test just created.
	if err != nil {
		t.Fatalf("reading what the named restore wrote: %v", err)
	}

	if string(body) != "the pass that missed a file\n" {
		t.Errorf("the named restore wrote %q, want the incomplete point's content", body)
	}
}
