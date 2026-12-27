package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/obs"
	"github.com/retnd/retnd/core/internal/snapshotlifecycle"
	"github.com/retnd/retnd/core/internal/state"
	"github.com/retnd/retnd/core/internal/transport"
	"github.com/retnd/retnd/core/internal/transport/rclone"
)

var fiveEntries = map[string][]byte{
	"index.txt":         []byte("index"),
	"runs/2026/db.dump": []byte("dump"),
	"runs/2026/log.txt": []byte("log"),
}

func containerLimitedTo(limit int64) fs.FS {
	return fstest.MapFS{
		"proc/meminfo":             {Data: []byte("MemTotal: 8388608 kB\n")},
		"sys/fs/cgroup/memory.max": {Data: fmt.Appendf(nil, "%d\n", limit)},
	}
}

type countingWalks struct {
	*rclone.Adapter
	walks int
}

func (c *countingWalks) Enumerate(ctx context.Context, src transport.Source, opts transport.EnumerateOptions, yield func(transport.RemoteArtifact) error) error {
	c.walks++
	return c.Adapter.Enumerate(ctx, src, opts, yield)
}

func TestRunCycle_WarnsBeforeATreeThatDoesNotFitInMemory_1871(t *testing.T) {
	t.Parallel()

	cfg, _, sourceDir := incrementalDeployment(t)
	seedTree(t, sourceDir, fiveEntries)

	svc, _ := incrementalService(t, cfg)
	walks := &countingWalks{Adapter: rclone.New()}
	svc.Transport = walks
	svc.MachineRoot = containerLimitedTo(250<<20 + 1434)

	var log bytes.Buffer
	svc.Logger = obs.New(&log, obs.LevelInfo)

	var warnings []string
	svc.OnMemoryWarning = func(set model.BackupSetID, warning string) { warnings = append(warnings, set.String()+": "+warning) }

	first := svc.RunCycle(context.Background()).Sets[0]
	if first.Err != nil || !first.Snapshot.Succeeded() {
		t.Fatalf("a warning stopped the run: %v", first.Err)
	}
	if len(warnings) != 1 {
		t.Fatalf("the first run warned %d times, want once: %q", len(warnings), warnings)
	}
	for _, want := range []string{"production/uploads-tree: ", "at least 3", "250.0 MiB", "/sys/fs/cgroup/memory.max", "exclude_paths", "max_entries"} {
		if !strings.Contains(warnings[0], want) {
			t.Errorf("the first run's warning does not say %q: %q", want, warnings[0])
		}
	}
	if walks.walks != 2 {
		t.Errorf("the first run walked the source %d times, want 2: one bounded count and the snapshot", walks.walks)
	}

	warned := strings.Index(log.String(), `"event":"snapshot_memory_warning"`)
	started := strings.Index(log.String(), `"event":"snapshot_phase"`)
	if warned < 0 || started < 0 || warned > started {
		t.Errorf("the warning is not in the log before the run's first phase:\n%s", log.String())
	}

	walks.walks = 0
	second := svc.RunCycle(context.Background()).Sets[0]
	if second.Err != nil {
		t.Fatalf("second run: %v", second.Err)
	}
	if len(warnings) != 2 || !strings.Contains(warnings[1], "about 5 ") || strings.Contains(warnings[1], "at least") {
		t.Errorf("the second run does not warn once with the recorded count of 5: %q", warnings)
	}
	if walks.walks != 1 {
		t.Errorf("the second run walked the source %d times, want only the snapshot's own walk", walks.walks)
	}
}

func TestRunCycle_SaysNothingWithoutAReasonToWarn_1871(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		root    fs.FS
		ceiling int
		walks   int
	}{
		{"the tree fits exactly", containerLimitedTo(250<<20 + 3584), 0, 2},
		{"memory cannot be read", fstest.MapFS{}, 0, 1},
		{"the ceiling already keeps the run inside the limit", containerLimitedTo(250<<20 + 3584), 5, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			cfg, _, sourceDir := incrementalDeployment(t)
			seedTree(t, sourceDir, fiveEntries)
			cfg.Sources[0].BackupSets[0].MaxEntries = tc.ceiling

			svc, _ := incrementalService(t, cfg)
			walks := &countingWalks{Adapter: rclone.New()}
			svc.Transport = walks
			svc.MachineRoot = tc.root
			svc.OnMemoryWarning = func(_ model.BackupSetID, warning string) { t.Errorf("warned: %q", warning) }

			set := svc.RunCycle(context.Background()).Sets[0]
			if set.Err != nil {
				t.Fatalf("run: %v", set.Err)
			}
			if walks.walks != tc.walks {
				t.Errorf("walked the source %d times, want %d", walks.walks, tc.walks)
			}
		})
	}
}

func TestRunCycle_AnEntryCeilingRefusesOneOverAndKeepsTheRestorePoint_1871(t *testing.T) {
	t.Parallel()

	cfg, bs, sourceDir := incrementalDeployment(t)
	seedTree(t, sourceDir, fiveEntries)
	cfg.Sources[0].BackupSets[0].MaxEntries = 5

	svc, journal := incrementalService(t, cfg)
	ctx := context.Background()

	atTheCeiling := svc.RunCycle(ctx).Sets[0]
	if atTheCeiling.Err != nil || !atTheCeiling.Snapshot.Succeeded() {
		t.Fatalf("a tree of exactly max_entries was refused: %v", atTheCeiling.Err)
	}
	kept := atTheCeiling.Snapshot.Run

	seedTree(t, sourceDir, map[string][]byte{"runs/one-more.txt": []byte("more")})

	refused := svc.RunCycle(ctx).Sets[0]
	if !errors.Is(refused.Err, snapshotlifecycle.ErrEntryCeilingExceeded) {
		t.Fatalf("one entry over the ceiling ended with %v, want ErrEntryCeilingExceeded", refused.Err)
	}
	const sentence = "SNAPSHOT_ENTRY_CEILING_EXCEEDED: the source holds more than the 5 files and directories max_entries allows, so this run stopped and stored no restore point; earlier restore points are unchanged"
	if refused.Err.Error() != sentence {
		t.Errorf("the refusal reads %q, want %q", refused.Err, sentence)
	}
	if run := refused.Snapshot.Run; run.Phase != state.PhaseFailed || run.SnapshotID != "" || run.Reason != sentence {
		t.Errorf("the refused run is recorded as %s, snapshot %q, reason %q", run.Phase, run.SnapshotID, run.Reason)
	}
	assertOneSnapshotPerRun(t, cfg, bs, 1)

	lkg, err := journal.LastKnownGoodSnapshot(ctx, snapshotLineage(bs))
	if err != nil || lkg.RunID != kept.RunID {
		t.Fatalf("the restore point after a refusal is %q, %v; want %q", lkg.RunID, err, kept.RunID)
	}
	want := map[string]string{}
	for name, body := range fiveEntries {
		want[name] = sumOf(body)
	}
	assertRestoreMatches(t, cfg, bs, backupengine.SnapshotID(kept.SnapshotID), want)
	if _, err := svc.RestoreSnapshot(ctx, SnapshotRestoreRequest{
		SourceName: "production", SetName: "uploads-tree", TargetPath: filepath.Join(t.TempDir(), "restored"),
	}); err != nil {
		t.Errorf("the earlier restore point no longer restores: %v", err)
	}

	cfg.Sources[0].BackupSets[0].MaxEntries = 0
	if after := svc.RunCycle(ctx).Sets[0]; after.Err != nil {
		t.Errorf("the set does not run again once the ceiling is gone: %v", after.Err)
	}
}
