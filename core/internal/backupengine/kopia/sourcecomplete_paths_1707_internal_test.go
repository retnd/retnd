package kopia

import (
	"context"
	"testing"

	"github.com/retnd/retnd/core/internal/backupengine"
)

func TestTheOtherWritePathsDropACallersSourceCompleteTag_1707(t *testing.T) {
	ctx := context.Background()
	rep := treeInternalRepository(t)

	claimed := map[string]string{
		backupengine.TagKeyBackupSet:      "nas/docs",
		backupengine.TagKeyDomain:         "production",
		backupengine.TagKeySourceComplete: "true",
	}

	if _, err := rep.Snapshot(ctx, backupengine.SnapshotRequest{
		Source: backupengine.Source{Host: "claim-host", User: "claim-user", Path: sourceTree(t)},
		Tags:   claimed,
	}); err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	if _, err := rep.SnapshotStream(ctx, backupengine.StreamSnapshotRequest{
		Source: backupengine.Source{Host: "claim-host", User: "claim-user", Path: "/objects/db.dump"},
		Stream: staticSourceFile{body: "dump\n"},
		Tags:   claimed,
	}); err != nil {
		t.Fatalf("SnapshotStream: %v", err)
	}

	listed, err := rep.ListRepositorySnapshots(ctx, map[string]string{backupengine.TagKeyBackupSet: "nas/docs"})
	if err != nil {
		t.Fatalf("ListRepositorySnapshots: %v", err)
	}

	if len(listed) != 2 {
		t.Fatalf("the two write paths saved %d manifests tagged for the set, want one each", len(listed))
	}

	for _, info := range listed {
		if got, ok := info.Tags[backupengine.TagKeySourceComplete]; ok {
			t.Errorf("manifest %s at %s carries %s=%q, which only the tree path's own verdict may write",
				info.ID, info.Source.Path, backupengine.TagKeySourceComplete, got)
		}

		if info.Tags[backupengine.TagKeyBackupSet] != "nas/docs" {
			t.Errorf("manifest %s lost the caller's other tags: %v", info.ID, info.Tags)
		}
	}

	if claimed[backupengine.TagKeySourceComplete] != "true" {
		t.Errorf("the caller's own tag map was edited: %v", claimed)
	}
}
