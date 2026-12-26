package snapshotretention

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

type ReadOutcome string

const (
	ReadGood       ReadOutcome = "good"
	ReadBad        ReadOutcome = "bad"
	ReadIncomplete ReadOutcome = "incomplete"
)

type Reading struct {
	Run        string
	Snapshot   backupengine.SnapshotID
	Outcome    ReadOutcome
	StartedAt  time.Time
	FinishedAt time.Time
	BytesRead  int64
	FilesRead  int64
	Why        string
	Attempts   int
	StartID    int64
	Limited    bool
}

var ErrReadStillRunning = errors.New("An earlier read of this backup set's restore point was given up on and is still running, so no new read is started until the storage answers it or the daemon restarts.") //nolint:staticcheck

var abandonedReads sync.Map

func abandonedKey(bs config.BackupSet) string { return bs.UUID + "|" + string(bs.Repository.Domain) }

func (p Pruner) abandonedStillRunning(bs config.BackupSet) bool {
	running, ok := abandonedReads.Load(abandonedKey(bs))
	if !ok {
		return false
	}
	select {
	case <-running.(chan struct{}):
		return false
	default:
		return true
	}
}

var ErrReadFirst = errors.New("snapshotretention: the restore point has to be read before anything is deleted")

const (
	maxFindingsInAReason = 3
	afterReadLimit       = 10 * time.Second
	defaultIdleLimit     = 15 * time.Minute
	abandonGrace         = time.Second
)

func (p Pruner) clock() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

func hasDelete(verdicts []Verdict) bool {
	for _, v := range verdicts {
		if v.Action == Delete {
			return true
		}
	}
	return false
}

func (p Pruner) restorePointRun(ctx context.Context, bs config.BackupSet, verdicts []Verdict) (state.SnapshotRun, bool, error) {
	if !hasDelete(verdicts) {
		return state.SnapshotRun{}, false, nil
	}
	if protectsLastKnownGood(bs) {
		run, err := p.Catalog.LastKnownGoodSnapshot(ctx, bs.UUID)
		switch {
		case errors.Is(err, state.ErrSnapshotRunNotFound):
			return state.SnapshotRun{}, false, nil
		case err != nil:
			return state.SnapshotRun{}, false, fmt.Errorf("snapshotretention: reading %s's restore point: %w", bs.ID, err)
		case run.SnapshotID == "":
			return state.SnapshotRun{}, false, nil
		}
		return run, true, nil
	}
	for i := len(verdicts) - 1; i >= 0; i-- {
		if verdicts[i].Action != Keep || verdicts[i].Run == "" {
			continue
		}
		run, err := p.Catalog.GetSnapshotRun(ctx, verdicts[i].Run)
		if err != nil {
			return state.SnapshotRun{}, false, fmt.Errorf("snapshotretention: reading the newest kept snapshot of %s: %w", bs.ID, err)
		}
		return run, true, nil
	}
	return state.SnapshotRun{}, false, nil
}

func (p Pruner) badNewsSince(ctx context.Context, run state.SnapshotRun, afterID int64) (bool, error) {
	summary, err := p.Catalog.SnapshotReadSummary(ctx, run.RunID)
	if err != nil {
		return false, fmt.Errorf("snapshotretention: reading the record of reads of run %s: %w", run.RunID, err)
	}
	return summary.LastBadID > afterID, nil
}

func stamp(t time.Time) string { return t.UTC().Format("2006-01-02 15:04 UTC") }

func ClassifyRead(report backupengine.VerifyReport, err error) (ReadOutcome, string) {
	switch {
	case err == nil:
		return ReadGood, ""
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return ReadIncomplete, err.Error()
	case errors.Is(err, backupengine.ErrReadStopped):
		why := err.Error()
		if len(report.Errors) > 0 {
			why += "; findings before it stopped: " + strings.Join(report.Errors[:min(len(report.Errors), maxFindingsInAReason)], "; ")
		}
		return ReadIncomplete, why
	case len(report.Errors) > 0:
		shown := report.Errors[:min(len(report.Errors), maxFindingsInAReason)]
		why := strings.Join(shown, "; ")
		if more := len(report.Errors) - len(shown); more > 0 {
			why += fmt.Sprintf(" (and %d more)", more)
		}
		return ReadBad, why
	case errors.Is(err, backupengine.ErrSnapshotNotFound):
		return ReadBad, "its manifest is not in the repository"
	}
	return ReadIncomplete, err.Error()
}

func (r Reading) Sentence() string {
	switch {
	case r.Outcome == "":
		return ""
	case r.Outcome == ReadGood && r.Why != "":
		return fmt.Sprintf("%s, the restore point that stays, was read in full on %s and read clean (%s).", r.Snapshot, stamp(r.FinishedAt), r.Why)
	case r.Outcome == ReadGood:
		return fmt.Sprintf("%s, the restore point that stays, was read in full on %s and read clean.", r.Snapshot, stamp(r.FinishedAt))
	case r.Outcome == ReadBad:
		return fmt.Sprintf("%s, the restore point that stays, was read in full on %s and found damage: %s. Nothing in this backup set was deleted.", r.Snapshot, stamp(r.FinishedAt), r.Why)
	}
	return fmt.Sprintf("%s, the restore point that stays, could not be read in full (%s). Nothing in this backup set was deleted.", r.Snapshot, r.Why)
}

func (p Pruner) idleLimit() time.Duration {
	if p.IdleLimit > 0 {
		return p.IdleLimit
	}
	return defaultIdleLimit
}

func sizeOf(run state.SnapshotRun) int64 {
	if run.LogicalBytes == nil {
		return 0
	}
	return *run.LogicalBytes
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit && exp < 4; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTP"[exp])
}

func roughly(d time.Duration) string {
	switch minutes := int(math.Round(d.Minutes())); {
	case d < time.Minute:
		return "under a minute"
	case minutes == 1:
		return "about a minute"
	case minutes < 120:
		return fmt.Sprintf("about %d minutes", minutes)
	default:
		return fmt.Sprintf("about %.1f hours", d.Hours())
	}
}

func (p Pruner) RestorePointRead(ctx context.Context, now time.Time, bs config.BackupSet, verdicts []Verdict) (string, error) {
	run, ok, err := p.restorePointRun(ctx, bs, verdicts)
	if err != nil || !ok {
		return "", err
	}
	summary, err := p.Catalog.SnapshotReadSummary(ctx, run.RunID)
	if err != nil {
		return "", fmt.Errorf("snapshotretention: reading the record of reads of run %s: %w", run.RunID, err)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "%s is the restore point that stays, and this apply reads it in full first, before the first delete: every file in it is read back and checked", run.SnapshotID)
	size := sizeOf(run)
	rate := int64(0)
	if p.Rate != nil {
		rate = p.Rate()
	}
	switch {
	case size > 0 && rate > 0:
		fmt.Fprintf(&b, " (%s at %s/s, %s)", humanBytes(size), humanBytes(rate), roughly(time.Duration(float64(size)/float64(rate)*float64(time.Second))))
	case size > 0:
		fmt.Fprintf(&b, " (%s, not rate limited)", humanBytes(size))
	case rate > 0:
		fmt.Fprintf(&b, " (at %s/s)", humanBytes(rate))
	}
	b.WriteString(". If it cannot be read in full or is damaged, nothing in this backup set is deleted.")
	if p.abandonedStillRunning(bs) {
		b.WriteString(" An earlier read of it that was given up on is still running, so an apply is refused until the storage answers it.")
	}
	if bad := summary.LastBadAt; bad != nil && (summary.LastGoodAt == nil || summary.LastBadID > summary.LastGoodID) {
		fmt.Fprintf(&b, " The last read of it found damage on %s: %s.", stamp(*bad), summary.LastBadReason)
	}
	switch n := summary.IncompleteSinceGood; {
	case n == 1:
		fmt.Fprintf(&b, " The last attempt to read it did not finish: %s.", summary.LastIncompleteWhy)
	case n > 1:
		fmt.Fprintf(&b, " The last %d attempts to read it did not finish: %s.", n, summary.LastIncompleteWhy)
	}
	return b.String(), nil
}

var errIdle = errors.New("no bytes were read")

func (p Pruner) ReadRestorePoint(ctx context.Context, now time.Time, bs config.BackupSet, confirmed []Verdict) (Reading, error) {
	run, ok, err := p.restorePointRun(ctx, bs, confirmed)
	if err != nil || !ok {
		return Reading{}, err
	}
	summary, err := p.Catalog.SnapshotReadSummary(ctx, run.RunID)
	if err != nil {
		return Reading{}, fmt.Errorf("snapshotretention: reading the record of reads of run %s: %w", run.RunID, err)
	}
	if running, ok := abandonedReads.Load(abandonedKey(bs)); ok {
		select {
		case <-running.(chan struct{}):
			abandonedReads.Delete(abandonedKey(bs))
		default:
			return Reading{}, ErrReadStillRunning
		}
	}
	reading := Reading{Run: run.RunID, Snapshot: backupengine.SnapshotID(run.SnapshotID), StartID: summary.LastID}

	readCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	idle := p.idleLimit()
	var limited atomic.Bool
	watchdog := time.AfterFunc(idle, func() {
		why := fmt.Errorf("%w for %s, so the read was stopped", errIdle, idle)
		limited.Store(true)
		cancel(why)
		if p.OnLimit != nil {
			p.OnLimit(reading.Snapshot, why.Error())
		}
	})
	defer watchdog.Stop()
	pace := func(c context.Context, n int) error {
		watchdog.Reset(idle)
		if p.Pace != nil {
			watchdog.Stop()
			if err := p.Pace(c, n); err != nil {
				return err
			}
			watchdog.Reset(idle)
		}
		return nil
	}

	reading.StartedAt = p.clock()
	type verified struct {
		report backupengine.VerifyReport
		err    error
	}
	answer := make(chan verified, 1)
	panicked := make(chan any, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		defer func() {
			if r := recover(); r != nil {
				panicked <- r
				answer <- verified{}
			}
		}()
		report, err := p.Repository.Verify(readCtx, reading.Snapshot, backupengine.VerifyRequest{Level: model.LevelContentFull, Pace: pace})
		answer <- verified{report, err}
	}()
	var got verified
	select {
	case got = <-answer:
	case <-readCtx.Done():
		select {
		case got = <-answer:
		case <-time.After(abandonGrace):
			abandonedReads.Store(abandonedKey(bs), finished)
			got = verified{err: fmt.Errorf("the repository did not answer after the read was stopped: %w", context.Cause(readCtx))}
		}
	}
	select {
	case r := <-panicked:
		panic(r)
	default:
	}
	report, verr := got.report, got.err
	reading.FinishedAt = p.clock()
	reading.BytesRead, reading.FilesRead = report.BytesVerified, report.FilesVerified
	reading.Outcome, reading.Why = ClassifyRead(report, verr)
	if cause := context.Cause(readCtx); errors.Is(cause, errIdle) && ctx.Err() == nil && reading.Outcome == ReadIncomplete {
		reading.Why = cause.Error()
		reading.Limited = true
	}

	afterRead, cancelRecord := context.WithTimeout(context.WithoutCancel(ctx), afterReadLimit)
	defer cancelRecord()
	recorded := state.SnapshotRead{
		RunID: run.RunID, Outcome: state.SnapshotReadOutcome(reading.Outcome), Level: string(report.Level),
		StartedAt: reading.StartedAt, FinishedAt: reading.FinishedAt,
		BytesRead: reading.BytesRead, FilesRead: reading.FilesRead, Reason: reading.Why,
	}
	if err := p.Catalog.RecordSnapshotRead(afterRead, recorded); err != nil {
		return Reading{}, fmt.Errorf("snapshotretention: recording the read of run %s: %w", run.RunID, err)
	}
	if reading.Outcome == ReadIncomplete {
		summary, err := p.Catalog.SnapshotReadSummary(afterRead, run.RunID)
		if err != nil {
			return Reading{}, fmt.Errorf("snapshotretention: reading the record of reads of run %s: %w", run.RunID, err)
		}
		reading.Attempts = summary.IncompleteSinceGood
	}
	return reading, nil
}

func (p Pruner) gate(ctx context.Context, anchor *state.SnapshotRun, reading Reading) (string, error) {
	if reading.Outcome == "" || anchor == nil {
		return "", ErrReadFirst
	}
	switch reading.Outcome {
	case ReadBad:
		return fmt.Sprintf("the restore point %s was read in full right before the delete and found damage (%s)", anchor.SnapshotID, reading.Why), nil
	case ReadIncomplete:
		return fmt.Sprintf("the restore point %s could not be read in full right before the delete (%s)", anchor.SnapshotID, reading.Why), nil
	}
	news, err := p.badNewsSince(ctx, *anchor, reading.StartID)
	if err != nil {
		return "", err
	}
	if news {
		return fmt.Sprintf("bad news was reported for the restore point %s while it was being read", anchor.SnapshotID), nil
	}
	return "", nil
}

func (p Pruner) ApplyAfterRead(ctx context.Context, now time.Time, bs config.BackupSet, confirmed []Verdict, reading Reading) ([]Verdict, error) {
	return p.apply(ctx, now, bs, confirmed, &reading)
}
