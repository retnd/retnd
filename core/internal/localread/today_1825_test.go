package localread

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type movingClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *movingClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *movingClock) set(t time.Time) {
	c.mu.Lock()
	c.now = t
	c.mu.Unlock()
}

func (c *movingClock) SleepUntil(ctx context.Context, t time.Time) error { return ctx.Err() }

func readFile(t *testing.T, r *Reader, size int) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(path, make([]byte, size), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.SHA256(context.Background(), OpScrub, path); err != nil {
		t.Fatal(err)
	}
}

func TestIssue1825_TodayCountsFromLocalMidnightAndRestartsAtTheNextOne(t *testing.T) {
	clock := &movingClock{now: time.Date(2026, 12, 24, 22, 0, 0, 0, time.Local)}
	r := New(Options{Clock: clock})
	readFile(t, r, 1000)

	got, since := r.Today()
	if got[OpScrub] != 1000 {
		t.Fatalf("before midnight read %d, want 1000", got[OpScrub])
	}
	if want := time.Date(2026, 12, 24, 22, 0, 0, 0, time.Local); !since.Equal(want) {
		t.Fatalf("since = %s, want the engine start %s", since, want)
	}

	clock.set(time.Date(2026, 12, 25, 0, 30, 0, 0, time.Local))
	readFile(t, r, 300)
	got, since = r.Today()
	if got[OpScrub] != 300 {
		t.Fatalf("after midnight read %d, want only the 300 read since", got[OpScrub])
	}
	if want := time.Date(2026, 12, 25, 0, 0, 0, 0, time.Local); !since.Equal(want) {
		t.Fatalf("since = %s, want midnight %s", since, want)
	}
	if r.Totals()[OpScrub] != 1300 {
		t.Fatalf("totals = %d, want them kept as they were", r.Totals()[OpScrub])
	}
}

func TestIssue1825_AnEngineStartedMidDayCountsFromItsStart(t *testing.T) {
	start := time.Date(2026, 12, 24, 15, 45, 0, 0, time.Local)
	r := New(Options{Clock: &movingClock{now: start}})
	got, since := r.Today()
	if len(got) != 0 || !since.Equal(start) {
		t.Fatalf("a fresh engine reported %v since %s, want nothing since %s", got, since, start)
	}
}

type countingLimiter struct {
	mu    sync.Mutex
	bytes int
}

func (c *countingLimiter) Wait(_ context.Context, _ Op, n int) error {
	c.mu.Lock()
	c.bytes += n
	c.mu.Unlock()
	return nil
}

func TestIssue1825_AnUnlimitedReaderCountsIntoTheSameTotalsAndSkipsTheBucket(t *testing.T) {
	lim := &countingLimiter{}
	r := New(Options{Limiter: lim})
	readFile(t, r, 500)
	readFile(t, r.WithoutLimit(), 700)
	if lim.bytes != 500 {
		t.Fatalf("the bucket paced %d bytes, want only the 500 of the limited reader", lim.bytes)
	}
	if r.Totals()[OpScrub] != 1200 {
		t.Fatalf("totals = %d, want both readers counted: 1200", r.Totals()[OpScrub])
	}
}
