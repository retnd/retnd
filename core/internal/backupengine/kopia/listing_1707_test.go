package kopia_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/retnd/retnd/core/internal/backupengine"
)

type repositoryListing interface {
	ListRepositorySnapshots(ctx context.Context, tags map[string]string) ([]backupengine.SnapshotInfo, error)
}

func TestTheRepositoryListsEverySnapshotItHoldsWhateverItsSource_1707(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	rep := newTreeRepository(t)

	sources := []backupengine.Source{
		treeSource("/sets/the-machine-that-died"),
		treeSource("/sets/the-machine-that-replaced-it"),
		treeSource("/sets/the-machine-that-died"),
	}

	var written []backupengine.SnapshotInfo

	for i, src := range sources {
		info, err := rep.SnapshotTree(ctx, backupengine.TreeSnapshotRequest{
			Source: src,
			RunID:  fmt.Sprintf("run-1707-%d", i),
			Root: &memDir{entries: []backupengine.SourceEntry{
				fileEntry("notes.txt", newMemStream([]byte(fmt.Sprintf("point %d\n", i)))),
			}},
			Tags: map[string]string{
				backupengine.TagKeyBackupSet: "nas/docs",
				backupengine.TagKeyDomain:    "production",
			},
		})
		if err != nil {
			t.Fatalf("SnapshotTree %d: %v", i, err)
		}

		written = append(written, info.SnapshotInfo)
	}

	lister, ok := rep.(repositoryListing)
	if !ok {
		t.Fatalf("%T cannot list what the repository holds across its sources, so a machine whose source path changed finds none of its own snapshots", rep)
	}

	all, err := lister.ListRepositorySnapshots(ctx, nil)
	if err != nil {
		t.Fatalf("ListRepositorySnapshots: %v", err)
	}

	if len(all) != len(written) {
		t.Fatalf("the repository lists %d snapshots, want the %d it holds under two sources", len(all), len(written))
	}

	for i, info := range all {
		if info.ID != written[i].ID {
			t.Errorf("snapshot %d is %s, want %s: the listing is oldest first", i, info.ID, written[i].ID)
		}

		if info.Source != sources[i] {
			t.Errorf("snapshot %s reports source %+v, want %+v", info.ID, info.Source, sources[i])
		}

		assertTags(t, "ListRepositorySnapshots", info.Tags, map[string]string{
			backupengine.TagKeyRun:       fmt.Sprintf("run-1707-%d", i),
			backupengine.TagKeyBackupSet: "nas/docs",
			backupengine.TagKeyDomain:    "production",
		})
	}
}

func TestTheRepositoryListsOnlyTheSnapshotsTaggedWithOneSet_1707(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	rep := newTreeRepository(t)

	var docs []backupengine.SnapshotID

	for i, set := range []string{"nas/docs", "nas/photos", "nas/docs"} {
		info, err := rep.SnapshotTree(ctx, backupengine.TreeSnapshotRequest{
			Source: treeSource("/sets/" + set),
			RunID:  fmt.Sprintf("run-1707-filter-%d", i),
			Root: &memDir{entries: []backupengine.SourceEntry{
				fileEntry("notes.txt", newMemStream([]byte(fmt.Sprintf("point %d\n", i)))),
			}},
			Tags: map[string]string{
				backupengine.TagKeyBackupSet: set,
				backupengine.TagKeyDomain:    "production",
			},
		})
		if err != nil {
			t.Fatalf("SnapshotTree %d: %v", i, err)
		}

		if set == "nas/docs" {
			docs = append(docs, info.ID)
		}
	}

	lister, ok := rep.(repositoryListing)
	if !ok {
		t.Fatalf("%T cannot list the snapshots one set's tag names", rep)
	}

	got, err := lister.ListRepositorySnapshots(ctx, map[string]string{backupengine.TagKeyBackupSet: "nas/docs"})
	if err != nil {
		t.Fatalf("ListRepositorySnapshots: %v", err)
	}

	if len(got) != len(docs) {
		t.Fatalf("the listing for nas/docs holds %d snapshots, want its %d and none of nas/photos'", len(got), len(docs))
	}

	for i, info := range got {
		if info.ID != docs[i] {
			t.Errorf("snapshot %d is %s, want %s", i, info.ID, docs[i])
		}
	}
}
