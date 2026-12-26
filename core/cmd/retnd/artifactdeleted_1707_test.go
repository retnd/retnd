package main

import (
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/app"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
	"github.com/retnd/retnd/core/service"
)

func artifactDetailOutput1707(t *testing.T, deleted bool) string {
	t.Helper()
	set, err := model.NewBackupSetID("production", "postgres-primary")
	if err != nil {
		t.Fatal(err)
	}
	id, err := model.NewArtifactID(set, "old.dump")
	if err != nil {
		t.Fatal(err)
	}
	rec := state.Record{Artifact: id, State: "COMPLETE", DeletedByRetention: deleted, DiscoveredAt: time.Now(), UpdatedAt: time.Now()}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stdout
	os.Stdout = w
	printArtifactDetail(app.ArtifactDetail{Record: rec})
	os.Stdout = orig
	_ = w.Close()
	out, _ := io.ReadAll(r)
	return string(out)
}

func TestArtifactsSaysDeletedByRetentionOnlyForABackupRetentionDeleted_1707(t *testing.T) {
	if out := artifactDetailOutput1707(t, true); !strings.Contains(out, "deleted_by_retention: true ("+service.DeletedByRetentionSentence+")") {
		t.Fatalf("artifacts output = %q, want the deleted_by_retention line with the shared sentence", out)
	}
	if out := artifactDetailOutput1707(t, false); strings.Contains(out, "deleted_by_retention") {
		t.Fatalf("a live backup printed a deleted_by_retention line: %q", out)
	}
}
