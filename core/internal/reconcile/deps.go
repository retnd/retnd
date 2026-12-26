package reconcile

import (
	"context"
	"fmt"
	"time"

	"github.com/retnd/retnd/core/internal/lifecycle"
	"github.com/retnd/retnd/core/internal/localread"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
	"github.com/retnd/retnd/core/internal/transport"
)

// This file is the seam between reconciliation and everything it needs,
// drawn as narrowly as the work allows.
//
// Journal names the three methods this package actually calls instead of
// taking a *state.Journal, which means there is no way to reach past it
// into migrations or schema, and a test can substitute a fake without
// standing up SQLite. Deps then owns the two conveniences that would
// otherwise be repeated at every call site: resolving a clock that may be
// nil, and assembling the lifecycle.Deps each transition needs out of
// fields this package already holds.

// Journal is the slice of internal/state that reconciliation needs: the
// two methods every lifecycle.Advance call already requires, plus
// ListByBackupSet to enumerate what to reconcile in the first place.
//
// I made this an interface, embedding lifecycle.Journal rather than
// depending on a concrete *state.Journal, for the same reason
// internal/lifecycle.Journal and internal/discovery.Deps.Journal already
// are: a test can substitute a fake without standing up SQLite, and this
// package cannot reach past this surface into migrations or schema
// concerns it does not own.
type Journal interface {
	lifecycle.Journal
	ListByBackupSet(ctx context.Context, set model.BackupSetID) ([]state.Record, error)
}

// Deps is what Reconcile is handed. I mirrored lifecycle.Deps and
// discovery.Deps on purpose: the same field names, the same
// nil-means-time.Now clock convention, and Reconcile forwards this
// straight into lifecycle.Advance through lifecycleDeps below, so a test
// can build one Deps value and reuse it against both this package's
// assertions and any lifecycle-level ones in the same table.
type Deps struct {
	Journal   Journal
	Transport transport.Transport

	// Now is injectable so a test can control both what a reconciled
	// transition's OccurredAt is stamped with and the Deletion.DeletedAt
	// value reconciling to COMPLETE records. Nil means time.Now.
	Now func() time.Time

	Reads *localread.Reader

	FullContent bool

	ScrubInterval time.Duration

	Prior *Confirmation

	settled *localValidity
}

type LocalChecks interface {
	LocalContentCheck(ctx context.Context, artifact model.ArtifactID, path string) (state.LocalContentCheck, bool, error)
	RecordLocalContentCheck(ctx context.Context, check state.LocalContentCheck) error
	MarkLocalContentChanged(ctx context.Context, artifact model.ArtifactID, path string, identity state.FileIdentity, at time.Time) error
}

func (d Deps) checker() localChecker {
	checks, _ := d.Journal.(LocalChecks)
	explain, _ := d.Journal.(state.AbsenceExplainer)
	return localChecker{explain: explain, checks: checks, reads: d.Reads, now: d.now, full: d.FullContent, scrubInterval: d.ScrubInterval, settled: d.settled}
}

func (d Deps) checkLocal(ctx context.Context, rec state.Record) (localValidity, error) {
	local, err := d.checker().check(ctx, rec)
	if err == nil && local.Unreadable {
		return local, fmt.Errorf("the copy could not be read, so it was left as it is and is read again next cycle: %s", local.Reason)
	}
	return local, err
}

func (d Deps) now() time.Time {
	if d.Now == nil {
		return time.Now().UTC()
	}
	return d.Now().UTC()
}

// lifecycleDeps adapts Deps into the lifecycle.Deps shape Advance needs.
// d.Journal satisfies lifecycle.Journal structurally (it is a superset),
// so this is just a field-for-field copy, never a fresh interface value
// wrapping anything.
func (d Deps) lifecycleDeps() lifecycle.Deps {
	return lifecycle.Deps{Journal: d.Journal, Transport: d.Transport, Now: d.Now, Reads: d.Reads}
}
