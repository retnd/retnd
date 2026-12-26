package kopia

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/kopia/kopia/repo"
	"github.com/kopia/kopia/repo/blob"
	"github.com/kopia/kopia/repo/blob/filesystem"
	"github.com/kopia/kopia/repo/maintenance"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/repomaintenance"
	"github.com/retnd/retnd/core/tests/killtree"
)

const maintenanceKillChildEnv = "RETND_1872_MAINTENANCE_CHILD"

type maintenanceKillPoint struct {
	Name       string
	Operation  string
	Blobs      string
	Unfinished maintenance.TaskType
}

type maintenanceWindow struct {
	Config    string
	Blobs     string
	Ownership string
	Now       time.Time
	Points    []maintenanceKillPoint
}

type killingStorage struct {
	clockedStorage

	mu     sync.Mutex
	points []maintenanceKillPoint
}

func (s *killingStorage) PutBlob(ctx context.Context, id blob.ID, data blob.Bytes, opts blob.PutOptions) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.clockedStorage.PutBlob(ctx, id, data, opts); err != nil {
		return err
	}

	s.dieAt("put", id)

	return nil
}

func (s *killingStorage) DeleteBlob(ctx context.Context, id blob.ID) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if epoch := indexEpoch(string(id)); epoch != "" {
		left := 0

		err := s.ListBlobs(ctx, blob.ID(epoch), func(blob.Metadata) error {
			left++

			return nil
		})
		if err != nil {
			return err
		}

		if left == 1 {
			s.dieAt("last delete", id)
		}
	}

	if err := s.clockedStorage.DeleteBlob(ctx, id); err != nil {
		return err
	}

	s.dieAt("delete", id)

	return nil
}

func indexEpoch(id string) string {
	return regexp.MustCompile("^xn[0-9]+_").FindString(id)
}

func (s *killingStorage) dieAt(operation string, id blob.ID) {
	for _, p := range s.points {
		if p.Operation == operation && regexp.MustCompile(p.Blobs).MatchString(string(id)) {
			fmt.Printf("KILLED_AT %s: %s %s\n", p.Name, operation, id)

			_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)

			select {}
		}
	}
}

func (w maintenanceWindow) open(t *testing.T) *repository {
	t.Helper()

	clock := &testClock{now: w.Now}
	registerClock(w.Blobs, clock)

	rep, err := repo.Open(context.Background(), w.Config, clockedPassphrase, &repo.Options{TimeNowFunc: clock.Now})
	if err != nil {
		t.Fatalf("opening the repository: %v", err)
	}

	return &repository{rep: rep, direct: rep.(repo.DirectRepository), adapter: New(WithClock(clock.Now))}
}

func (w maintenanceWindow) runDue(t *testing.T, rep *repository) {
	t.Helper()

	store, err := backupengine.NewFileMaintenanceOwnershipStore(w.Ownership)
	if err != nil {
		t.Fatalf("NewFileMaintenanceOwnershipStore: %v", err)
	}

	runner := repomaintenance.Runner{Owner: "instance-a", Store: store, Fence: repomaintenance.NewFence()}

	result, err := runner.RunDue(context.Background(), maintenanceKillDomain(t), rep, w.Now)
	if err != nil || !result.Ran || result.Mode != backupengine.MaintenanceFull {
		t.Fatalf("the full maintenance window at %s: ran %v, mode %q, %s: %v", w.Now, result.Ran, result.Mode, result.Reason, err)
	}
}

func maintenanceKillDomain(t *testing.T) model.RepositoryDomainID {
	t.Helper()

	domain, err := model.NewRepositoryDomainID("production")
	if err != nil {
		t.Fatalf("NewRepositoryDomainID: %v", err)
	}

	return domain
}

func TestMaintenanceKillChildProcess_1872(t *testing.T) {
	encoded := os.Getenv(maintenanceKillChildEnv)
	if encoded == "" {
		t.Skip("helper process only; driven by TestAKillInsideFullMaintenanceLosesNoRestorePoint_1872")
	}

	var w maintenanceWindow
	if err := json.Unmarshal([]byte(encoded), &w); err != nil {
		t.Fatalf("decoding the window: %v", err)
	}

	blob.AddSupportedStorage(clockedStorageType, filesystem.Options{},
		func(ctx context.Context, opts *filesystem.Options, create bool) (blob.Storage, error) {
			st, err := filesystem.New(ctx, opts, create)
			if err != nil {
				return nil, err
			}

			return &killingStorage{
				clockedStorage: clockedStorage{Storage: st, opts: *opts, clock: clockFor(opts.Path)},
				points:         w.Points,
			}, nil
		})

	rep := w.open(t)
	w.runDue(t, rep)

	if err := rep.Close(context.Background()); err != nil {
		t.Fatalf("closing the repository: %v", err)
	}
}

type maintenanceKillFixture struct {
	window maintenanceWindow
	points map[backupengine.SnapshotID]killtree.Tree
}

func (f *maintenanceKillFixture) snapshot(t *testing.T, rep *repository, dir string, tree killtree.Tree) backupengine.SnapshotID {
	t.Helper()

	if err := tree.Write(dir); err != nil {
		t.Fatal(err)
	}

	info, err := rep.Snapshot(context.Background(), backupengine.SnapshotRequest{
		Source: backupengine.Source{Host: "test-host", User: "test-user", Path: dir},
	})
	if err != nil {
		t.Fatalf("snapshotting generation %d: %v", tree.Generation, err)
	}

	f.points[info.ID] = tree

	return info.ID
}

func (f *maintenanceKillFixture) requireEveryRestorePoint(t *testing.T, rep *repository, when string) {
	t.Helper()

	for id, tree := range f.points {
		target := filepath.Join(t.TempDir(), "restored")

		report, err := rep.Restore(context.Background(), id, backupengine.RestoreRequest{TargetPath: target, SkipOwners: true})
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

func (f *maintenanceKillFixture) runChild(t *testing.T) string {
	t.Helper()

	encoded, err := json.Marshal(f.window)
	if err != nil {
		t.Fatal(err)
	}

	out, err := killtree.StartChild(t, os.Args[0], "TestMaintenanceKillChildProcess_1872", maintenanceKillChildEnv+"="+string(encoded)).Wait()
	if err == nil {
		return ""
	}

	_, line, announced := strings.Cut(out, "KILLED_AT ")
	if !killtree.DiedOfSIGKILL(err) || !announced {
		t.Fatalf("the maintenance process ended with %v and not at a kill point", err)
	}

	line, _, _ = strings.Cut(line, "\n")

	return line
}

func blobIDs(t *testing.T, rep *repository, prefix string) []string {
	t.Helper()

	var ids []string

	err := rep.direct.BlobReader().ListBlobs(context.Background(), blob.ID(prefix), func(m blob.Metadata) error {
		ids = append(ids, string(m.BlobID))

		return nil
	})
	if err != nil {
		t.Fatalf("listing the blobs under %s: %v", prefix, err)
	}

	return ids
}

func TestAKillInsideFullMaintenanceLosesNoRestorePoint_1872(t *testing.T) {
	ctx := context.Background()
	clock := &testClock{now: time.Date(2026, 3, 1, 2, 0, 0, 0, time.UTC)}
	rep, blobs := clockedRepository(t, clock)

	f := &maintenanceKillFixture{
		window: maintenanceWindow{Config: rep.direct.ConfigFilename(), Blobs: blobs, Ownership: t.TempDir()},
		points: map[backupengine.SnapshotID]killtree.Tree{},
	}

	bigDir, dailyDir := t.TempDir(), t.TempDir()
	tree := killtree.Tree{Files: maintenanceKillFiles, FileBytes: maintenanceKillFileBytes, Generation: 1}

	f.snapshot(t, rep, bigDir, tree)

	beforeDoomed := blobIDs(t, rep, "p")

	clock.Advance(time.Minute)

	tree.Generation = 2
	doomed := f.snapshot(t, rep, bigDir, tree)
	doomedPacks := slices.DeleteFunc(blobIDs(t, rep, "p"), func(id string) bool { return slices.Contains(beforeDoomed, id) })

	if len(doomedPacks) < 3 {
		t.Fatalf("the doomed snapshot wrote %d packs; a kill between two deletes needs more", len(doomedPacks))
	}

	clock.Advance(time.Minute)

	tree.Generation = 3
	f.snapshot(t, rep, bigDir, tree)

	clock.Advance(time.Minute)

	if err := rep.DeleteSnapshot(ctx, doomed); err != nil {
		t.Fatalf("DeleteSnapshot: %v", err)
	}

	delete(f.points, doomed)

	if err := rep.Close(ctx); err != nil {
		t.Fatalf("closing the repository: %v", err)
	}

	f.window.Points = []maintenanceKillPoint{
		{"marking", "put", "^xn", maintenance.TaskSnapshotGarbageCollection},
		{"rewriting", "put", "^[pq]", maintenance.TaskRewriteContentsFull},
		{"dropping", "put", "^xw", maintenance.TaskDropDeletedContentsFull},
		{"deleting packs", "delete", "^(" + strings.Join(doomedPacks, "|") + ")$", maintenance.TaskDeleteOrphanedBlobsFull},
		{"compacting indexes", "put", "^xs", maintenance.TaskEpochCompactSingle},
		{"deleting indexes", "last delete", "^xn", maintenance.TaskEpochDeleteSupersededIndexes},
	}

	const days = 40

	remaining := doomedPacks

	for day := 1; day <= days && len(f.window.Points)+len(remaining) > 0; day++ {
		clock.Advance(25 * time.Hour)
		f.window.Now = clock.Now()

		rep := f.window.open(t)
		f.snapshot(t, rep, dailyDir, killtree.Tree{Files: 8, FileBytes: 1 << 10, Generation: day})
		indexesBefore := blobIDs(t, rep, "xn")

		if err := rep.Close(ctx); err != nil {
			t.Fatalf("closing the repository: %v", err)
		}

		line := f.runChild(t)

		rep = f.window.open(t)
		packs := blobIDs(t, rep, "p")
		left := slices.DeleteFunc(slices.Clone(doomedPacks), func(id string) bool { return !slices.Contains(packs, id) })

		t.Logf("day %d: %d of %d doomed packs left, killed at %q", day, len(left), len(doomedPacks), line)

		if line != "" {
			i := slices.IndexFunc(f.window.Points, func(p maintenanceKillPoint) bool { return strings.HasPrefix(line, p.Name+": ") })
			point := f.window.Points[i]
			f.window.Points = slices.Delete(f.window.Points, i, i+1)

			schedule, err := maintenance.GetSchedule(ctx, rep.direct)
			if err != nil {
				t.Fatalf("reading the maintenance schedule: %v", err)
			}

			startedNow := func(r maintenance.RunInfo) bool { return r.Start.Equal(f.window.Now) }

			if slices.ContainsFunc(schedule.Runs[point.Unfinished], startedNow) {
				t.Errorf("%s: the repository says %s finished, so the kill landed after it", point.Name, point.Unfinished)
			}

			if point.Name != "marking" && !slices.ContainsFunc(schedule.Runs[maintenance.TaskSnapshotGarbageCollection], startedNow) {
				t.Errorf("%s: the garbage collection before it never finished in this window", point.Name)
			}

			if point.Name == "deleting packs" && (len(left) != len(remaining)-1 || len(left) == 0) {
				t.Errorf("the kill left %d doomed packs of %d; it has to land after the first delete and before the last", len(left), len(remaining))
			}

			if point.Name == "deleting indexes" {
				epoch := indexEpoch(line[strings.LastIndex(line, " ")+1:])
				before := slices.DeleteFunc(indexesBefore, func(id string) bool { return !strings.HasPrefix(id, epoch) })
				after := blobIDs(t, rep, epoch)

				t.Logf("%d of %d old indexes of %s left", len(after), len(before), epoch)

				if len(after) != 1 || len(before) < 3 {
					t.Errorf("the kill left %d old indexes of %d; it has to land just before the last delete", len(after), len(before))
				}
			}

			if _, err := os.Stat(f.window.Config + ".mlock"); err != nil {
				t.Errorf("%s: the killed process never took the maintenance lock: %v", point.Name, err)
			}

			f.requireEveryRestorePoint(t, rep, "after the kill while "+point.Name)

			if err := rep.Close(ctx); err != nil {
				t.Fatalf("closing the repository: %v", err)
			}

			clock.Advance(time.Minute)
			f.window.Now = clock.Now()

			rep = f.window.open(t)
			f.window.runDue(t, rep)
			f.requireEveryRestorePoint(t, rep, "after the window that followed the kill while "+point.Name)
		}

		remaining = left

		if err := rep.Close(ctx); err != nil {
			t.Fatalf("closing the repository: %v", err)
		}
	}

	for _, p := range f.window.Points {
		t.Errorf("no window in %d days reached the kill point %q", days, p.Name)
	}

	if len(remaining) > 0 {
		t.Errorf("%d packs of the deleted snapshot are still there after %d days", len(remaining), days)
	}

	rep = f.window.open(t)
	f.requireEveryRestorePoint(t, rep, "at the end")

	if err := rep.Close(ctx); err != nil {
		t.Fatalf("closing the repository: %v", err)
	}
}
