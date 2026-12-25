package revalidate

import (
	"context"
	"time"

	"github.com/retnd/retnd/core/internal/state"
)

const (
	BudgetWindow = 24 * time.Hour

	DefaultBudgetFactor = 1.5

	budgetChunk = 4 << 20

	MinDefaultBudget = budgetChunk
)

type BudgetLedger interface {
	ReserveScrubBudget(ctx context.Context, now time.Time, window time.Duration, limit, want int64) (int64, error)
	ReserveChangedScrubBudget(ctx context.Context, now time.Time, window time.Duration, limit, changedLimit, want int64) (int64, error)
	ScrubBudgetSpent(ctx context.Context, now time.Time, window time.Duration) (int64, error)
}

type Budget struct {
	Ledger BudgetLedger

	PerDay *int64

	Need func(ctx context.Context) (int64, error)
}

func (b *Budget) Limit(ctx context.Context) (int64, error) {
	if b == nil || b.Ledger == nil {
		return 0, nil
	}
	if b.PerDay != nil {
		return max(*b.PerDay, 0), nil
	}
	if b.Need == nil {
		return 0, nil
	}
	need, err := b.Need(ctx)
	if err != nil || need <= 0 {
		return 0, err
	}
	return max(int64(float64(need)*DefaultBudgetFactor), MinDefaultBudget), nil
}

func (b *Budget) Reserve(ctx context.Context, now time.Time, want int64) (int64, error) {
	limit, err := b.Limit(ctx)
	if err != nil || limit == 0 {
		return want, err
	}
	return b.Ledger.ReserveScrubBudget(ctx, now, BudgetWindow, limit, want)
}

func (b *Budget) ReserveChanged(ctx context.Context, now time.Time, want int64) (int64, error) {
	limit, err := b.Limit(ctx)
	if err != nil || limit == 0 {
		return want, err
	}
	return b.Ledger.ReserveChangedScrubBudget(ctx, now, BudgetWindow, limit, (limit+1)/2, want)
}

func (b *Budget) Remaining(ctx context.Context, now time.Time) (limit, remaining int64, err error) {
	limit, err = b.Limit(ctx)
	if err != nil || limit == 0 {
		return 0, 0, err
	}
	spent, err := b.Ledger.ScrubBudgetSpent(ctx, now, BudgetWindow)
	if err != nil {
		return limit, 0, err
	}
	return limit, max(limit-spent, 0), nil
}

func (b *Budget) Exhausted(ctx context.Context, now time.Time) (bool, error) {
	limit, remaining, err := b.Remaining(ctx, now)
	return limit > 0 && remaining == 0, err
}

func (b *Budget) Shortfall(ctx context.Context) (need, limit int64, short bool, err error) {
	if b == nil || b.Need == nil {
		return 0, 0, false, nil
	}
	if need, err = b.Need(ctx); err != nil {
		return 0, 0, false, err
	}
	if limit, err = b.Limit(ctx); err != nil {
		return need, 0, false, err
	}
	return need, limit, limit > 0 && limit < need, nil
}

func DailyNeed(records []state.Record, interval time.Duration) int64 {
	var size int64
	for _, rec := range records {
		if p, ok := rec.LocalPlacement(); ok && p.Size != nil {
			size += *p.Size
		}
	}
	return NeedPerDay(size, interval)
}

func NeedPerDay(sizeBytes int64, interval time.Duration) int64 {
	if interval <= 0 {
		return 0
	}
	return int64(float64(sizeBytes) * float64(BudgetWindow) / float64(interval))
}
