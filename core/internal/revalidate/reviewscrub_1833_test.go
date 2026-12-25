package revalidate

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/localread"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

func TestScrub_AChangedCopyLargerThanTheBudgetCannotStarveTheOthers_1833(t *testing.T) {
	ctx := context.Background()
	j := openJournal(t)
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	old := now.Add(-90 * 24 * time.Hour)
	a, path, _ := commitSized(t, j, "touched.dump", 1, 30*mib, old)
	for i, n := range []string{"b.dump", "c.dump", "d.dump"} {
		commitSized(t, j, n, int64(i+5), 10*mib, old)
	}
	cfg := scrubCfg
	cfg.Interval = config.Duration(7 * 24 * time.Hour)
	recs, _ := j.ListByBackupSet(ctx, a.Set)
	need := DailyNeed(recs, 7*24*time.Hour)
	for day := 0; day < 30; day++ {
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
		b := &Budget{Ledger: j, PerDay: perDay(need * 3), Need: func(context.Context) (int64, error) { return need, nil }}
		if _, err := Run(ctx, budgetDeps(j, at, b), a.Set, cfg); err != nil {
			t.Fatal(err)
		}
	}
	if got := passedCopies(t, j, a.Set); got < 3 {
		t.Errorf("after 30 days at 3 times the needed budget only %d of 4 copies ever passed", got)
	}
}

func TestScrub_AChangedCopyMayTakeAllOfTheBudgetWhenNothingElseIsDue_1833(t *testing.T) {
	ctx := context.Background()
	j := openJournal(t)
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	a, path, _ := commitSized(t, j, "alone.dump", 1, 20*mib, now.Add(-90*24*time.Hour))
	flagChanged(t, j, a, path, now.Add(-time.Minute))
	rep, err := Run(ctx, budgetDeps(j, now, &Budget{Ledger: j, PerDay: perDay(20 * mib)}), a.Set, scrubCfg)
	if err != nil || rep.BytesRead != 20*mib || passedCopies(t, j, a.Set) != 1 {
		t.Errorf("read %d bytes, %d passed, err %v; want the whole budget for the only copy", rep.BytesRead, passedCopies(t, j, a.Set), err)
	}
}

func TestStarved_ASetWithNothingCompletedForACadenceWhileCopiesAreDue_1833(t *testing.T) {
	now := time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)
	overdue := copyDue(t, "a.dump", "COMPLETE", timePtr(now.Add(-72*time.Hour)), now)
	alsoOverdue := copyDue(t, "b.dump", "COMPLETE", timePtr(now.Add(-60*time.Hour)), now)
	if !Starved([]state.Record{overdue, alsoOverdue}, scrubCfg, now) {
		t.Error("two copies overdue by days and none verified did not read as starved")
	}
	verified := alsoOverdue
	verified.Placements = []state.Placement{verified.Placements[0]}
	verified.Placements[0].ContentVerifiedAt = timePtr(now.Add(-time.Hour))
	if Starved([]state.Record{verified}, scrubCfg, now) {
		t.Error("a set with a copy completed an hour ago reads as starved")
	}
	if copyID, starved := StarvedCopy([]state.Record{overdue, verified}, scrubCfg, now); !starved || copyID != overdue.Artifact {
		t.Errorf("an overdue copy beside a verified one: starved %v naming %s, want it to name %s", starved, copyID, overdue.Artifact)
	}
	justDue := copyDue(t, "c.dump", "COMPLETE", timePtr(now.Add(-time.Hour)), now)
	if Starved([]state.Record{justDue}, scrubCfg, now) {
		t.Error("a copy due for an hour reads as starved")
	}
	notDue := copyDue(t, "d.dump", "COMPLETE", timePtr(now.Add(time.Hour)), now)
	if Starved([]state.Record{notDue}, scrubCfg, now) {
		t.Error("a set with nothing due reads as starved")
	}
}

func TestOldestDue_NamesTheCopyThatHasWaitedLongest_1833(t *testing.T) {
	now := time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)
	records := []state.Record{
		copyDue(t, "a.dump", "COMPLETE", timePtr(now.Add(-2*time.Hour)), now),
		copyDue(t, "b.dump", "COMPLETE", timePtr(now.Add(-30*time.Hour)), now),
		copyDue(t, "c.dump", "COMPLETE", timePtr(now.Add(5*time.Hour)), now),
	}
	at, ok := OldestDue(records, scrubCfg, now)
	if !ok || !at.Equal(now.Add(-30*time.Hour)) {
		t.Errorf("OldestDue = %v, %v; want %v", at, ok, now.Add(-30*time.Hour))
	}
	if _, ok := OldestDue(records[2:], scrubCfg, now); ok {
		t.Error("OldestDue found something due in a set with nothing due")
	}
}

func TestScrub_AFailedChangedCopyIsNotReadAgainBeforeItsBackoff_1831(t *testing.T) {
	ctx := context.Background()
	j := openJournal(t)
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	old := now.Add(-90 * 24 * time.Hour)
	a := artifactNamed(t, "bad.dump")
	content := scrubBytes(3, 10*mib)
	path := completeArtifact(t, j, a, content, old)
	addLocalPlacement(t, j, a, path, content, old)
	addMediumPlacement(t, j, a, "offsite_s3", content, old)
	if err := os.WriteFile(path, scrubBytes(4, 10*mib), 0o600); err != nil {
		t.Fatal(err)
	}
	flagChanged(t, j, a, path, now.Add(-time.Hour))
	b, _, _ := commitSized(t, j, "good.dump", 9, 5*mib, old)
	for tick := 0; tick < 3; tick++ {
		at := now.Add(time.Duration(tick) * time.Minute)
		deps := budgetDeps(j, at, &Budget{Ledger: j, PerDay: perDay(40 * mib)})
		deps.Store = &perMediumStore{size: int64(len(content))}
		deps.Mediums = namedMediums{"offsite_s3": true}
		if _, err := Run(ctx, deps, a.Set, scrubCfg); err != nil {
			t.Fatal(err)
		}
	}
	rec, _ := j.Get(ctx, a)
	bad, _ := rec.LocalPlacement()
	if bad.ConsecutiveFailures != 1 {
		t.Errorf("the failed copy was read %d times in 3 minutes, want once and then its backoff", bad.ConsecutiveFailures)
	}
	if got, _ := j.ChangedLocalCopies(ctx, a.Set); len(got) != 0 {
		t.Errorf("a completed read left the copy queued as changed: %v", got)
	}
	rec, _ = j.Get(ctx, b)
	good, _ := rec.LocalPlacement()
	if good.AssuranceState != state.AssurancePassed {
		t.Errorf("the good copy was never read in 3 minutes (%s)", good.AssuranceState)
	}
}

type flipFS struct {
	flip bool
}

type flipFile struct {
	*os.File
	fs *flipFS
	n  int
}

func (f *flipFile) Read(p []byte) (int, error) {
	n, err := f.File.Read(p)
	if f.fs.flip && f.n == 0 && n > 0 {
		p[0] ^= 1
	}
	f.n++
	return n, err
}

func (f *flipFS) Open(p string) (localread.File, error) {
	x, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	return &flipFile{File: x, fs: f}, nil
}

func (f *flipFS) Stat(p string) (os.FileInfo, error) { return os.Stat(p) }

func TestScrub_AMismatchAfterAResumedReadIsReadAgainFromZeroBeforeAnyVerdict_1833(t *testing.T) {
	ctx := context.Background()
	j := openJournal(t)
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	a, path, _ := commitSized(t, j, "big.dump", 7, 40*mib, now.Add(-90*24*time.Hour))
	fsys := &flipFS{flip: true}
	run := func(at time.Time, budget int64) Report {
		deps := budgetDeps(j, at, &Budget{Ledger: j, PerDay: perDay(budget)})
		deps.Reads = localread.New(localread.Options{FS: fsys})
		rep, err := Run(ctx, deps, a.Set, scrubCfg)
		if err != nil {
			t.Fatal(err)
		}
		return rep
	}
	run(now, 25*mib)
	fsys.flip = false
	run(now.Add(25*time.Hour), 80*mib)
	rec, _ := j.Get(ctx, a)
	row, _, _ := j.LocalContentCheck(ctx, a, path)
	if rec.State == "QUARANTINED" || rec.State == "QUARANTINED_LOST" {
		t.Errorf("a good file is %s after a resumed read, with no full re-read first", rec.State)
	}
	if row.CursorOffset != 0 {
		t.Errorf("the cursor that produced the mismatch is still there at %d", row.CursorOffset)
	}
	if passedCopies(t, j, a.Set) != 1 {
		t.Error("the good copy did not pass after the re-read")
	}
}

func TestScrub_ATrueMismatchStillFailsAfterTheFullReReadAndClearsTheCursor_1833(t *testing.T) {
	ctx := context.Background()
	j := openJournal(t)
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	a, path, _ := commitSized(t, j, "rotten.dump", 7, 40*mib, now.Add(-90*24*time.Hour))
	run := func(at time.Time, budget int64) {
		if _, err := Run(ctx, budgetDeps(j, at, &Budget{Ledger: j, PerDay: perDay(budget)}), a.Set, scrubCfg); err != nil {
			t.Fatal(err)
		}
	}
	run(now, 25*mib)
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte{0xff, 0xfe}, 30*mib); err != nil {
		t.Fatal(err)
	}
	f.Close()
	run(now.Add(25*time.Hour), 120*mib)
	rec, _ := j.Get(ctx, a)
	row, _, _ := j.LocalContentCheck(ctx, a, path)
	if rec.State != "QUARANTINED" && rec.State != "QUARANTINED_LOST" {
		t.Errorf("a rotten copy is %s", rec.State)
	}
	if row.CursorOffset != 0 {
		t.Errorf("a completed read left the cursor at %d", row.CursorOffset)
	}
}

func TestScrub_TheFirstScrubOfACopyOver256MiBWithoutARowPasses_1833(t *testing.T) {
	ctx := context.Background()
	j := openJournal(t)
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	a, _, _ := commitSized(t, j, "huge.dump", 7, 260*mib, now.Add(-90*24*time.Hour))
	rep, err := Run(ctx, budgetDeps(j, now, nil), a.Set, scrubCfg)
	if err != nil {
		t.Fatal(err)
	}
	if passedCopies(t, j, a.Set) != 1 {
		t.Errorf("a clean first read did not pass: %+v", rep.Findings)
	}
}

func TestScrub_RemoteOnlyCopiesAreStillCheckedWhenTheLocalBudgetIsSpent_1833(t *testing.T) {
	ctx := context.Background()
	j := openJournal(t)
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	content := []byte("remote only")
	a := twoMediumArtifact(t, j, content, now.Add(-90*24*time.Hour))
	b := &Budget{Ledger: j, PerDay: perDay(mib)}
	if _, err := b.Reserve(ctx, now, mib); err != nil {
		t.Fatal(err)
	}
	store := &perMediumStore{size: int64(len(content))}
	deps := budgetDeps(j, now, b)
	deps.Store, deps.Mediums = store, namedMediums{"offsite_s3": true, "archive_s3": true}
	rep, err := Run(ctx, deps, a.Set, scrubCfg)
	if err != nil {
		t.Fatal(err)
	}
	if store.stats == 0 {
		t.Errorf("no existence check was made: %+v", rep.Skipped)
	}
}

func TestScrub_ASpentBudgetStillReadsNoLocalByte_1833(t *testing.T) {
	ctx := context.Background()
	j := openJournal(t)
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	a, _, _ := commitSized(t, j, "a.dump", 1, mib, now.Add(-90*24*time.Hour))
	b := &Budget{Ledger: j, PerDay: perDay(mib)}
	if _, err := b.Reserve(ctx, now, mib); err != nil {
		t.Fatal(err)
	}
	rep, err := Run(ctx, budgetDeps(j, now.Add(time.Hour), b), a.Set, scrubCfg)
	if err != nil || rep.BytesRead != 0 || len(rep.Findings) != 0 {
		t.Errorf("a spent budget read %d bytes with %d findings, err %v", rep.BytesRead, len(rep.Findings), err)
	}
}

type claimSpy struct {
	*state.Journal
	clock func() time.Time
	lag   []time.Duration
}

func (c *claimSpy) ClaimCopyScrub(ctx context.Context, a model.ArtifactID, medium, holder string, now time.Time, ttl time.Duration) (bool, error) {
	c.lag = append(c.lag, c.clock().Sub(now))
	return c.Journal.ClaimCopyScrub(ctx, a, medium, holder, now, ttl)
}

func TestScrub_ALaterCopyOfALongPassGetsALeaseFromTheMomentItIsClaimed_1833(t *testing.T) {
	ctx := context.Background()
	j := openJournal(t)
	base := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	cur := base
	a, _, _ := commitSized(t, j, "a.dump", 1, mib, base.Add(-90*24*time.Hour))
	commitSized(t, j, "b.dump", 2, mib, base.Add(-90*24*time.Hour))
	clock := func() time.Time { return cur }
	spy := &claimSpy{Journal: j, clock: clock}
	deps := budgetDeps(j, base, nil)
	deps.Journal, deps.Now = spy, clock
	var second bool
	deps.OnResult = func(Finding) { cur = cur.Add(3 * time.Hour) }
	hook := &hookFS{}
	deps.Reads = localread.New(localread.Options{FS: hook})
	n := 0
	hook.onFirst = func(string) {
		n++
		if n == 2 {
			ok, err := j.ClaimCopyScrub(ctx, artifactNamed(t, "b.dump"), state.MediumLocal, "another-process", cur, DefaultLeaseTTL)
			if err != nil {
				t.Error(err)
			}
			second = ok
		}
	}
	if _, err := Run(ctx, deps, a.Set, scrubCfg); err != nil {
		t.Fatal(err)
	}
	for _, lag := range spy.lag {
		if lag != 0 {
			t.Errorf("claim lags %v behind the clock", spy.lag)
			break
		}
	}
	if second {
		t.Error("another process could claim the copy while this pass was reading it")
	}
}

func TestScrub_AResumedReadIsStampedWhenItsFirstPartWasRead_1833(t *testing.T) {
	ctx := context.Background()
	j := openJournal(t)
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	a, path, _ := commitSized(t, j, "big.dump", 7, 40*mib, now.Add(-90*24*time.Hour))
	if _, err := Run(ctx, budgetDeps(j, now, &Budget{Ledger: j, PerDay: perDay(25 * mib)}), a.Set, scrubCfg); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(ctx, budgetDeps(j, now.Add(25*time.Hour), &Budget{Ledger: j, PerDay: perDay(25 * mib)}), a.Set, scrubCfg); err != nil {
		t.Fatal(err)
	}
	row, _, _ := j.LocalContentCheck(ctx, a, path)
	if !row.ContentVerifiedAt.Equal(now) {
		t.Errorf("a copy whose first 25 MiB were read at %v is stamped verified at %v", now, row.ContentVerifiedAt)
	}
}
