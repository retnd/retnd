package source_test

import (
	"context"
	"testing"

	"github.com/retnd/retnd/core/internal/backupengine/source"
	"github.com/retnd/retnd/core/internal/transport"
)

func TestCountEntriesCountsWhatASnapshotWouldHold_1871(t *testing.T) {
	t.Parallel()

	f := newFakeSource()
	f.put("a/b/one", []byte("1"), 1)
	f.put("a/b/two", []byte("2"), 1)
	f.put("a/three", []byte("3"), 1)
	f.put("four", []byte("4"), 1)
	f.put("cache/deep/five", []byte("5"), 1)
	f.putKind("pipe", transport.EntryKindOther, "")
	f.putKind("link", transport.EntryKindSymlink, "four")

	src := fakeTransportSource()
	src.ExcludePaths = []string{"cache"}

	for _, tc := range []struct {
		name string
		opts source.Options
		stop int64
		want int64
	}{
		{"every file and the directories above it", liveOpts(), 100, 6},
		{"stops at the first entry past the bound", liveOpts(), 3, 4},
		{"a tree exactly at the bound is counted to its end", liveOpts(), 6, 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newAdapter(t, depsFor(f), tc.opts)
			got, err := a.CountEntries(context.Background(), src, tc.stop)
			if err != nil {
				t.Fatalf("CountEntries: %v", err)
			}
			if got != tc.want {
				t.Errorf("CountEntries = %d, want %d", got, tc.want)
			}
		})
	}

	preserving := liveOpts()
	preserving.Symlinks = source.SymlinkPreserve
	got, err := newAdapter(t, depsFor(f), preserving).CountEntries(context.Background(), src, 100)
	if err != nil || got != 7 {
		t.Errorf("with links preserved CountEntries = %d, %v; want 7", got, err)
	}

	if f.opens.Load() != 0 || f.stats.Load() != 0 {
		t.Errorf("counting opened %d objects and asked about %d, want none", f.opens.Load(), f.stats.Load())
	}
}
