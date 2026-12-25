package localread

import (
	"context"
	"testing"

	"golang.org/x/sys/unix"
)

type classFS struct {
	memFS
	classes *[]int
}

func (c *classFS) Open(path string) (File, error) {
	got, _, errno := unix.Syscall(unix.SYS_IOPRIO_GET, ioprioWhoProcess, 0, 0)
	if errno == 0 {
		*c.classes = append(*c.classes, int(got)>>ioprioClassShift)
	}
	return c.memFS.Open(path)
}

func TestIdleIOClassIsSetOnReconcileAndScrubReadsOnly(t *testing.T) {
	var classes []int
	fsys := &classFS{memFS: memFS{files: map[string][]byte{"/a": payload(1 << 20)}}, classes: &classes}
	r := New(Options{FS: fsys})

	for _, op := range []Op{OpReconcile, OpScrub, OpValidator, OpTransfer} {
		if _, _, err := r.SHA256(context.Background(), op, "/a"); err != nil {
			t.Fatal(err)
		}
	}

	if len(classes) != 4 {
		t.Skip("the kernel or the container does not answer ioprio_get")
	}
	if classes[0] != ioprioClassIdle {
		t.Skip("the kernel or the container refused the idle class")
	}
	if classes[1] != ioprioClassIdle {
		t.Fatalf("scrub read ran in class %d, want idle", classes[1])
	}
	if classes[2] == ioprioClassIdle || classes[3] == ioprioClassIdle {
		t.Fatalf("validator and transfer reads ran in class %d and %d, want not idle", classes[2], classes[3])
	}
}

func TestARefusedIdleClassIsNotAnError(t *testing.T) {
	r := New(Options{FS: &memFS{files: map[string][]byte{"/a": payload(1 << 10)}}})
	if _, n, err := r.SHA256(context.Background(), OpScrub, "/a"); err != nil || n != 1<<10 {
		t.Fatalf("n=%d err=%v", n, err)
	}
}
