package revalidate

import (
	"context"
	"math/rand"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

const mib = int64(1 << 20)

func scrubBytes(seed int64, n int64) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(seed)).Read(b)
	return b
}

func perDay(n int64) *int64 { return &n }

type memCursors struct {
	mu      sync.Mutex
	saved   map[string]ScrubCursor
	changed map[string]bool
}

func newMemCursors() *memCursors {
	return &memCursors{saved: map[string]ScrubCursor{}, changed: map[string]bool{}}
}

func (m *memCursors) LoadScrubCursor(_ context.Context, a model.ArtifactID, path string) (ScrubCursor, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.saved[a.String()+"|"+path]
	return c, ok, nil
}

func (m *memCursors) SaveScrubCursor(_ context.Context, a model.ArtifactID, path string, c ScrubCursor) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.saved[a.String()+"|"+path] = c
	return nil
}

func (m *memCursors) DropScrubCursor(_ context.Context, a model.ArtifactID, path string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.saved, a.String()+"|"+path)
	return nil
}

func (m *memCursors) ChangedCopy(_ context.Context, a model.ArtifactID, _ string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.changed[a.Name], nil
}

func (m *memCursors) offsets() []int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []int64
	for _, c := range m.saved {
		out = append(out, c.Offset)
	}
	return out
}

func budgetDeps(j *state.Journal, now time.Time, b *Budget, c ScrubCursors) Deps {
	return Deps{
		Journal: j, Budget: b, Cursors: c,
		Now:    func() time.Time { return now },
		Bounds: Bounds{GlobalConcurrency: 1, Rand: func() float64 { return 0 }},
	}
}

func commitSized(t *testing.T, j *state.Journal, name string, seed, size int64, at time.Time) (model.ArtifactID, string, []byte) {
	t.Helper()
	a := artifactNamed(t, name)
	content := scrubBytes(seed, size)
	path := commitArtifactWithPlacement(t, j, a, content, at)
	return a, path, content
}

func passedCopies(t *testing.T, j *state.Journal, set model.BackupSetID) int {
	t.Helper()
	recs, err := j.ListByBackupSet(context.Background(), set)
	if err != nil {
		t.Fatalf("ListByBackupSet: %v", err)
	}
	n := 0
	for _, r := range recs {
		if p, ok := r.LocalPlacement(); ok && p.AssuranceState == state.AssurancePassed {
			n++
		}
	}
	return n
}

func TestScrub_StopsAtDailyBudget(t *testing.T) {
	ctx := context.Background()
	j := openJournal(t)
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	long := now.Add(-90 * 24 * time.Hour)
	var set model.BackupSetID
	for i, name := range []string{"a.dump", "b.dump", "c.dump"} {
		a, _, _ := commitSized(t, j, name, int64(i+1), 40*mib, long)
		set = a.Set
	}
	cursors := newMemCursors()
	deps := budgetDeps(j, now, &Budget{Ledger: j, PerDay: perDay(100 * mib)}, cursors)

	report, err := Run(ctx, deps, set, scrubCfg)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if report.BytesRead > 100*mib {
		t.Fatalf("the pass read %d bytes against a budget of %d", report.BytesRead, 100*mib)
	}
	if report.BytesRead != 100*mib {
		t.Errorf("the pass read %d bytes, want the whole budget %d spent", report.BytesRead, 100*mib)
	}
	if got := passedCopies(t, j, set); got != 2 {
		t.Errorf("%d copies passed, want 2 whole copies and the third left partly done", got)
	}
	if got := cursors.offsets(); len(got) != 1 || got[0] != 20*mib {
		t.Errorf("cursors = %v, want one cursor at %d", got, 20*mib)
	}

	recs, _ := j.ListByBackupSet(ctx, set)
	for _, r := range recs {
		p, _ := r.LocalPlacement()
		if p.AssuranceState == state.AssuranceFailed || p.AssuranceState == state.AssuranceCouldNotComplete || p.ConsecutiveFailures != 0 {
			t.Errorf("%s reads %q with %d failures: running out of budget is not a failure of the copy", r.Artifact.Name, p.AssuranceState, p.ConsecutiveFailures)
		}
	}
	if due := SelectDue(recs, scrubCfg, now.Add(time.Hour)); len(due) != 1 {
		t.Errorf("%d copies are due an hour later, want only the unfinished one", len(due))
	}
}

func TestScrub_ResumesMidFileFromCursor(t *testing.T) {
	ctx := context.Background()
	j := openJournal(t)
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	a, _, _ := commitSized(t, j, "big.dump", 7, 40*mib, now.Add(-90*24*time.Hour))
	cursors := newMemCursors()

	first, err := Run(ctx, budgetDeps(j, now, &Budget{Ledger: j, PerDay: perDay(25 * mib)}, cursors), a.Set, scrubCfg)
	if err != nil {
		t.Fatalf("first pass: %v", err)
	}
	if first.BytesRead != 25*mib {
		t.Fatalf("first pass read %d, want %d", first.BytesRead, 25*mib)
	}
	if passedCopies(t, j, a.Set) != 0 {
		t.Fatal("a partly read copy was recorded as passed")
	}

	later := now.Add(25 * time.Hour)
	second, err := Run(ctx, budgetDeps(j, later, &Budget{Ledger: j, PerDay: perDay(25 * mib)}, cursors), a.Set, scrubCfg)
	if err != nil {
		t.Fatalf("second pass: %v", err)
	}
	if first.BytesRead+second.BytesRead != 40*mib {
		t.Errorf("bytes read add up to %d, want the file size %d exactly once", first.BytesRead+second.BytesRead, 40*mib)
	}
	if passedCopies(t, j, a.Set) != 1 {
		t.Errorf("the resumed digest did not match the hash recorded for the file: %d copies passed", passedCopies(t, j, a.Set))
	}
	if got := cursors.offsets(); len(got) != 0 {
		t.Errorf("a finished copy left cursors %v behind", got)
	}
}

func TestScrub_CursorDiscardedWhenFileIdentityChanges(t *testing.T) {
	ctx := context.Background()
	j := openJournal(t)
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	a, path, content := commitSized(t, j, "swap.dump", 9, 40*mib, now.Add(-90*24*time.Hour))
	cursors := newMemCursors()

	if _, err := Run(ctx, budgetDeps(j, now, &Budget{Ledger: j, PerDay: perDay(25 * mib)}, cursors), a.Set, scrubCfg); err != nil {
		t.Fatalf("first pass: %v", err)
	}
	if got := cursors.offsets(); len(got) != 1 || got[0] != 25*mib {
		t.Fatalf("fixture: cursors = %v", got)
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

	second, err := Run(ctx, budgetDeps(j, now.Add(48*time.Hour), &Budget{Ledger: j, PerDay: perDay(0)}, cursors), a.Set, scrubCfg)
	if err != nil {
		t.Fatalf("second pass: %v", err)
	}
	if second.BytesRead != 40*mib {
		t.Errorf("second pass read %d, want the whole file %d again: the cursor of a replaced file was resumed", second.BytesRead, 40*mib)
	}
	if passedCopies(t, j, a.Set) != 1 {
		t.Error("the copy did not pass after a full re-read")
	}
}

func TestScrub_WarnsWhenBudgetCannotCoverCadence(t *testing.T) {
	ctx := context.Background()
	j := openJournal(t)
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	a, _, _ := commitSized(t, j, "need.dump", 3, 10*mib, now.Add(-90*24*time.Hour))
	recs, _ := j.ListByBackupSet(ctx, a.Set)

	need := DailyNeed(recs, 24*time.Hour)
	if need != 10*mib {
		t.Fatalf("DailyNeed = %d, want %d: a set read every 24h owes its size each day", need, 10*mib)
	}
	if got := DailyNeed(recs, 7*24*time.Hour); got != 10*mib/7 {
		t.Errorf("DailyNeed at a weekly cadence = %d, want %d", got, 10*mib/7)
	}

	short := &Budget{Ledger: j, PerDay: perDay(5 * mib), Need: func(context.Context) (int64, error) { return need, nil }}
	gotNeed, limit, isShort, err := short.Shortfall(ctx)
	if err != nil || !isShort || gotNeed != need || limit != 5*mib {
		t.Errorf("Shortfall = %d, %d, %v, %v; want need %d against 5 MiB, short", gotNeed, limit, isShort, err, need)
	}
	enough := &Budget{Ledger: j, PerDay: perDay(10 * mib), Need: short.Need}
	if _, _, isShort, _ := enough.Shortfall(ctx); isShort {
		t.Error("a budget equal to the need was reported short")
	}
	none := &Budget{Ledger: j, PerDay: perDay(0), Need: short.Need}
	if _, _, isShort, _ := none.Shortfall(ctx); isShort {
		t.Error("no budget at all was reported short")
	}
}

func TestScrub_DefaultBudgetIsOneAndAHalfTimesTheDailyNeed(t *testing.T) {
	ctx := context.Background()
	j := openJournal(t)
	b := &Budget{Ledger: j, Need: func(context.Context) (int64, error) { return 100 * mib, nil }}
	if got, err := b.Limit(ctx); err != nil || got != 150*mib {
		t.Errorf("default limit = %d, %v; want %d", got, err, 150*mib)
	}
	tiny := &Budget{Ledger: j, Need: func(context.Context) (int64, error) { return 10, nil }}
	if got, _ := tiny.Limit(ctx); got != MinDefaultBudget {
		t.Errorf("a default budget for 10 bytes a day is %d, want the floor %d so a small file can finish", got, MinDefaultBudget)
	}
	b.PerDay = perDay(0)
	if got, _ := b.Limit(ctx); got != 0 {
		t.Errorf("an explicit 0 gave limit %d, want 0 meaning no budget", got)
	}
	var nilBudget *Budget
	if got, err := nilBudget.Limit(ctx); err != nil || got != 0 {
		t.Errorf("a nil budget gave %d, %v; want no limit", got, err)
	}
}

func TestScrub_BudgetSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	j := openJournal(t)
	start := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	total := int64(0)
	for hour := 0; hour < 24; hour++ {
		restarted := &Budget{Ledger: j, PerDay: perDay(100 * mib)}
		got, err := restarted.Reserve(ctx, start.Add(time.Duration(hour)*time.Hour), 40*mib)
		if err != nil {
			t.Fatalf("hour %d: %v", hour, err)
		}
		total += got
	}
	if total != 100*mib {
		t.Errorf("24 hourly restarts read %d bytes, want exactly one budget of %d", total, 100*mib)
	}
	fresh := &Budget{Ledger: j, PerDay: perDay(100 * mib)}
	if got, _ := fresh.Reserve(ctx, start.Add(24*time.Hour+time.Minute), 40*mib); got != 40*mib {
		t.Errorf("a day after the first read the budget granted %d, want 40 MiB again", got)
	}
}

func TestScrub_BudgetSurvivesAClockThatJumps(t *testing.T) {
	ctx := context.Background()
	j := openJournal(t)
	b := &Budget{Ledger: j, PerDay: perDay(100 * mib)}
	t0 := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	if got, _ := b.Reserve(ctx, t0, 100*mib); got != 100*mib {
		t.Fatalf("fixture: granted %d", got)
	}
	back := t0.Add(-10 * time.Hour)
	if got, _ := b.Reserve(ctx, back, mib); got != 0 {
		t.Errorf("after the clock went back 10h the budget granted %d, want 0", got)
	}
	if got, _ := b.Reserve(ctx, back.Add(23*time.Hour), mib); got != 0 {
		t.Errorf("23h after the jump back the budget granted %d, want 0: the spent bytes must not be forgotten when the clock moves back", got)
	}
	if got, _ := b.Reserve(ctx, back.Add(24*time.Hour+2*time.Minute), mib); got != mib {
		t.Errorf("a day after the jump back the budget granted %d, want 1 MiB", got)
	}
}

func TestScrub_ChangedCopyComesFirst(t *testing.T) {
	ctx := context.Background()
	j := openJournal(t)
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	long := now.Add(-90 * 24 * time.Hour)
	var set model.BackupSetID
	for i, name := range []string{"a.dump", "b.dump", "c.dump", "d.dump"} {
		a, _, _ := commitSized(t, j, name, int64(i+20), mib, long)
		set = a.Set
	}
	cursors := newMemCursors()
	cursors.changed["d.dump"] = true

	var order []string
	deps := budgetDeps(j, now, nil, cursors)
	deps.OnResult = func(f Finding) { order = append(order, f.Artifact.Name) }
	if _, err := Run(ctx, deps, set, scrubCfg); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(order) != 4 || order[0] != "d.dump" {
		t.Errorf("order = %v, want the copy flagged as changed first", order)
	}
}

type listCounting struct {
	Journal
	lists int
}

func (l *listCounting) ListByBackupSet(ctx context.Context, set model.BackupSetID) ([]state.Record, error) {
	l.lists++
	return l.Journal.ListByBackupSet(ctx, set)
}

func TestScrub_AnExhaustedBudgetCostsAnIdlePollNothing(t *testing.T) {
	ctx := context.Background()
	j := openJournal(t)
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	a, _, _ := commitSized(t, j, "a.dump", 1, mib, now.Add(-90*24*time.Hour))
	b := &Budget{Ledger: j, PerDay: perDay(mib)}
	if got, _ := b.Reserve(ctx, now, mib); got != mib {
		t.Fatalf("fixture: granted %d", got)
	}

	counting := &listCounting{Journal: j}
	deps := budgetDeps(j, now.Add(time.Hour), b, newMemCursors())
	deps.Journal = counting
	report, err := Run(ctx, deps, a.Set, scrubCfg)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if counting.lists != 0 || report.BytesRead != 0 {
		t.Errorf("an exhausted budget still listed the journal %d times and read %d bytes", counting.lists, report.BytesRead)
	}
	if len(report.Skipped) != 1 || report.Skipped[0].Reason != SkipBudget {
		t.Errorf("skipped = %+v, want the budget named as the reason", report.Skipped)
	}
}

func TestScrub_LocalCopyBytesBySetSumsActiveLocalCopies(t *testing.T) {
	ctx := context.Background()
	j := openJournal(t)
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	a, _, _ := commitSized(t, j, "a.dump", 1, 3*mib, now)
	commitSized(t, j, "b.dump", 2, 2*mib, now)
	got, err := j.LocalCopyBytesBySet(ctx)
	if err != nil || len(got) != 1 || got[a.Set] != 5*mib {
		t.Errorf("sizes = %v, %v; want %d for the one set", got, err, 5*mib)
	}
}

func TestScrub_NoBudgetReadsEverything(t *testing.T) {
	ctx := context.Background()
	j := openJournal(t)
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	var set model.BackupSetID
	for i, name := range []string{"a.dump", "b.dump"} {
		a, _, _ := commitSized(t, j, name, int64(i+40), 4*mib, now.Add(-90*24*time.Hour))
		set = a.Set
	}
	report, err := Run(ctx, budgetDeps(j, now, &Budget{Ledger: j, PerDay: perDay(0)}, newMemCursors()), set, scrubCfg)
	if err != nil || report.BytesRead != 8*mib || passedCopies(t, j, set) != 2 {
		t.Errorf("read %d bytes, %d passed, err %v; want everything read with budget 0", report.BytesRead, passedCopies(t, j, set), err)
	}
}
