package state

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/model"
)

func openJournalOnly1844(t *testing.T) *Journal {
	t.Helper()
	j, _ := openJournal(t)
	return j
}

func snapshotReadRun1844(t *testing.T, j *Journal, label string) string {
	t.Helper()
	ctx := context.Background()
	runID := "run-" + label
	set, err := model.NewBackupSetID("production", "postgres")
	if err != nil {
		t.Fatalf("NewBackupSetID: %v", err)
	}
	if _, err := j.BeginSnapshotRun(ctx, SnapshotRunRequest{
		RunID: runID, IdempotencyKey: "key-" + label, Set: set, SetUUID: "uuid-" + label, Engine: "kopia",
		Domain: "nas", SourceIdentity: "sha256:" + label, VerificationLevel: "structural",
		StartedAt: time.Date(2026, 9, 12, 8, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("BeginSnapshotRun: %v", err)
	}
	return runID
}

func read1844(runID string, outcome SnapshotReadOutcome, at time.Time, why string) SnapshotRead {
	return SnapshotRead{RunID: runID, Outcome: outcome, Level: "content_full", StartedAt: at.Add(-time.Minute), FinishedAt: at, BytesRead: 4096, FilesRead: 2, Reason: why}
}

func TestASnapshotWithNoReadsHasAnEmptySummary_1844(t *testing.T) {
	j := openJournalOnly1844(t)
	runID := snapshotReadRun1844(t, j, "none")

	got, err := j.SnapshotReadSummary(context.Background(), runID)
	if err != nil {
		t.Fatalf("SnapshotReadSummary: %v", err)
	}
	if got.LastGoodAt != nil || got.LastBadAt != nil || got.LastIncompleteAt != nil || got.IncompleteSinceGood != 0 {
		t.Errorf("summary %+v, want it empty", got)
	}
}

func TestTheSummaryKeepsTheNewestOfEachOutcome_1844(t *testing.T) {
	ctx := context.Background()
	j := openJournalOnly1844(t)
	runID := snapshotReadRun1844(t, j, "outcomes")
	base := time.Date(2026, 9, 12, 12, 0, 0, 0, time.UTC)

	for _, r := range []SnapshotRead{
		read1844(runID, SnapshotReadGood, base, ""),
		read1844(runID, SnapshotReadBad, base.Add(time.Hour), "first damage"),
		read1844(runID, SnapshotReadBad, base.Add(2*time.Hour), "second damage"),
		read1844(runID, SnapshotReadGood, base.Add(3*time.Hour), ""),
		read1844(runID, SnapshotReadIncomplete, base.Add(4*time.Hour), "cancelled"),
		read1844(runID, SnapshotReadIncomplete, base.Add(5*time.Hour), "deadline"),
	} {
		if err := j.RecordSnapshotRead(ctx, r); err != nil {
			t.Fatalf("RecordSnapshotRead(%s): %v", r.Outcome, err)
		}
	}

	got, err := j.SnapshotReadSummary(ctx, runID)
	if err != nil {
		t.Fatalf("SnapshotReadSummary: %v", err)
	}
	if got.LastGoodAt == nil || !got.LastGoodAt.Equal(base.Add(3*time.Hour)) || got.LastGoodStartedAt == nil || !got.LastGoodStartedAt.Equal(base.Add(3*time.Hour-time.Minute)) {
		t.Errorf("last good %v started %v, want %v started a minute earlier", got.LastGoodAt, got.LastGoodStartedAt, base.Add(3*time.Hour))
	}
	if got.LastBadAt == nil || !got.LastBadAt.Equal(base.Add(2*time.Hour)) || got.LastBadReason != "second damage" {
		t.Errorf("last bad %v %q, want the second damage at +2h", got.LastBadAt, got.LastBadReason)
	}
	if got.LastIncompleteAt == nil || !got.LastIncompleteAt.Equal(base.Add(5*time.Hour)) || got.LastIncompleteWhy != "deadline" {
		t.Errorf("last incomplete %v %q, want the deadline at +5h", got.LastIncompleteAt, got.LastIncompleteWhy)
	}
	if got.IncompleteSinceGood != 2 {
		t.Errorf("incomplete since the last good read: %d, want 2", got.IncompleteSinceGood)
	}
}

func TestAGoodReadResetsTheCountOfUnfinishedAttempts_1844(t *testing.T) {
	ctx := context.Background()
	j := openJournalOnly1844(t)
	runID := snapshotReadRun1844(t, j, "reset")
	base := time.Date(2026, 9, 12, 12, 0, 0, 0, time.UTC)
	for _, r := range []SnapshotRead{
		read1844(runID, SnapshotReadIncomplete, base, "cancelled"),
		read1844(runID, SnapshotReadIncomplete, base.Add(time.Hour), "cancelled"),
		read1844(runID, SnapshotReadGood, base.Add(2*time.Hour), ""),
	} {
		if err := j.RecordSnapshotRead(ctx, r); err != nil {
			t.Fatalf("RecordSnapshotRead: %v", err)
		}
	}
	got, err := j.SnapshotReadSummary(ctx, runID)
	if err != nil {
		t.Fatalf("SnapshotReadSummary: %v", err)
	}
	if got.IncompleteSinceGood != 0 {
		t.Errorf("incomplete since good = %d, want 0 after a good read", got.IncompleteSinceGood)
	}
}

func TestAReadOfARunTheJournalDoesNotHaveIsRefused_1844(t *testing.T) {
	j := openJournalOnly1844(t)
	err := j.RecordSnapshotRead(context.Background(), read1844("run-ghost", SnapshotReadGood, time.Now(), ""))
	if !errors.Is(err, ErrSnapshotRunNotFound) {
		t.Errorf("RecordSnapshotRead for an unknown run: %v, want ErrSnapshotRunNotFound", err)
	}
}

func TestAReadWithAnOutcomeNobodyNamedIsRefused_1844(t *testing.T) {
	j := openJournalOnly1844(t)
	runID := snapshotReadRun1844(t, j, "outcome")
	if err := j.RecordSnapshotRead(context.Background(), read1844(runID, SnapshotReadOutcome("fine"), time.Now(), "")); err == nil {
		t.Error("RecordSnapshotRead accepted an outcome that is not good, bad or incomplete")
	}
}
