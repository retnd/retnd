package revalidate

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/localread"
)

type steppedClock struct{ at time.Time }

func (c *steppedClock) Now() time.Time { return c.at }

func (c *steppedClock) SleepUntil(ctx context.Context, t time.Time) error {
	if t.After(c.at) {
		c.at = t
	}
	return ctx.Err()
}

func pacedDeps(deps Deps, rate int64, lease time.Duration) Deps {
	clock := &steppedClock{at: time.Now()}
	deps.Reads = localread.New(localread.Options{Limiter: localread.NewBucket(rate, clock)})
	deps.Bounds.LeaseTTL = lease
	return deps
}

func TestScrub_AFileLargerThanRateTimesLeaseFinishesOverSeveralPassesThroughTheCursor(t *testing.T) {
	ctx := context.Background()
	j := openJournal(t)
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	a, _, _ := commitSized(t, j, "long.dump", 11, 25*mib, now.Add(-90*24*time.Hour))
	cursors := cursorProbe{t, j, a.Set}

	var total int64
	passes := 0
	for passes < 8 && passedCopies(t, j, a.Set) == 0 {
		deps := pacedDeps(budgetDeps(j, now.Add(time.Duration(passes)*time.Hour), nil), mib, 10*time.Second)
		report, err := Run(ctx, deps, a.Set, scrubCfg)
		if err != nil {
			t.Fatalf("pass %d: %v", passes, err)
		}
		if report.BytesRead > 11*mib {
			t.Errorf("pass %d read %d bytes, more than rate times lease allows", passes, report.BytesRead)
		}
		total += report.BytesRead
		passes++
	}
	if passedCopies(t, j, a.Set) != 1 {
		t.Fatalf("the copy never completed in %d passes: it needs the cursor to get past one lease", passes)
	}
	if passes < 3 {
		t.Errorf("finished in %d passes, but 25 MiB at 1 MiB/s under a 10s lease needs at least 3", passes)
	}
	if total != 25*mib {
		t.Errorf("bytes read over all passes = %d, want the file size %d exactly once", total, 25*mib)
	}
	if got := cursors.offsets(); len(got) != 0 {
		t.Errorf("a finished copy left cursors %v behind", got)
	}
}

func TestScrub_AnIdentityChangeBetweenLeasesStartsTheFileOver(t *testing.T) {
	ctx := context.Background()
	j := openJournal(t)
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	a, path, content := commitSized(t, j, "swap.dump", 12, 25*mib, now.Add(-90*24*time.Hour))
	cursors := cursorProbe{t, j, a.Set}

	run := func(hour int) {
		t.Helper()
		deps := pacedDeps(budgetDeps(j, now.Add(time.Duration(hour)*time.Hour), nil), mib, 10*time.Second)
		if _, err := Run(ctx, deps, a.Set, scrubCfg); err != nil {
			t.Fatalf("pass %d: %v", hour, err)
		}
	}
	run(0)
	run(1)
	first := cursors.offsets()
	if len(first) != 1 || first[0] < 15*mib {
		t.Fatalf("after two leases the cursor is at %v, want at least 15 MiB", first)
	}

	replacement := filepath.Join(filepath.Dir(path), "replacement")
	if err := os.WriteFile(replacement, content, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(replacement, now, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, path); err != nil {
		t.Fatal(err)
	}

	run(2)
	after := cursors.offsets()
	if len(after) != 1 || after[0] > 11*mib {
		t.Errorf("after the file was replaced the cursor is at %v, want it back within one lease's reading of the start", after)
	}
}
