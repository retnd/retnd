package snapshotretention

import (
	"context"
	"errors"
	"fmt"
	"strings"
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
	Covered    bool
	StartedAt  time.Time
	FinishedAt time.Time
	BytesRead  int64
	FilesRead  int64
	Why        string
	Attempts   int
	StartID    int64
}

var ErrReadFirst = errors.New("snapshotretention: the restore point has to be read before anything is deleted")

const (
	maxFindingsInAReason = 3
	afterReadLimit       = 10 * time.Second
)

func (p Pruner) clock() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

func (p Pruner) cadence() time.Duration {
	if p.Cadence > 0 {
		return p.Cadence
	}
	return config.DefaultScrubCadence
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

type coverage struct {
	covered bool
	goodAt  time.Time
	summary state.SnapshotReadSummary
}

func (p Pruner) coverageOf(ctx context.Context, run state.SnapshotRun) (coverage, error) {
	summary, err := p.Catalog.SnapshotReadSummary(ctx, run.RunID)
	if err != nil {
		return coverage{}, fmt.Errorf("snapshotretention: reading the record of reads of run %s: %w", run.RunID, err)
	}
	out := coverage{summary: summary}
	now := p.clock()
	fresh := func(at time.Time) bool { return !at.After(now) && now.Sub(at) <= p.cadence() }

	if summary.LastGoodAt != nil && summary.LastBadID < summary.LastGoodID && fresh(*summary.LastGoodAt) {
		out.covered, out.goodAt = true, *summary.LastGoodAt
		return out, nil
	}

	achieved := model.VerificationLevel(run.VerificationLevelAchieved).AtLeast(model.LevelContentFull)
	if achieved && run.CompletedAt != nil && fresh(*run.CompletedAt) &&
		(summary.LastBadAt == nil || !summary.LastBadAt.After(*run.CompletedAt)) {
		out.covered, out.goodAt = true, *run.CompletedAt
	}
	return out, nil
}

func (p Pruner) badNewsSince(ctx context.Context, run state.SnapshotRun, afterID int64) (bool, error) {
	summary, err := p.Catalog.SnapshotReadSummary(ctx, run.RunID)
	if err != nil {
		return false, fmt.Errorf("snapshotretention: reading the record of reads of run %s: %w", run.RunID, err)
	}
	return summary.LastBadID > afterID, nil
}

func stamp(t time.Time) string { return t.UTC().Format("2006-01-02 15:04 UTC") }

func (p Pruner) RestorePointRead(ctx context.Context, now time.Time, bs config.BackupSet, verdicts []Verdict) (string, error) {
	run, ok, err := p.restorePointRun(ctx, bs, verdicts)
	if err != nil || !ok {
		return "", err
	}
	cov, err := p.coverageOf(ctx, run)
	if err != nil {
		return "", err
	}
	if cov.covered {
		return fmt.Sprintf(
			"%s is the restore point that stays. It was read in full on %s, within the last %s, with nothing bad reported since, so it is not read again before the first delete.",
			run.SnapshotID, stamp(cov.goodAt), describeCadence(p.cadence())), nil
	}

	var b strings.Builder
	fmt.Fprintf(&b,
		"%s is the restore point that stays, and it is read in full before the first delete: every file in it is read back and checked, paced by the shared read limit. If it cannot be read or is damaged, nothing in this backup set is deleted.",
		run.SnapshotID)
	if bad := cov.summary.LastBadAt; bad != nil && (cov.summary.LastGoodAt == nil || bad.After(*cov.summary.LastGoodAt)) {
		fmt.Fprintf(&b, " The last read of it found damage on %s: %s.", stamp(*bad), cov.summary.LastBadReason)
	}
	switch n := cov.summary.IncompleteSinceGood; {
	case n == 1:
		fmt.Fprintf(&b, " The last attempt to read it did not finish: %s.", cov.summary.LastIncompleteWhy)
	case n > 1:
		fmt.Fprintf(&b, " The last %d attempts to read it did not finish: %s.", n, cov.summary.LastIncompleteWhy)
	}
	return b.String(), nil
}

func describeCadence(d time.Duration) string {
	if days := int(d.Hours() / 24); days == 1 {
		return "day"
	} else if days > 1 {
		return fmt.Sprintf("%d days", days)
	}
	return fmt.Sprintf("%d hour(s)", int(d.Hours()))
}

func (p Pruner) ReadRestorePoint(ctx context.Context, now time.Time, bs config.BackupSet, confirmed []Verdict) (Reading, error) {
	run, ok, err := p.restorePointRun(ctx, bs, confirmed)
	if err != nil || !ok {
		return Reading{}, err
	}
	cov, err := p.coverageOf(ctx, run)
	if err != nil {
		return Reading{}, err
	}
	reading := Reading{Run: run.RunID, Snapshot: backupengine.SnapshotID(run.SnapshotID), StartID: cov.summary.LastID}
	if cov.covered {
		reading.Outcome, reading.Covered = ReadGood, true
		reading.StartedAt, reading.FinishedAt = cov.goodAt, cov.goodAt
		return reading, nil
	}

	readCtx := ctx
	if p.Ceiling != nil {
		var cancel context.CancelFunc
		readCtx, cancel = context.WithTimeout(ctx, p.Ceiling(run))
		defer cancel()
	}

	reading.StartedAt = p.clock()
	report, verr := p.Repository.Verify(readCtx, reading.Snapshot, backupengine.VerifyRequest{Level: model.LevelContentFull, Pace: p.Pace})
	reading.FinishedAt = p.clock()
	reading.BytesRead, reading.FilesRead = report.BytesVerified, report.FilesVerified
	reading.Outcome, reading.Why = ClassifyRead(report, verr)

	afterRead, cancel := context.WithTimeout(context.WithoutCancel(ctx), afterReadLimit)
	defer cancel()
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

func ClassifyRead(report backupengine.VerifyReport, err error) (ReadOutcome, string) {
	switch {
	case err == nil:
		return ReadGood, ""
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded), errors.Is(err, backupengine.ErrReadStopped):
		return ReadIncomplete, err.Error()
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
	case r.Outcome == ReadGood && r.Covered:
		return fmt.Sprintf("%s, the restore point that stays, was read in full on %s with nothing bad reported since, so it was not read again.", r.Snapshot, stamp(r.FinishedAt))
	case r.Outcome == ReadGood:
		return fmt.Sprintf("%s, the restore point that stays, was read in full on %s and read clean.", r.Snapshot, stamp(r.FinishedAt))
	case r.Outcome == ReadBad:
		return fmt.Sprintf("%s, the restore point that stays, was read in full on %s and found damage: %s. Nothing in this backup set was deleted.", r.Snapshot, stamp(r.FinishedAt), r.Why)
	}
	return fmt.Sprintf("%s, the restore point that stays, could not be read in full (%s). Nothing in this backup set was deleted.", r.Snapshot, r.Why)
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
	cov, err := p.coverageOf(ctx, *anchor)
	if err != nil {
		return "", err
	}
	if !cov.covered {
		return "", ErrReadFirst
	}
	return "", nil
}

func (p Pruner) ApplyAfterRead(ctx context.Context, now time.Time, bs config.BackupSet, confirmed []Verdict, reading Reading) ([]Verdict, error) {
	return p.apply(ctx, now, bs, confirmed, &reading)
}
