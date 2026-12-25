package localread

import (
	"context"
	"testing"
)

func TestAnIntegrityReadKeepsTheIdleClassAndIsStillCounted(t *testing.T) {
	var classes []int
	fsys := &classFS{memFS: memFS{files: map[string][]byte{"/a": payload(1 << 20)}}, classes: &classes}
	r := New(Options{FS: fsys, Limiter: &countingLimiter{}})
	r.Attribute(func(string) string { return "sda" })

	for _, op := range []Op{OpReconcile, OpScrub} {
		if _, _, err := r.WithoutLimit().SHA256(context.Background(), op, "/a"); err != nil {
			t.Fatal(err)
		}
	}

	if len(classes) != 2 || classes[0] != ioprioClassIdle {
		t.Skip("the kernel or the container does not give this process the idle class")
	}
	if classes[1] != ioprioClassIdle {
		t.Fatalf("the unlimited scrub read ran in class %d, want idle", classes[1])
	}
	if got := r.Attributed().Read["sda"]; got != 2<<20 {
		t.Errorf("sda reads = %d, want %d", got, 2<<20)
	}
	if got := r.Totals(); got[OpReconcile] != 1<<20 || got[OpScrub] != 1<<20 {
		t.Errorf("totals = %v, want 1 MiB for reconcile and for scrub", got)
	}
}
