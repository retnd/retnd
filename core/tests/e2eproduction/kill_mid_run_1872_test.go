package e2eproduction_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/repomaintenance"
	"github.com/retnd/retnd/core/internal/snapshotlifecycle"
	"github.com/retnd/retnd/core/internal/state"
	"github.com/retnd/retnd/core/internal/testenv/killtree"
)

const (
	killMidRunRootEnv = "RETND_1872_RUN_ROOT"
	killMidRunIDEnv   = "RETND_1872_RUN_ID"

	killMidRunPackBytes = 20 << 20
)

func TestKillMidRunChildProcess_1872(t *testing.T) {
	root := os.Getenv(killMidRunRootEnv)
	if root == "" {
		t.Skip("helper process only; driven by TestAKillInsideABigRunLosesNoRestorePoint_1872")
	}

	d := newDeployment(t, deploymentOptions{root: root})
	d.requireRun(t, os.Getenv(killMidRunIDEnv))
}

func (d *deployment) requireRun(t *testing.T, runID string) backupengine.SnapshotID {
	t.Helper()

	res, err := d.run(t, runID, snapshotlifecycle.VerificationOptions{})
	if err != nil || !res.Succeeded() {
		t.Fatalf("run %s: %v (phase %s, %s)", runID, err, res.Phase, res.Reason)
	}

	return backupengine.SnapshotID(res.SnapshotID)
}

func (d *deployment) dataPacks(t *testing.T) (count int, size int64) {
	t.Helper()

	dir, err := backupengine.ReservedLocalDir(d.loc.Root, d.loc.Domain)
	if err != nil {
		t.Fatalf("ReservedLocalDir: %v", err)
	}

	err = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}

		if err != nil {
			return err
		}

		rel, err := filepath.Rel(dir, path)
		if err != nil || entry.IsDir() || !strings.HasPrefix(rel, "p") || !strings.HasSuffix(rel, ".f") {
			return err
		}

		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}

		if err != nil {
			return err
		}

		count++
		size += info.Size()

		return nil
	})
	if err != nil {
		t.Fatalf("listing the packs under %s: %v", dir, err)
	}

	return count, size
}

func (d *deployment) killRunAfterPacks(t *testing.T, runID string, packs int) {
	t.Helper()

	before, _ := d.dataPacks(t)

	var out bytes.Buffer

	cmd := killtree.ChildTest("TestKillMidRunChildProcess_1872", killMidRunRootEnv+"="+d.root, killMidRunIDEnv+"="+runID)
	cmd.Stdout, cmd.Stderr = &out, &out

	if err := cmd.Start(); err != nil {
		t.Fatalf("starting the run: %v", err)
	}

	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()

	for {
		select {
		case err := <-ended:
			t.Fatalf("run %s ended (%v) before it had written %d packs, so nothing was killed:\n%s", runID, err, packs, out.String())
		case <-time.After(time.Millisecond):
		}

		if now, _ := d.dataPacks(t); now-before >= packs {
			break
		}
	}

	if err := cmd.Process.Kill(); err != nil {
		t.Fatalf("killing run %s: %v", runID, err)
	}

	if err := <-ended; !killtree.DiedOfSIGKILL(err) {
		t.Fatalf("run %s ended with %v and not by SIGKILL:\n%s", runID, err, out.String())
	}
}

func (d *deployment) requireOnlyListed(t *testing.T, points map[backupengine.SnapshotID]killtree.Tree, when string) {
	t.Helper()

	listed, err := d.repo.ListSnapshots(context.Background(), d.snapshotSource())
	if err != nil {
		t.Fatalf("%s: listing the snapshots: %v", when, err)
	}

	if len(listed) != len(points) {
		t.Fatalf("%s: the repository lists %d snapshots and %d runs finished", when, len(listed), len(points))
	}
}

func (d *deployment) requireRestorePoints(t *testing.T, points map[backupengine.SnapshotID]killtree.Tree, when string) {
	t.Helper()

	d.requireOnlyListed(t, points, when)

	for id, tree := range points {
		target := filepath.Join(t.TempDir(), "restored")

		report, err := d.repo.Restore(context.Background(), id, backupengine.RestoreRequest{
			TargetPath: target,
			Conflict:   backupengine.ConflictRefuse,
			SkipOwners: true,
		})
		if err != nil || !report.Complete {
			t.Fatalf("%s: restoring %s (generation %d): %+v, %v", when, id, tree.Generation, report, err)
		}

		if err := tree.Compare(target); err != nil {
			t.Fatalf("%s: restoring %s: %v", when, id, err)
		}

		if err := os.RemoveAll(target); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAKillInsideABigRunLosesNoRestorePoint_1872(t *testing.T) {
	ctx := context.Background()
	d := newDeployment(t, deploymentOptions{createRepository: true})
	tree := killtree.Tree{Files: killMidRunFiles, FileBytes: killMidRunFileBytes}
	points := map[backupengine.SnapshotID]killtree.Tree{}

	for tree.Generation = 1; tree.Generation <= 2; tree.Generation++ {
		if err := tree.Write(d.srcDir); err != nil {
			t.Fatal(err)
		}

		points[d.requireRun(t, fmt.Sprintf("run-%d", tree.Generation))] = tree
	}

	good, err := d.journal.LastKnownGoodSnapshot(ctx, setUUID)
	if err != nil {
		t.Fatalf("the restore point before the kills: %v", err)
	}

	if err := tree.Write(d.srcDir); err != nil {
		t.Fatal(err)
	}

	for i, packs := range []int{1, int(tree.OwnBytes() / killMidRunPackBytes / 2)} {
		runID := fmt.Sprintf("run-killed-%d", i)
		_, sizeBefore := d.dataPacks(t)

		closeDeployment(t, d)
		d.killRunAfterPacks(t, runID, packs)

		d = newDeployment(t, deploymentOptions{root: d.root})

		_, sizeAfter := d.dataPacks(t)
		t.Logf("%s: killed with %d of about %d new bytes in the repository", runID, sizeAfter-sizeBefore, tree.OwnBytes())

		if sizeAfter-sizeBefore >= tree.OwnBytes() {
			t.Errorf("%s: %d new bytes were stored and the tree has %d, so the upload was over", runID, sizeAfter-sizeBefore, tree.OwnBytes())
		}

		killed, err := d.journal.GetSnapshotRun(ctx, runID)
		if err != nil {
			t.Fatalf("the row of %s: %v", runID, err)
		}

		if killed.Phase != state.PhaseSnapshotWrite {
			t.Errorf("%s was killed in phase %s, not while it wrote the snapshot", runID, killed.Phase)
		}

		d.requireOnlyListed(t, points, "before reconciling "+runID)

		if _, err := d.reconcile(t); err != nil {
			t.Fatalf("reconciling after %s: %v", runID, err)
		}

		resolved, err := d.journal.GetSnapshotRun(ctx, runID)
		if err != nil {
			t.Fatalf("the row of %s after reconciling: %v", runID, err)
		}

		if !resolved.Phase.Terminal() || resolved.Phase.Advertised() {
			t.Errorf("reconciling left %s in phase %s", runID, resolved.Phase)
		}

		if lkg, err := d.journal.LastKnownGoodSnapshot(ctx, setUUID); err != nil || lkg.RunID != good.RunID {
			t.Errorf("the restore point after %s is %s (%v), it was %s", runID, lkg.RunID, err, good.RunID)
		}

		d.requireRestorePoints(t, points, "after "+runID)
	}

	points[d.requireRun(t, "run-3")] = tree
	d.requireRestorePoints(t, points, "after the next run")

	store, err := backupengine.NewFileMaintenanceOwnershipStore(filepath.Join(d.root, "state", "maintenance"))
	if err != nil {
		t.Fatalf("NewFileMaintenanceOwnershipStore: %v", err)
	}

	runner := repomaintenance.Runner{Owner: "instance-a", Store: store, Fence: repomaintenance.NewFence()}

	maintained, err := runner.RunDue(ctx, d.loc.Domain, d.repo, time.Now())
	if err != nil || !maintained.Ran || maintained.Mode != backupengine.MaintenanceFull {
		t.Fatalf("the next full maintenance: ran %v, mode %q: %v", maintained.Ran, maintained.Mode, err)
	}

	d.requireRestorePoints(t, points, "after the next maintenance")
}
