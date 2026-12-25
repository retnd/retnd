package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/config"
)

func restorePointRetention() config.Retention {
	return config.Retention{Timezone: "UTC", WeekStartsOn: "monday", DailyDays: 1}
}

func TestIssue1831_PreviewRetentionSaysWhichRestorePointIsReadBeforeTheDelete(t *testing.T) {
	bs := retentionTestBackupSet(t, t.TempDir())
	journal := openTestJournal(t)
	ctx := context.Background()
	at := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	seedCompleteArtifact(t, ctx, journal, bs, "old.dump", at, "old payload")
	seedCompleteArtifact(t, ctx, journal, bs, "new.dump", at.Add(time.Hour), "new payload")
	svc := New(retentionTestConfig(bs, restorePointRetention()), journal, nil, nil)

	plan, err := svc.PreviewRetention(ctx, bs.ID.Source, bs.ID.Set)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan.RestorePointRead, "new.dump") {
		t.Errorf("the preview does not say new.dump is read first: %q", plan.RestorePointRead)
	}
	if len(plan.SetAside) != 0 {
		t.Errorf("a preview set %v aside", plan.SetAside)
	}
}

func TestIssue1831_ApplyAcceptsAPlanWhoseRestorePointWasSetAsideDuringTheApply(t *testing.T) {
	bs := retentionTestBackupSet(t, t.TempDir())
	journal := openTestJournal(t)
	ctx := context.Background()
	at := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	seedCompleteArtifact(t, ctx, journal, bs, "old.dump", at, "old payload")
	seedCompleteArtifact(t, ctx, journal, bs, "new.dump", at.Add(time.Hour), "new payload")
	svc := New(retentionTestConfig(bs, restorePointRetention()), journal, nil, nil)

	plan, err := svc.PreviewRetention(ctx, bs.ID.Source, bs.ID.Set)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bs.LocalPath, "new.dump"), []byte("short"), 0o644); err != nil {
		t.Fatal(err)
	}

	result, err := svc.ApplyRetentionPlan(ctx, ApplyRetentionRequest{PlanID: plan.PlanID, Source: bs.ID.Source, Set: bs.ID.Set, Actor: "alice"})
	if err != nil {
		t.Fatalf("an apply whose restore point was set aside during the apply was refused: %v", err)
	}
	if len(result.SetAside) != 1 || result.SetAside[0] != "new.dump" {
		t.Errorf("the result names %v as set aside, want [new.dump]", result.SetAside)
	}
	if _, err := os.Lstat(filepath.Join(bs.LocalPath, "old.dump")); err != nil {
		t.Errorf("old.dump, now the only good copy, was deleted: %v", err)
	}
}
