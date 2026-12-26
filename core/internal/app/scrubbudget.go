package app

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/revalidate"
	"github.com/retnd/retnd/core/internal/state"
)

const (
	scrubNeedRefresh = time.Hour

	scrubBudgetWarnEvery = 24 * time.Hour
)

type scrubBudgetState struct {
	mu        sync.Mutex
	need      int64
	needAt    time.Time
	needSig   string
	starved   string
	starvedAt time.Time
	warnedAt  time.Time
}

type scrubNeedTerm struct {
	set      model.BackupSetID
	interval time.Duration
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

func (s *Service) scrubNeedTerms() []scrubNeedTerm {
	var terms []scrubNeedTerm
	for _, src := range s.Config.Sources {
		for _, bs := range src.BackupSets {
			if bs.Disabled || unrunnableEngine(bs.Engine) != nil || bs.Assurance.Priority == config.PriorityIntegrity {
				continue
			}
			terms = append(terms, scrubNeedTerm{bs.ID, bs.Assurance.Revalidation(bs.Revalidation).Interval.Duration()})
		}
	}
	return terms
}

func (s *Service) scrubDailyNeed(journal localCopySizes) func(context.Context) (int64, error) {
	return func(ctx context.Context) (int64, error) {
		st := &s.scrub.budget
		st.mu.Lock()
		defer st.mu.Unlock()
		terms := s.scrubNeedTerms()
		sig := fmt.Sprint(terms)
		if !st.needAt.IsZero() && st.needSig == sig && s.now().Sub(st.needAt) < scrubNeedRefresh {
			return st.need, nil
		}
		sizes, err := journal.LocalCopyBytesBySet(ctx)
		if err != nil {
			return 0, err
		}
		var total int64
		for _, term := range terms {
			total += revalidate.NeedPerDay(sizes[term.set], term.interval)
		}
		st.need, st.needAt, st.needSig = total, s.now(), sig
		return total, nil
	}
}

func (s *Service) setsByOldestDue(ctx context.Context, sets []config.BackupSet) []config.BackupSet {
	journal, ok := s.Journal.(revalidate.Journal)
	if !ok || len(sets) < 2 {
		return sets
	}
	now := s.now()
	type turn struct {
		set config.BackupSet
		at  time.Time
		due bool
	}
	turns := make([]turn, len(sets))
	for i, bs := range sets {
		turns[i].set = bs
		if records, err := journal.ListByBackupSet(ctx, bs.ID); err == nil {
			turns[i].at, turns[i].due = revalidate.OldestDue(state.ExistingBackups(records), bs.Assurance.Revalidation(bs.Revalidation), now)
		}
	}
	sort.SliceStable(turns, func(i, j int) bool {
		if turns[i].due != turns[j].due {
			return turns[i].due
		}
		return turns[i].due && turns[i].at.Before(turns[j].at)
	})
	out := make([]config.BackupSet, len(turns))
	for i, t := range turns {
		out[i] = t.set
	}
	return out
}

func (s *Service) scrubStarved(ctx context.Context) string {
	st := &s.scrub.budget
	now := s.now()
	st.mu.Lock()
	defer st.mu.Unlock()
	if !st.starvedAt.IsZero() && now.Sub(st.starvedAt) < scrubNeedRefresh {
		return st.starved
	}
	journal, ok := s.Journal.(revalidate.Journal)
	sized, hasSizes := s.Journal.(localCopySizes)
	if !ok || !hasSizes || s.Config == nil {
		return ""
	}
	local, err := sized.LocalCopyBytesBySet(ctx)
	if err != nil {
		return ""
	}
	starved := ""
	for _, src := range s.Config.Sources {
		for _, bs := range src.BackupSets {
			if local[bs.ID] == 0 || bs.Disabled || unrunnableEngine(bs.Engine) != nil || bs.Assurance.Priority == config.PriorityIntegrity {
				continue
			}
			records, err := journal.ListByBackupSet(ctx, bs.ID)
			records = state.ExistingBackups(records)
			if err != nil || starved != "" {
				continue
			}
			if copyID, found := revalidate.StarvedCopy(records, bs.Assurance.Revalidation(bs.Revalidation), now); found {
				starved = copyID.String()
			}
		}
	}
	st.starved, st.starvedAt = starved, now
	return starved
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
	starvedCopy := s.scrubStarved(ctx)
	short = short || starvedCopy != ""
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
		s.logger().ScrubBudgetShort(ctx, need, limit, starvedCopy)
	}
}
