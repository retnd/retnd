package state

import (
	"context"
	"testing"
	"time"
)

func TestScrub_ChangedCopiesAreCountedOnTheirOwn_1833(t *testing.T) {
	ctx := context.Background()
	j, _ := openJournal(t)
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	window := 24 * time.Hour
	if got, err := j.ReserveScrubBudget(ctx, now, window, 100, 40); err != nil || got != 40 {
		t.Fatalf("others reserved %d, %v, want 40", got, err)
	}
	if got, _ := j.ReserveChangedScrubBudget(ctx, now, window, 100, 50, 60); got != 50 {
		t.Errorf("a changed copy got %d, want its half (50) although the others had already spent 40", got)
	}
	if got, _ := j.ReserveChangedScrubBudget(ctx, now, window, 100, 50, 10); got != 0 {
		t.Errorf("a changed copy got %d past its half", got)
	}
	if got, _ := j.ReserveScrubBudget(ctx, now, window, 100, 20); got != 10 {
		t.Errorf("the others got %d, want the 10 left of the whole budget", got)
	}
	if got, _ := j.ReserveChangedScrubBudget(ctx, now.Add(25*time.Hour), window, 100, 50, 30); got != 30 {
		t.Errorf("a day later a changed copy got %d, want 30", got)
	}
}
