package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/config"
)

func TestAnIncrementalSetAfterAVerifiedRunReadsHealthyInRestorePointWords_1707(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	ctx := context.Background()

	backupRoot := t.TempDir()
	passphrase := filepath.Join(t.TempDir(), "exported.passphrase")
	if err := os.WriteFile(passphrase, []byte("a-passphrase-long-enough-to-be-a-passphrase"), 0o600); err != nil {
		t.Fatalf("writing the passphrase: %v", err)
	}

	tree := t.TempDir()
	if err := os.WriteFile(filepath.Join(tree, "notes.txt"), []byte("one point\n"), 0o600); err != nil {
		t.Fatalf("writing the source: %v", err)
	}

	svc := openAdoptionDeployment(t, backupRoot, passphrase, tree, nil)
	for _, set := range svc.state.Load().inner.RunCycle(ctx).Sets {
		if set.Set.String() == snapshotSetID && (set.Snapshot == nil || !set.Snapshot.Succeeded()) {
			t.Fatalf("the set did not reach a restore point: %v %+v", set.Err, set.Snapshot)
		}
	}

	report, err := svc.Health(ctx)
	if err != nil {
		t.Fatalf("Health: %v", err)
	}

	var found bool
	for _, set := range report.BackupSets {
		if set.BackupSetID != snapshotSetID {
			continue
		}
		found = true

		if set.State != "HEALTHY" {
			t.Errorf("state = %s (%s), want HEALTHY after a verified restore point", set.State, set.Reason)
		}
		if strings.Contains(strings.ToLower(set.Reason), "artifact") {
			t.Errorf("reason = %q, an incremental set has restore points and no artifacts", set.Reason)
		}
		if set.NewestGoodBackupAt.IsZero() {
			t.Errorf("newest good backup is zero, so the card says never after a verified restore point")
		}
		if set.LastCompletedBackupAt.IsZero() {
			t.Errorf("last completed backup is zero, so the card says the last run was not recorded")
		}
	}

	if !found {
		t.Fatalf("the health report has no entry for %s: %+v", snapshotSetID, report.BackupSets)
	}
}

func TestAdoptedRestorePointsCarryNoDurationOfTheirOwn_1707(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	ctx := context.Background()

	backupRoot := t.TempDir()
	passphrase := filepath.Join(t.TempDir(), "exported.passphrase")
	if err := os.WriteFile(passphrase, []byte("a-passphrase-long-enough-to-be-a-passphrase"), 0o600); err != nil {
		t.Fatalf("writing the passphrase: %v", err)
	}

	tree := t.TempDir()
	if err := os.WriteFile(filepath.Join(tree, "notes.txt"), []byte("one point\n"), 0o600); err != nil {
		t.Fatalf("writing the source: %v", err)
	}

	dying := openAdoptionDeployment(t, backupRoot, passphrase, tree, nil)
	for _, set := range dying.state.Load().inner.RunCycle(ctx).Sets {
		if set.Set.String() == snapshotSetID && (set.Snapshot == nil || !set.Snapshot.Succeeded()) {
			t.Fatalf("the machine that dies did not reach a restore point: %v %+v", set.Err, set.Snapshot)
		}
	}

	own, err := dying.ListSnapshots(ctx, snapshotSetID)
	if err != nil || len(own) == 0 {
		t.Fatalf("ListSnapshots on the machine that took them: %d %v", len(own), err)
	}
	for _, s := range own {
		if s.Duration == nil {
			t.Errorf("a run this machine took has no duration, the control for the adopted case: %+v", s)
		}
	}

	clean := openAdoptionDeployment(t, backupRoot, passphrase, "", nil)
	if _, err := clean.CreateBackupSet(ctx, localBackupSetCreate("uploads-tree", t.TempDir())); err != nil {
		t.Fatalf("declaring the set on the clean machine: %v", err)
	}

	adopted, err := clean.ListSnapshots(ctx, snapshotSetID)
	if err != nil || len(adopted) == 0 {
		t.Fatalf("ListSnapshots on the clean machine: %d %v", len(adopted), err)
	}
	for _, s := range adopted {
		if !strings.HasPrefix(s.RunID, "adopted:") {
			continue
		}
		if s.Duration != nil {
			t.Errorf("adopted point %s shows a duration of %s: it is the time between the snapshot and its adoption, not a run", s.RunID, *s.Duration)
		}
	}
}

func TestAnAdoptedRestorePointIsAsOldAsItsSnapshotOnTheHealthReport_1707(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	ctx := context.Background()

	backupRoot := t.TempDir()
	passphrase := filepath.Join(t.TempDir(), "exported.passphrase")
	if err := os.WriteFile(passphrase, []byte("a-passphrase-long-enough-to-be-a-passphrase"), 0o600); err != nil {
		t.Fatalf("writing the passphrase: %v", err)
	}

	tree := t.TempDir()
	if err := os.WriteFile(filepath.Join(tree, "notes.txt"), []byte("one point\n"), 0o600); err != nil {
		t.Fatalf("writing the source: %v", err)
	}

	dying := openAdoptionDeployment(t, backupRoot, passphrase, tree, nil)
	for _, set := range dying.state.Load().inner.RunCycle(ctx).Sets {
		if set.Set.String() == snapshotSetID && (set.Snapshot == nil || !set.Snapshot.Succeeded()) {
			t.Fatalf("the machine that dies did not reach a restore point: %v %+v", set.Err, set.Snapshot)
		}
	}

	time.Sleep(1100 * time.Millisecond)
	adoptionBegan := time.Now().Truncate(time.Second)

	clean := openAdoptionDeployment(t, backupRoot, passphrase, "", nil)
	if _, err := clean.CreateBackupSet(ctx, localBackupSetCreate("uploads-tree", t.TempDir())); err != nil {
		t.Fatalf("declaring the set on the clean machine: %v", err)
	}

	report, err := clean.Health(ctx)
	if err != nil {
		t.Fatalf("Health: %v", err)
	}

	var found bool
	for _, set := range report.BackupSets {
		if set.BackupSetID != snapshotSetID {
			continue
		}
		found = true

		if set.NewestGoodBackupAt.IsZero() {
			t.Fatalf("the adopted point is not the set's newest known-good restore point: %s (%s)", set.State, set.Reason)
		}
		if !set.NewestGoodBackupAt.Before(adoptionBegan) {
			t.Errorf("newest known-good = %v, the moment it was adopted (at or after %v) rather than when its snapshot was taken, so a repository that sat for weeks reads fresh", set.NewestGoodBackupAt, adoptionBegan)
		}
		if !set.LastCompletedBackupAt.Before(adoptionBegan) {
			t.Errorf("last run = %v, the moment of adoption (at or after %v), but no run happened on this machine", set.LastCompletedBackupAt, adoptionBegan)
		}
	}

	if !found {
		t.Fatalf("the health report has no entry for %s: %+v", snapshotSetID, report.BackupSets)
	}
}
