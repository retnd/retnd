package state

import (
	"context"
	"testing"
	"time"
)

func TestSnapshotReadSummaryOrdersByTheJournalAndNotByTheClock_1844(t *testing.T) {
	j := openJournalOnly1844(t)
	ctx := context.Background()
	runID := snapshotReadRun1844(t, j, "order")
	at := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	record := func(outcome SnapshotReadOutcome, when time.Time) {
		t.Helper()
		if err := j.RecordSnapshotRead(ctx, SnapshotRead{RunID: runID, Outcome: outcome, Level: "content_full", StartedAt: when.Add(-time.Minute), FinishedAt: when}); err != nil {
			t.Fatalf("RecordSnapshotRead: %v", err)
		}
	}
	record(SnapshotReadGood, at)
	record(SnapshotReadBad, at.Add(-48*time.Hour))

	got, err := j.SnapshotReadSummary(ctx, runID)
	if err != nil {
		t.Fatalf("SnapshotReadSummary: %v", err)
	}

	if got.LastGoodID == 0 || got.LastBadID <= got.LastGoodID {
		t.Errorf("summary good id %d, bad id %d, want the bad record written second to carry the larger id", got.LastGoodID, got.LastBadID)
	}
	if got.LastID != got.LastBadID {
		t.Errorf("last id %d, want the newest row for the run (%d)", got.LastID, got.LastBadID)
	}
}
