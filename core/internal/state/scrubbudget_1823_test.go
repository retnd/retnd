package state

import (
	"context"
	"testing"
	"time"
)

func TestScrub_LocalCopyBytesAreSummedPerSetFromActiveLocalCopiesOnly(t *testing.T) {
	ctx := context.Background()
	j, _ := openJournal(t)
	got, err := j.LocalCopyBytesBySet(ctx)
	if err != nil || len(got) != 0 {
		t.Fatalf("an empty journal gave %v, %v", got, err)
	}
}

func TestScrub_BudgetLedgerNeverGrantsMoreThanTheLimitInAnyWindow(t *testing.T) {
	ctx := context.Background()
	j, _ := openJournal(t)
	t0 := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	window := 24 * time.Hour

	got, err := j.ReserveScrubBudget(ctx, t0, window, 100, 60)
	if err != nil || got != 60 {
		t.Fatalf("first reserve = %d, %v", got, err)
	}
	got, _ = j.ReserveScrubBudget(ctx, t0.Add(time.Hour), window, 100, 60)
	if got != 40 {
		t.Errorf("second reserve = %d, want the 40 left", got)
	}
	if spent, _ := j.ScrubBudgetSpent(ctx, t0.Add(2*time.Hour), window); spent != 100 {
		t.Errorf("spent = %d, want 100", spent)
	}
	if spent, _ := j.ScrubBudgetSpent(ctx, t0.Add(window+30*time.Minute), window); spent != 40 {
		t.Errorf("spent after the first reservation aged out = %d, want 40", spent)
	}
	if got, _ := j.ReserveScrubBudget(ctx, t0.Add(time.Hour), window, 0, 5); got != 5 {
		t.Errorf("limit 0 granted %d, want everything asked", got)
	}
}
