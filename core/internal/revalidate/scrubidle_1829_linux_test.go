package revalidate

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/retnd/retnd/core/internal/localread"
)

const (
	ioprioWhoProcess = 1
	ioprioClassIdle  = 3
	ioprioClassShift = 13
)

type ioClassFS struct {
	mu      sync.Mutex
	classes []int
}

type ioClassFile struct {
	*os.File
	fs *ioClassFS
}

func (f *ioClassFile) Read(p []byte) (int, error) {
	if got, _, errno := unix.Syscall(unix.SYS_IOPRIO_GET, ioprioWhoProcess, 0, 0); errno == 0 {
		f.fs.mu.Lock()
		f.fs.classes = append(f.fs.classes, int(got)>>ioprioClassShift)
		f.fs.mu.Unlock()
	}
	return f.File.Read(p)
}

func (c *ioClassFS) Open(p string) (localread.File, error) {
	x, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	return &ioClassFile{File: x, fs: c}, nil
}

func (c *ioClassFS) Stat(p string) (os.FileInfo, error) { return os.Stat(p) }

func TestScrub_TheReadInsideAScrubRunsInTheIdleIOClass_1829(t *testing.T) {
	ctx := context.Background()
	j := openJournal(t)
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	a, path, _ := commitSized(t, j, "a.dump", 1, mib, now.Add(-90*24*time.Hour))
	fsys := &ioClassFS{}
	reads := localread.New(localread.Options{FS: fsys})
	if _, _, err := reads.SHA256(ctx, localread.OpReconcile, path); err != nil {
		t.Fatal(err)
	}
	if len(fsys.classes) == 0 || fsys.classes[0] != ioprioClassIdle {
		t.Skip("the kernel or the container does not give this process the idle class")
	}
	fsys.classes = nil
	deps := budgetDeps(j, now, nil)
	deps.Reads = reads
	if _, err := Run(ctx, deps, a.Set, scrubCfg); err != nil {
		t.Fatal(err)
	}
	if len(fsys.classes) == 0 {
		t.Fatal("the scrub read nothing")
	}
	for _, class := range fsys.classes {
		if class != ioprioClassIdle {
			t.Fatalf("a scrub read ran in I/O class %d, want idle (%d); classes seen: %v", class, ioprioClassIdle, fsys.classes)
		}
	}
}
