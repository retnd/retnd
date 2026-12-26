package e2eproduction_test

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/repomaintenance"
	"github.com/retnd/retnd/core/internal/snapshotlifecycle"
	"github.com/retnd/retnd/core/internal/snapshotretention"
)

type epicWRunCounters struct {
	Entries                int64 `json:"entries_scanned"`
	Files                  int64 `json:"files"`
	Directories            int64 `json:"directories"`
	LogicalBytes           int64 `json:"logical_bytes"`
	SourceBytesRead        int64 `json:"source_bytes_read"`
	RepositoryBytesWritten int64 `json:"repository_bytes_written"`
	ContentReusedBytes     int64 `json:"content_reused_bytes"`
}

type epicWResult struct {
	workload                        epicWWorkload
	first                           epicWRunCounters
	second                          epicWRunCounters
	firstRun                        snapshotlifecycle.RunResult
	secondRun                       snapshotlifecycle.RunResult
	changedFiles                    int
	repositoryBytesAfterFirst       int64
	repositoryBytesAfterSecond      int64
	repositoryBytesAfterMaintenance int64
	retentionDeleted                int
	retentionKept                   int
	maintenanceAttempted            bool
	maintenanceReclaimed            int64
	restoredFiles                   int
	restoredBytes                   int64
}

func countersOf(r snapshotlifecycle.RunResult) epicWRunCounters {
	return epicWRunCounters{
		Entries:                r.Entries,
		Files:                  r.Files,
		Directories:            r.Directories,
		LogicalBytes:           r.LogicalBytes,
		SourceBytesRead:        r.SourceBytesRead,
		RepositoryBytesWritten: r.RepositoryBytesWritten,
		ContentReusedBytes:     r.ContentReusedBytes,
	}
}

func runEpicW(t *testing.T, w epicWWorkload) epicWResult {
	t.Helper()

	ctx := context.Background()
	d := newDeployment(t, deploymentOptions{createRepository: true})
	res := epicWResult{workload: w}

	seedEpicW(t, d.srcDir, w)

	var first, second snapshotlifecycle.RunResult

	measurePhase(t, "first_run", func() { first = d.mustRun(t, "w24-a") })

	res.first = countersOf(first)
	res.firstRun = first
	res.repositoryBytesAfterFirst = repositoryBytes(t, d.loc)

	res.changedFiles = changeEpicW(t, d.srcDir, w)

	measurePhase(t, "steady_run", func() { second = d.mustRun(t, "w24-b") })

	res.second = countersOf(second)
	res.secondRun = second
	res.repositoryBytesAfterSecond = repositoryBytes(t, d.loc)

	now := second.CompletedAt
	pruner := snapshotretention.Pruner{Catalog: d.journal, Repository: d.repo}

	var verdicts []snapshotretention.Verdict

	measurePhase(t, "retention_apply", func() {
		plan, err := pruner.Decide(ctx, now, d.set)
		if err != nil {
			t.Fatalf("the retention plan: %v", err)
		}

		verdicts, err = pruner.Apply(ctx, now, d.set, plan)
		if err != nil {
			t.Fatalf("the retention pass: %v", err)
		}
	})

	for _, v := range verdicts {
		switch v.Action {
		case snapshotretention.Delete:
			res.retentionDeleted++
		case snapshotretention.Keep:
			res.retentionKept++
		}
	}

	store, err := backupengine.NewFileMaintenanceOwnershipStore(filepath.Join(d.root, "state", "maintenance"))
	if err != nil {
		t.Fatalf("NewFileMaintenanceOwnershipStore: %v", err)
	}

	runner := repomaintenance.Runner{
		Owner: backupengine.MaintenanceOwner("w24-baseline"),
		Store: store,
		Fence: repomaintenance.NewFence(),
	}

	if _, err := runner.Claim(ctx, d.loc.Domain); err != nil {
		t.Fatalf("claiming maintenance for %s: %v", d.loc.Domain, err)
	}

	var maintained repomaintenance.Result

	measurePhase(t, "maintenance_window", func() {
		var err error

		maintained, err = runner.Run(ctx, d.loc.Domain, d.repo, backupengine.MaintenanceFull, now)
		if err != nil {
			t.Fatalf("a full maintenance window: %v", err)
		}
	})

	res.maintenanceAttempted = maintained.Attempted
	res.maintenanceReclaimed = maintained.Reclaimed
	res.repositoryBytesAfterMaintenance = repositoryBytes(t, d.loc)

	if w.dropSource {
		if err := os.RemoveAll(d.srcDir); err != nil {
			t.Fatalf("dropping the source before the restore: %v", err)
		}
	}

	restored := filepath.Join(t.TempDir(), "restore")

	measurePhase(t, "restore", func() {
		_, err := d.repo.Restore(ctx, backupengine.SnapshotID(second.SnapshotID), backupengine.RestoreRequest{
			TargetPath: restored,
			Conflict:   backupengine.ConflictRefuse,
			SkipOwners: true,
		})
		if err != nil {
			t.Fatalf("restoring the steady-state snapshot: %v", err)
		}
	})

	res.restoredFiles, res.restoredBytes = verifyEpicWRestore(t, restored, w)

	return res
}

func (d *deployment) mustRun(t *testing.T, runID string) snapshotlifecycle.RunResult {
	t.Helper()

	res, err := d.run(t, runID, snapshotlifecycle.VerificationOptions{})
	if err != nil || !res.Succeeded() {
		t.Fatalf("run %s: %v (phase %s, %s)", runID, err, res.Phase, res.Reason)
	}

	return res
}

func seedEpicW(t *testing.T, dir string, w epicWWorkload) {
	t.Helper()

	for g := range w.groups() {
		leaf := filepath.Dir(filepath.Join(dir, filepath.FromSlash(w.filePath(g*w.filesPerGroup))))
		if err := os.MkdirAll(leaf, 0o750); err != nil {
			t.Fatalf("creating %s: %v", leaf, err)
		}
	}

	for i := range w.files() {
		path := filepath.Join(dir, filepath.FromSlash(w.filePath(i)))
		if err := os.WriteFile(path, epicWPayload(i, 0, w.fileBytes), 0o600); err != nil {
			t.Fatalf("writing %s: %v", path, err)
		}
	}
}

func changeEpicW(t *testing.T, dir string, w epicWWorkload) int {
	t.Helper()

	changed := 0

	for i := range w.files() {
		if !w.isChanged(i) {
			continue
		}

		path := filepath.Join(dir, filepath.FromSlash(w.filePath(i)))
		if err := os.WriteFile(path, epicWPayload(i, 1, w.fileBytes), 0o600); err != nil {
			t.Fatalf("rewriting %s: %v", path, err)
		}

		changed++
	}

	return changed
}

func verifyEpicWRestore(t *testing.T, dir string, w epicWWorkload) (int, int64) {
	t.Helper()

	files, directories := 0, 0

	var bytesRestored int64

	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if path == dir {
			return nil
		}

		if entry.IsDir() {
			directories++

			return nil
		}

		info, err := entry.Info()
		if err != nil {
			return err
		}

		files++
		bytesRestored += info.Size()

		return nil
	})
	if err != nil {
		t.Fatalf("walking the restored tree under %s: %v", dir, err)
	}

	if directories != w.directories()-1 {
		t.Errorf("the restore holds %d directories; the workload holds %d below the root", directories, w.directories()-1)
	}

	mismatches := 0

	for i := 0; i < w.files(); i += epicWRestoreStride {
		got, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(w.filePath(i))))
		if err != nil {
			t.Errorf("reading the restored %s: %v", w.filePath(i), err)

			mismatches++

			continue
		}

		if !bytes.Equal(got, epicWPayload(i, w.generation(i), w.fileBytes)) {
			mismatches++

			if mismatches <= 5 {
				t.Errorf("the restored %s is not the content the source held when the snapshot was taken", w.filePath(i))
			}
		}
	}

	return files, bytesRestored
}
