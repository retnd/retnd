package kopia

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
	"weak"

	"github.com/kopia/kopia/fs"
	"github.com/kopia/kopia/repo/object"
	"github.com/kopia/kopia/snapshot"
	"github.com/kopia/kopia/snapshot/snapshotfs"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/model"
)

type decodedEntries1860 struct {
	mu      sync.Mutex
	entries []weak.Pointer[snapshot.DirEntry]
}

func (d *decodedEntries1860) add(e *snapshot.DirEntry) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.entries = append(d.entries, weak.Make(e))
}

func (d *decodedEntries1860) count() (decoded, alive int) {
	d.mu.Lock()
	defer d.mu.Unlock()

	for _, e := range d.entries {
		if e.Value() != nil {
			alive++
		}
	}

	return len(d.entries), alive
}

type observedDir1860 struct {
	fs.Directory
	object.HasObjectID
	decoded *decodedEntries1860
}

func (d observedDir1860) Iterate(ctx context.Context) (fs.DirectoryIterator, error) {
	e, err := d.Child(ctx, "same.txt")
	if err != nil {
		return nil, err
	}

	d.decoded.add(e.(snapshot.HasDirEntry).DirEntry())

	return d.Directory.Iterate(ctx)
}

type observedRoot1860 struct {
	fs.Directory
	object.HasObjectID
	decoded *decodedEntries1860
	atEnd   func()
}

func (d observedRoot1860) Iterate(ctx context.Context) (fs.DirectoryIterator, error) {
	iter, err := d.Directory.Iterate(ctx)
	if err != nil {
		return nil, err
	}

	return observedRootIterator1860{DirectoryIterator: iter, root: d}, nil
}

type observedRootIterator1860 struct {
	fs.DirectoryIterator
	root observedRoot1860
}

func (i observedRootIterator1860) Next(ctx context.Context) (fs.Entry, error) {
	e, err := i.DirectoryIterator.Next(ctx)
	if err != nil {
		return nil, err
	}

	if e == nil {
		i.root.atEnd()

		return nil, nil
	}

	return observedDir1860{Directory: e.(fs.Directory), HasObjectID: e.(object.HasObjectID), decoded: i.root.decoded}, nil
}

func TestAWalkedDirectoryIsLetGoBeforeItsParentIsFinished_1860(t *testing.T) {
	const directories = 64

	ctx := context.Background()
	rep := treeInternalRepository(t)

	source := &staticSourceDir{}
	for i := range directories {
		source.entries = append(source.entries, backupengine.SourceEntry{
			Name: fmt.Sprintf("dir-%03d", i),
			Dir: &staticSourceDir{entries: []backupengine.SourceEntry{
				{Name: "same.txt", Stream: staticSourceFile{body: "same\n"}, Size: 5},
				{Name: "unique.txt", Stream: staticSourceFile{body: fmt.Sprintf("%03d\n", i)}, Size: 4},
			}},
		})
	}

	info, err := rep.SnapshotTree(ctx, backupengine.TreeSnapshotRequest{
		Source: backupengine.Source{Host: "tree-host", User: "tree-user", Path: "/sets/1860"},
		RunID:  "run-1860",
		Root:   source,
	})
	if err != nil {
		t.Fatalf("SnapshotTree: %v", err)
	}

	man, err := rep.load(ctx, info.ID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	for name, pass := range map[string]func(root fs.Entry) error{
		"verification walk": func(root fs.Entry) error {
			return rep.walkForVerification(ctx, root, verifyPlan{level: model.LevelStructural}, nil, &verifyTally{})
		},
		"restore drill": func(root fs.Entry) error {
			return rep.restoreDrill(ctx, info.ID, root, filepath.Join(t.TempDir(), "drill"), &verifyTally{})
		},
	} {
		t.Run(name, func(t *testing.T) {
			root, err := snapshotfs.SnapshotRoot(rep.rep, man)
			if err != nil {
				t.Fatalf("SnapshotRoot: %v", err)
			}

			decoded := &decodedEntries1860{}
			seen, alive := 0, 0

			err = pass(observedRoot1860{
				Directory:   root.(fs.Directory),
				HasObjectID: root.(object.HasObjectID),
				decoded:     decoded,
				atEnd: func() {
					for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
						runtime.GC()

						if seen, alive = decoded.count(); seen == directories && alive <= 1 {
							return
						}
					}
				},
			})
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}

			if seen != directories {
				t.Fatalf("the pass read %d directories, the tree holds %d", seen, directories)
			}

			if alive > 1 {
				t.Errorf("the decoded entries of %d of %d finished directories are still in memory while the root is open, want at most 1", alive, directories)
			}
		})
	}
}
