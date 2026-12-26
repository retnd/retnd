package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/health"
	"github.com/retnd/retnd/core/internal/lifecycle"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

func deleteByRetention1707(t *testing.T, j *state.Journal, artifact model.ArtifactID) {
	t.Helper()
	ctx := context.Background()
	id, err := j.RecordRetentionIntent(ctx, artifact, state.MediumLocal, epoch)
	if err != nil {
		t.Fatal(err)
	}
	if err := j.ConfirmRetentionDeletion(ctx, id, epoch); err != nil {
		t.Fatal(err)
	}
}

func TestHealthDoesNotCountABackupRetentionDeletedAsOneThatExists_1707(t *testing.T) {
	localDir := t.TempDir()
	bs := testBackupSet(t, localDir)
	bs.StaleAfter = mustParseDuration(t, "24h")
	tr := newFakeTransport()
	tr.put("backup.dump", "health payload", epoch.Unix())
	journal := openJournal(t)
	svc := New(testConfig(t, testSource("production", bs)), journal, tr, nil)
	svc.Now = fixedNow(epoch)
	svc.RunCycle(context.Background())

	artifact, err := model.NewArtifactID(bs.ID, "backup.dump")
	if err != nil {
		t.Fatal(err)
	}
	deleteByRetention1707(t, journal, artifact)

	report, err := svc.BuildHealthReport(context.Background(), VersionInfo{})
	if err != nil {
		t.Fatal(err)
	}
	if got := report.BackupSets[0].State; got == health.Healthy {
		t.Fatalf("a set whose only backup retention deleted reads %s (%s), want it not to count that backup as one that exists", got, report.BackupSets[0].Reason)
	}
	kept, err := svc.existingBackups(context.Background(), bs.ID)
	if err != nil || len(kept) != 0 {
		t.Fatalf("existingBackups = %d, %v, want none", len(kept), err)
	}
}

func TestANewFileUnderANameRetentionDeletedIsLoudNotHealthy_1707(t *testing.T) {
	localDir := t.TempDir()
	bs := testBackupSet(t, localDir)
	bs.StaleAfter = mustParseDuration(t, "24h")
	tr := newFakeTransport()
	tr.put("backup.dump", "the first content", epoch.Unix())
	journal := openJournal(t)
	svc := New(testConfig(t, testSource("production", bs)), journal, tr, nil)
	svc.Now = fixedNow(epoch)
	svc.RunCycle(context.Background())

	artifact, err := model.NewArtifactID(bs.ID, "backup.dump")
	if err != nil {
		t.Fatal(err)
	}
	deleteByRetention1707(t, journal, artifact)

	tr.put("backup.dump", "completely different, newer content", epoch.Add(time.Hour).Unix())
	svc.Now = fixedNow(epoch.Add(2 * time.Hour))
	svc.RunCycle(context.Background())

	rec, err := journal.Get(context.Background(), artifact)
	if err != nil {
		t.Fatal(err)
	}
	if lifecycle.State(rec.State) != lifecycle.QuarantinedLost {
		t.Fatalf("state = %s, want QUARANTINED_LOST: new content under a deleted name is not backed up and must not read as healthy", rec.State)
	}
	detail, _, found, err := journal.LastEnteredDetail(context.Background(), artifact, string(lifecycle.QuarantinedLost))
	if err != nil || !found || !strings.Contains(detail, "backup.dump") || !strings.Contains(detail, "not backed up") {
		t.Fatalf("detail = %q, %v, want a sentence naming the file and saying it is not backed up", detail, err)
	}
}
