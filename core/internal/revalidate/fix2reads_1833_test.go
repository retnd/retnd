package revalidate

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/localread"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

func quarantinedState(s string) bool { return s == "QUARANTINED" || s == "QUARANTINED_LOST" }

func TestScrub_ACopyBiggerThanADaysBudgetReachesAVerdict_1833(t *testing.T) {
	flipAt30 := func(t *testing.T, path string) {
		f, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteAt([]byte{0xff, 0xfe, 0x01}, 30*mib); err != nil {
			t.Fatal(err)
		}
	}
	touch := func(t *testing.T, path string) {
		at := time.Now().Add(time.Hour)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	grow := func(t *testing.T, path string) {
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.Write(scrubBytes(99, mib)); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name       string
		rotten     bool
		staleFirst bool
		budget     int64
		between    func(t *testing.T, path string)
		betweenDay int
		maxDays    int
	}{
		{name: "rotten, read in one go", rotten: true, budget: 80 * mib, maxDays: 1},
		{name: "rotten, budget smaller than the copy, resumed every day", rotten: true, budget: 25 * mib, maxDays: 8},
		{name: "rotten, budget of one chunk a day", rotten: true, budget: 4 * mib, maxDays: 40},
		{name: "rotten, mtime changes after the first day", rotten: true, budget: 25 * mib, between: touch, betweenDay: 1, maxDays: 14},
		{name: "rotten, size changes after the first day", rotten: true, budget: 25 * mib, between: grow, betweenDay: 1, maxDays: 14},
		{name: "rotten, mtime changes on the day the verdict would come", rotten: true, budget: 25 * mib, between: touch, betweenDay: 3, maxDays: 16},
		{name: "good, stale partial hash from the first day", staleFirst: true, budget: 25 * mib, maxDays: 8},
		{name: "good, stale partial hash and mtime changes after the first day", staleFirst: true, budget: 25 * mib, between: touch, betweenDay: 1, maxDays: 10},
		{name: "good, stale partial hash and budget of one chunk a day", staleFirst: true, budget: 4 * mib, maxDays: 40},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			j := openJournal(t)
			now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
			a, path, _ := commitSized(t, j, "big.dump", 7, 40*mib, now.Add(-90*24*time.Hour))
			if tc.rotten {
				flipAt30(t, path)
			}
			fsys := &flipFS{flip: tc.staleFirst}
			cfg := scrubCfg
			cfg.Interval = config.Duration(7 * 24 * time.Hour)
			recs, _ := j.ListByBackupSet(ctx, a.Set)
			need := DailyNeed(recs, 7*24*time.Hour)
			ended := -1
			for day := 0; day < tc.maxDays+1 && ended < 0; day++ {
				if tc.between != nil && day == tc.betweenDay {
					tc.between(t, path)
				}
				if day == 1 {
					fsys.flip = false
				}
				deps := budgetDeps(j, now.Add(time.Duration(day)*25*time.Hour), &Budget{Ledger: j, PerDay: perDay(tc.budget), Need: func(context.Context) (int64, error) { return need, nil }})
				deps.Reads = localread.New(localread.Options{FS: fsys})
				if _, err := Run(ctx, deps, a.Set, cfg); err != nil {
					t.Fatal(err)
				}
				rec, _ := j.Get(ctx, a)
				if quarantinedState(rec.State) || passedCopies(t, j, a.Set) == 1 {
					ended = day
				}
			}
			rec, _ := j.Get(ctx, a)
			if ended < 0 {
				t.Fatalf("no verdict after %d days: state %s", tc.maxDays+1, rec.State)
			}
			if tc.rotten && !quarantinedState(rec.State) {
				t.Errorf("a rotten copy ended as %s", rec.State)
			}
			if !tc.rotten && quarantinedState(rec.State) {
				t.Errorf("a good copy was condemned on day %d by a stale partial hash: %s", ended, rec.State)
			}
		})
	}
}

func steadyChangedRead1833(t *testing.T, others int, factor float64, touchedSize int64, perPass int) {
	t.Helper()
	ctx := context.Background()
	j := openJournal(t)
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	old := now.Add(-90 * 24 * time.Hour)
	a, path, _ := commitSized(t, j, "zz-changed.dump", 1, touchedSize, old)
	for i := 0; i < others; i++ {
		commitSized(t, j, "o"+string(rune('a'+i))+".dump", int64(i+5), 8*mib, old)
	}
	cfg := scrubCfg
	cfg.MaxPerCycle = perPass
	recs, _ := j.ListByBackupSet(ctx, a.Set)
	need := DailyNeed(recs, 24*time.Hour)
	limit := int64(float64(need) * factor)
	flaggedAt := 60
	read := -1
	for hour := 0; hour < 24*21; hour++ {
		at := now.Add(time.Duration(hour) * time.Hour)
		if hour == flaggedAt {
			if err := os.Chtimes(path, at, at); err != nil {
				t.Fatal(err)
			}
			info, _ := os.Stat(path)
			if err := j.MarkLocalContentChanged(ctx, a, path, state.IdentityOf(info), at); err != nil {
				flagChanged(t, j, a, path, at)
			}
		}
		b := &Budget{Ledger: j, PerDay: perDay(limit), Need: func(context.Context) (int64, error) { return need, nil }}
		if _, err := Run(ctx, budgetDeps(j, at, b), a.Set, cfg); err != nil {
			t.Fatal(err)
		}
		if hour >= flaggedAt {
			if left, _ := j.ChangedLocalCopies(ctx, a.Set); len(left) == 0 {
				read = hour - flaggedAt
				break
			}
		}
	}
	if read < 0 {
		t.Errorf("a changed copy of %d MiB was not checked in 19 days at a budget of %.2f times the need", touchedSize/mib, factor)
	}
}

func TestScrub_AChangedCopyIsReadWhenThePassesAreSmallAndTheBudgetIsBelowTheNeed_1833(t *testing.T) {
	steadyChangedRead1833(t, 12, 0.5, 4*mib, 2)
}

func TestScrub_AsManyChangedCopiesAsThePassTakesLeavePlacesForTheRest_1833(t *testing.T) {
	ctx := context.Background()
	j := openJournal(t)
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	old := now.Add(-90 * 24 * time.Hour)
	var ids []model.ArtifactID
	var paths []string
	for i, n := range []string{"t1.dump", "t2.dump"} {
		a, p, _ := commitSized(t, j, n, int64(i+1), 30*mib, old)
		ids, paths = append(ids, a), append(paths, p)
	}
	for i, n := range []string{"b.dump", "c.dump", "d.dump"} {
		commitSized(t, j, n, int64(i+5), 8*mib, old)
	}
	cfg := scrubCfg
	cfg.Interval = config.Duration(7 * 24 * time.Hour)
	cfg.MaxPerCycle = 2
	recs, _ := j.ListByBackupSet(ctx, ids[0].Set)
	need := DailyNeed(recs, 7*24*time.Hour)
	for hour := 0; hour < 24*30; hour += 6 {
		at := now.Add(time.Duration(hour) * time.Hour)
		if hour%24 == 0 {
			for i := range ids {
				if err := os.Chtimes(paths[i], at, at); err != nil {
					t.Fatal(err)
				}
				if hour == 0 {
					flagChanged(t, j, ids[i], paths[i], at)
					continue
				}
				info, _ := os.Stat(paths[i])
				if err := j.MarkLocalContentChanged(ctx, ids[i], paths[i], state.IdentityOf(info), at); err != nil {
					t.Fatal(err)
				}
			}
		}
		b := &Budget{Ledger: j, PerDay: perDay(need * 3 / 2), Need: func(context.Context) (int64, error) { return need, nil }}
		if _, err := Run(ctx, budgetDeps(j, at, b), ids[0].Set, cfg); err != nil {
			t.Fatal(err)
		}
	}
	if got := passedCopies(t, j, ids[0].Set); got < 3 {
		t.Errorf("after 30 days at 1.5 times the need only %d copies ever passed", got)
	}
}

func TestStarved_ATouchedBigCopyThatNeverFinishesIsWarnedAbout_1833(t *testing.T) {
	ctx := context.Background()
	j := openJournal(t)
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	old := now.Add(-90 * 24 * time.Hour)
	a, path, _ := commitSized(t, j, "touched.dump", 1, 30*mib, old)
	for i, n := range []string{"b.dump", "c.dump", "d.dump"} {
		commitSized(t, j, n, int64(i+5), 8*mib, old)
	}
	cfg := scrubCfg
	cfg.Interval = config.Duration(7 * 24 * time.Hour)
	recs, _ := j.ListByBackupSet(ctx, a.Set)
	need := DailyNeed(recs, 7*24*time.Hour)
	starved, short := false, false
	for day := 0; day < 40; day++ {
		at := now.Add(time.Duration(day) * 25 * time.Hour)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
		if day == 0 {
			flagChanged(t, j, a, path, at)
		} else {
			info, _ := os.Stat(path)
			if err := j.MarkLocalContentChanged(ctx, a, path, state.IdentityOf(info), at); err != nil {
				t.Fatal(err)
			}
		}
		b := &Budget{Ledger: j, PerDay: perDay(need * 3 / 2), Need: func(context.Context) (int64, error) { return need, nil }}
		if _, err := Run(ctx, budgetDeps(j, at, b), a.Set, cfg); err != nil {
			t.Fatal(err)
		}
		recs, _ = j.ListByBackupSet(ctx, a.Set)
		if day > 14 {
			_, _, s, _ := b.Shortfall(ctx)
			short, starved = short || s, starved || Starved(recs, cfg, at)
		}
	}
	rec, _ := j.Get(ctx, a)
	p, _ := rec.LocalPlacement()
	if p.AssuranceState != state.AssurancePassed && !short && !starved {
		t.Error(fmt.Sprint("a copy that is never finished in 40 days raises no warning"))
	}
}
