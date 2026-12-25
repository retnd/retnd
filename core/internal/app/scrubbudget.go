package app

import (
	"context"
	"sync"
	"time"

	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/revalidate"
)

const (
	scrubNeedRefresh = time.Hour

	scrubBudgetWarnEvery = 24 * time.Hour
)

type scrubBudgetState struct {
	mu       sync.Mutex
	need     int64
	needAt   time.Time
	warnedAt time.Time
}

type ScrubBudgetReading struct {
	LimitBytesPerDay int64
	RemainingBytes   int64
	NeedBytesPerDay  int64
	Short            bool
}

func (s *Service) ScrubBudgetReading(ctx context.Context) (ScrubBudgetReading, bool) {
	journal, ok := s.Journal.(scrubJournal)
	if !ok {
		return ScrubBudgetReading{}, false
	}
	b := s.scrubBudget(journal)
	if b == nil {
		return ScrubBudgetReading{}, false
	}
	limit, remaining, err := b.Remaining(ctx, s.now())
	if err != nil || limit == 0 {
		return ScrubBudgetReading{}, false
	}
	need, _, short, err := b.Shortfall(ctx)
	if err != nil {
		return ScrubBudgetReading{}, false
	}
	return ScrubBudgetReading{LimitBytesPerDay: limit, RemainingBytes: remaining, NeedBytesPerDay: need, Short: short}, true
}

type localCopySizes interface {
	LocalCopyBytesBySet(ctx context.Context) (map[model.BackupSetID]int64, error)
}

func (s *Service) scrubBudget(journal revalidate.Journal) *revalidate.Budget {
	ledger, ok := journal.(revalidate.BudgetLedger)
	sizes, sized := journal.(localCopySizes)
	if !ok || !sized || s.Config == nil {
		return nil
	}
	b := &revalidate.Budget{Ledger: ledger, Need: s.scrubDailyNeed(sizes)}
	if s.Config.Assurance.ReadBudgetPerDayWritten {
		perDay := s.Config.Assurance.ReadBudgetPerDay
		b.PerDay = &perDay
	}
	return b
}

func (s *Service) scrubDailyNeed(journal localCopySizes) func(context.Context) (int64, error) {
	return func(ctx context.Context) (int64, error) {
		st := &s.scrub.budget
		st.mu.Lock()
		defer st.mu.Unlock()
		if !st.needAt.IsZero() && s.now().Sub(st.needAt) < scrubNeedRefresh {
			return st.need, nil
		}
		sizes, err := journal.LocalCopyBytesBySet(ctx)
		if err != nil {
			return 0, err
		}
		var total int64
		for _, src := range s.Config.Sources {
			for _, bs := range src.BackupSets {
				if bs.Disabled || unrunnableEngine(bs.Engine) != nil {
					continue
				}
				total += revalidate.NeedPerDay(sizes[bs.ID], bs.Assurance.Revalidation(bs.Revalidation).Interval.Duration())
			}
		}
		st.need, st.needAt = total, s.now()
		return total, nil
	}
}

func (s *Service) observeScrubBudget(ctx context.Context, b *revalidate.Budget) {
	if b == nil {
		return
	}
	need, limit, short, err := b.Shortfall(ctx)
	if err != nil {
		s.logger().Error(ctx, "scrub-budget", err)
		return
	}
	now := s.now()
	st := &s.scrub.budget
	st.mu.Lock()
	warn := short && now.Sub(st.warnedAt) >= scrubBudgetWarnEvery
	switch {
	case warn:
		st.warnedAt = now
	case !short:
		st.warnedAt = time.Time{}
	}
	st.mu.Unlock()
	if warn {
		s.logger().ScrubBudgetShort(ctx, need, limit)
	}
}
