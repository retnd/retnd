package kopia_test

import (
	"context"
	"fmt"
	"strconv"
	"testing"

	"github.com/retnd/retnd/core/internal/backupengine"
)

func storedSourceComplete(t *testing.T, rep backupengine.TreeRepository, runID string) (string, bool) {
	t.Helper()

	lister, ok := rep.(repositoryListing)
	if !ok {
		t.Fatalf("%T cannot list what the repository holds", rep)
	}

	listed, err := lister.ListRepositorySnapshots(context.Background(), map[string]string{backupengine.TagKeyRun: runID})
	if err != nil {
		t.Fatalf("ListRepositorySnapshots: %v", err)
	}

	if len(listed) != 1 {
		t.Fatalf("the repository holds %d manifests for run %s, want the one SnapshotTree saved", len(listed), runID)
	}

	value, ok := listed[0].Tags[backupengine.TagKeySourceComplete]

	return value, ok
}

func TestTheManifestSaysWhetherItsSourcePassCoveredTheSource_1707(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	rep := newTreeRepository(t)

	for i, complete := range []bool{true, false} {
		runID := fmt.Sprintf("run-1707-source-complete-%d", i)
		asked := 0

		_, err := rep.SnapshotTree(ctx, backupengine.TreeSnapshotRequest{
			Source: treeSource("/sets/docs"),
			RunID:  runID,
			Root: &memDir{entries: []backupengine.SourceEntry{
				fileEntry("notes.txt", newMemStream([]byte(fmt.Sprintf("pass %d\n", i)))),
			}},
			Tags: map[string]string{
				backupengine.TagKeyBackupSet: "nas/docs",
				backupengine.TagKeyDomain:    "production",
			},
			SourceComplete: func() bool {
				asked++

				return complete
			},
		})
		if err != nil {
			t.Fatalf("SnapshotTree with a pass that was complete=%v: %v", complete, err)
		}

		if asked != 1 {
			t.Errorf("the adapter asked for the pass's verdict %d times, want once, so the manifest and the catalog read one answer", asked)
		}

		got, ok := storedSourceComplete(t, rep, runID)
		if !ok || got != strconv.FormatBool(complete) {
			t.Errorf("a pass that was complete=%v saved a manifest with %s=%q (present %v), want %q",
				complete, backupengine.TagKeySourceComplete, got, ok, strconv.FormatBool(complete))
		}
	}
}

func TestACallerCannotClaimCompletenessThroughItsOwnTags_1707(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	rep := newTreeRepository(t)

	cases := []struct {
		name    string
		verdict func() bool
		want    string
		wantTag bool
	}{
		{name: "no verdict at all", verdict: nil, wantTag: false},
		{name: "a pass that missed part of the source", verdict: func() bool { return false }, want: "false", wantTag: true},
	}

	for i, tc := range cases {
		runID := fmt.Sprintf("run-1707-claimed-%d", i)

		_, err := rep.SnapshotTree(ctx, backupengine.TreeSnapshotRequest{
			Source: treeSource("/sets/docs"),
			RunID:  runID,
			Root: &memDir{entries: []backupengine.SourceEntry{
				fileEntry("notes.txt", newMemStream([]byte(tc.name))),
			}},
			Tags: map[string]string{
				backupengine.TagKeyBackupSet:      "nas/docs",
				backupengine.TagKeyDomain:         "production",
				backupengine.TagKeySourceComplete: "true",
			},
			SourceComplete: tc.verdict,
		})
		if err != nil {
			t.Fatalf("%s: SnapshotTree: %v", tc.name, err)
		}

		got, ok := storedSourceComplete(t, rep, runID)
		if ok != tc.wantTag || got != tc.want {
			t.Errorf("%s: the manifest carries %s=%q (present %v) after the caller put \"true\" in its own tags, want %q (present %v)",
				tc.name, backupengine.TagKeySourceComplete, got, ok, tc.want, tc.wantTag)
		}
	}
}
