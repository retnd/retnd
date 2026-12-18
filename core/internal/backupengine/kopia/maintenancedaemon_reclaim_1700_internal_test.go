package kopia

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/repomaintenance"
)

func TestTheDaemonsScheduleReclaimsWhatAGuardedDeleteLeftBehind_1700(t *testing.T) {
	ctx := context.Background()

	clock := &testClock{now: time.Date(2026, 3, 1, 2, 0, 0, 0, time.UTC)}
	rep, blobs := clockedRepository(t, clock)

	domain, err := model.NewRepositoryDomainID("production")
	if err != nil {
		t.Fatalf("NewRepositoryDomainID: %v", err)
	}
	store, err := backupengine.NewFileMaintenanceOwnershipStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewFileMaintenanceOwnershipStore: %v", err)
	}
	fence := repomaintenance.NewFence()
	runner := repomaintenance.Runner{Owner: "instance-a", Store: store, Fence: fence}

	const (
		keptBytes   = 4 << 20
		doomedBytes = 16 << 20
	)
	keptDir, keptBody := incompressibleSource(t, keptBytes)
	doomedDir, _ := incompressibleSource(t, doomedBytes)

	kept, err := rep.Snapshot(ctx, backupengine.SnapshotRequest{Source: backupengine.Source{Host: "test-host", User: "test-user", Path: keptDir}})
	if err != nil {
		t.Fatalf("snapshotting the retained source: %v", err)
	}
	clock.Advance(time.Minute)
	doomed, err := rep.Snapshot(ctx, backupengine.SnapshotRequest{Source: backupengine.Source{Host: "test-host", User: "test-user", Path: doomedDir}})
	if err != nil {
		t.Fatalf("snapshotting the disposable source: %v", err)
	}
	before := dirBytes(t, blobs)

	clock.Advance(time.Minute)
	if err := fence.GuardSnapshots(domain, rep).DeleteSnapshot(ctx, doomed.ID); err != nil {
		t.Fatalf("the guarded delete a retention apply makes: %v", err)
	}

	dailyDir := t.TempDir()
	after := before
	var fullWindows, quickWindows int
	const days = 14
	for hour := 0; hour < days*24; hour++ {
		clock.Advance(time.Hour)

		if hour%24 == 0 {
			if err := os.WriteFile(filepath.Join(dailyDir, "daily.txt"), []byte(clock.Now().String()), 0o600); err != nil {
				t.Fatalf("writing the daily source: %v", err)
			}
			if _, err := rep.Snapshot(ctx, backupengine.SnapshotRequest{Source: backupengine.Source{Host: "test-host", User: "test-user", Path: dailyDir}}); err != nil {
				t.Fatalf("the daily backup at hour %d: %v", hour, err)
			}
		}

		result, err := runner.RunDue(ctx, domain, rep, clock.Now())
		if err != nil {
			t.Fatalf("the scheduled window at hour %d: %v", hour, err)
		}
		if !result.Attempted {
			continue
		}
		switch result.Mode {
		case backupengine.MaintenanceFull:
			fullWindows++
		case backupengine.MaintenanceQuick:
			quickWindows++
		}

		after = dirBytes(t, blobs)
		if before-after >= doomedBytes/2 {
			break
		}
	}

	t.Logf("%d full and %d quick windows; %d bytes before, %d after", fullWindows, quickWindows, before, after)

	if freed := before - after; freed < doomedBytes/2 {
		t.Errorf("after %d days on the daemon's cadence the repository gave back %d bytes of the %d the deleted snapshot was the only reference to (before %d, after %d, %d full windows)",
			days, freed, doomedBytes, before, after, fullWindows)
	}
	if fullWindows < 2 {
		t.Errorf("the reclamation landed after %d full window(s); the safety margins need at least two garbage collections, so a single window freeing it would mean they were not applied", fullWindows)
	}
	if after < keptBytes {
		t.Fatalf("the repository is down to %d bytes, less than the %d the retained snapshot occupies", after, keptBytes)
	}

	dest := t.TempDir()
	restored, err := rep.Restore(ctx, kept.ID, backupengine.RestoreRequest{TargetPath: dest, SkipOwners: true})
	if err != nil || !restored.Complete {
		t.Fatalf("restoring the retained snapshot after maintenance: %+v, %v", restored, err)
	}
	got, err := os.ReadFile(filepath.Join(dest, "payload.bin"))
	if err != nil {
		t.Fatalf("reading the restored payload: %v", err)
	}
	if !bytes.Equal(got, keptBody) {
		t.Fatalf("the restored payload does not match what was backed up")
	}
}
