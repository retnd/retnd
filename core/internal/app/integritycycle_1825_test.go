package app

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/localread"
)

type pathCountingFS struct {
	mu    sync.Mutex
	bytes map[string]int64
}

type pathCountingFile struct {
	*os.File
	fs   *pathCountingFS
	path string
}

func (f *pathCountingFile) Read(p []byte) (int, error) {
	n, err := f.File.Read(p)
	f.fs.mu.Lock()
	f.fs.bytes[f.path] += int64(n)
	f.fs.mu.Unlock()
	return n, err
}

func (c *pathCountingFS) Open(path string) (localread.File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	return &pathCountingFile{File: f, fs: c, path: path}, nil
}

func (c *pathCountingFS) Stat(path string) (fs.FileInfo, error) { return os.Stat(path) }

func (c *pathCountingFS) read(path string) int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.bytes[path]
}

func (c *pathCountingFS) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.bytes = map[string]int64{}
}

func cycledService(t *testing.T, names []string, sets ...config.BackupSet) (*Service, *pathCountingFS) {
	t.Helper()
	journal := openJournal(t)
	for _, bs := range sets {
		tr := newFakeTransport()
		for _, name := range names {
			tr.put(name, "the bytes of "+name+" kept long enough to be worth a read", epoch.Unix())
		}
		own := testConfig(t, testSource("production", bs))
		if err := own.ResolveAssurance(); err != nil {
			t.Fatalf("ResolveAssurance: %v", err)
		}
		first := New(own, journal, tr, nil)
		first.Now = fixedNow(epoch)
		first.RunCycle(context.Background())
	}
	cfg := testConfig(t, testSource("production", sets...))
	if err := cfg.ResolveAssurance(); err != nil {
		t.Fatalf("ResolveAssurance: %v", err)
	}
	svc := New(cfg, journal, newFakeTransport(), nil)
	svc.Now = fixedNow(epoch)
	counting := &pathCountingFS{bytes: map[string]int64{}}
	svc.Reads = localread.New(localread.Options{FS: counting})
	svc.ReconcileAll(context.Background())
	return svc, counting
}

func TestIssue1825_IntegrityReadsEveryByteOfEveryEnabledCopyExactlyOncePerCycle(t *testing.T) {
	integrity := testBackupSet(t, t.TempDir())
	integrity.Name, integrity.ID = "integrity-set", mustSetID(t, "production", "integrity-set")
	integrity.AssuranceConfig = &config.AssuranceOverride{Priority: config.PriorityIntegrity}
	driveLife := testBackupSet(t, t.TempDir())
	driveLife.Name, driveLife.ID = "drive-life-set", mustSetID(t, "production", "drive-life-set")
	names := []string{"a.dump", "b.dump", "c.dump"}
	svc, counting := cycledService(t, names, integrity, driveLife)

	for _, name := range names {
		info, err := os.Stat(filepath.Join(driveLife.LocalPath, name))
		if err != nil || info.Size() == 0 {
			t.Fatalf("the drive_life set has no local copy of %s to leave alone: %v", name, err)
		}
	}

	for cycle := 1; cycle <= 2; cycle++ {
		counting.reset()
		svc.ReconcileAll(context.Background())
		for _, name := range names {
			path := filepath.Join(integrity.LocalPath, name)
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := counting.read(path); got != info.Size() {
				t.Errorf("cycle %d: integrity read %d bytes of %s, want its %d once", cycle, got, name, info.Size())
			}
			if got := counting.read(filepath.Join(driveLife.LocalPath, name)); got != 0 {
				t.Errorf("cycle %d: drive_life read %d bytes of %s on a cycle with no change", cycle, got, name)
			}
		}
	}
}

func TestIssue1825_APriorityChangedBetweenCyclesCountsFromTheNextOne(t *testing.T) {
	bs := testBackupSet(t, t.TempDir())
	svc, counting := cycledService(t, []string{"a.dump"}, bs)
	path := filepath.Join(bs.LocalPath, "a.dump")

	svc.ReconcileAll(context.Background())
	counting.reset()
	svc.ReconcileAll(context.Background())
	if got := counting.read(path); got != 0 {
		t.Fatalf("drive_life re-read %d bytes of an unchanged copy", got)
	}

	svc.Config.AssuranceBlock = &config.AssuranceBlock{Priority: config.PriorityIntegrity}
	if err := svc.Config.ResolveAssurance(); err != nil {
		t.Fatal(err)
	}
	counting.reset()
	svc.ReconcileAll(context.Background())
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := counting.read(path); got != info.Size() {
		t.Fatalf("after the change the cycle read %d bytes, want %d", got, info.Size())
	}
}

type bucketCounter struct {
	mu    sync.Mutex
	bytes int64
}

func (b *bucketCounter) Wait(_ context.Context, _ localread.Op, n int) error {
	b.mu.Lock()
	b.bytes += int64(n)
	b.mu.Unlock()
	return nil
}

func (b *bucketCounter) taken() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.bytes
}

func TestIssue1825_AnIntegritySetReadsUnpacedBesideADriveLifeSetThatKeepsTheBucket(t *testing.T) {
	integrity := testBackupSet(t, t.TempDir())
	integrity.Name, integrity.ID = "integrity-set", mustSetID(t, "production", "integrity-set")
	integrity.AssuranceConfig = &config.AssuranceOverride{Priority: config.PriorityIntegrity}
	driveLife := testBackupSet(t, t.TempDir())
	driveLife.Name, driveLife.ID = "drive-life-set", mustSetID(t, "production", "drive-life-set")
	svc, _ := cycledService(t, []string{"a.dump"}, integrity, driveLife)
	for _, bs := range []config.BackupSet{integrity, driveLife} {
		if err := os.WriteFile(filepath.Join(bs.LocalPath, "paced.bin"), make([]byte, 4096), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	bucket := &bucketCounter{}
	svc.Reads = localread.New(localread.Options{Limiter: bucket})
	ctx := context.Background()

	for _, set := range []struct {
		bs        config.BackupSet
		paced     bool
		wantTaken bool
	}{{integrity, false, false}, {driveLife, true, true}} {
		before := bucket.taken()
		reads := svc.readsForPriority(svc.setOnIntegrity(set.bs.ID))
		if _, _, err := reads.SHA256(ctx, localread.OpReconcile, filepath.Join(set.bs.LocalPath, "paced.bin")); err != nil {
			t.Fatal(err)
		}
		if got := bucket.taken() > before; got != set.wantTaken {
			t.Errorf("%s: a read went through the bucket = %v, want %v", set.bs.Name, got, set.wantTaken)
		}
	}
	if svc.Reads.Totals()[localread.OpReconcile] == 0 {
		t.Error("the unpaced read was not counted in the shared totals")
	}

	rate := int64(1 << 20)
	svc.Config.AssuranceBlock = &config.AssuranceBlock{Scrub: config.AssuranceScrub{MaxReadRate: &rate}}
	if err := svc.Config.ResolveAssurance(); err != nil {
		t.Fatal(err)
	}
	before := bucket.taken()
	if _, _, err := svc.readsForPriority(svc.setOnIntegrity(integrity.ID)).SHA256(ctx, localread.OpReconcile, filepath.Join(integrity.LocalPath, "paced.bin")); err != nil {
		t.Fatal(err)
	}
	if bucket.taken() == before {
		t.Error("a rate the operator wrote must hold for the integrity set too")
	}
}
