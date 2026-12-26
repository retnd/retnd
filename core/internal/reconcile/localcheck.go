package reconcile

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/retnd/retnd/core/internal/localread"
	"github.com/retnd/retnd/core/internal/state"
	"github.com/retnd/retnd/core/internal/transport"
)

// This file answers one question, and the shape of the answer is the part
// worth explaining: three verdicts rather than a bool.
//
// "Not valid" has two meanings here that must never be run together. An
// artifact that should have a readable local copy and does not is a
// corruption finding, and it quarantines. An artifact whose durable copy is
// on a storage medium has no local copy to check, which is not a fault and
// is not a verdict about the artifact at all.
//
// A bool cannot hold both, and the price of collapsing them has already
// been paid once. The comment saying a completed move must not read as a
// missing local file sat directly above four lines that read it exactly
// that way, and the first move to complete in production was quarantined as
// lost on the following cycle. The third verdict exists so that mistake
// stops being expressible.

// localVerdict is what checkLocalFinal concluded about an artifact's local
// copy. It has three values rather than a bool because "not valid" has
// two meanings that reconcile must never confuse, and a bool cannot hold
// both.
type localVerdict string

const (
	// localValid: a readable local copy exists and passed every check.
	localValid localVerdict = "valid"

	// localInvalid: the artifact should have a readable local copy and
	// does not, or has one that fails a check. This is the verdict that
	// quarantines.
	localInvalid localVerdict = "invalid"

	// localOnMedium: there is no local copy to check, and that is not a
	// fault. The artifact's durable copy is on a storage medium (an
	// ACTIVE medium placement with no ACTIVE local one), which is what a
	// completed move leaves behind. Reconcile has no way to read a medium
	// and no mandate to: FR-31 makes anything beyond an existence check
	// operator-initiated, and internal/revalidate is what runs that
	// existence check. So this is not a verdict about the artifact at
	// all, and a caller that treats it as localInvalid records a healthy
	// backup as an irrecoverable loss.
	localOnMedium localVerdict = "on-medium"

	localDeletedByRetention localVerdict = "deleted-by-retention"
)

// localValidity is the outcome of checking one artifact's recorded local
// final file against what the journal says it should be. Reason is
// populated whenever Verdict is not localValid: for localInvalid it says
// what failed, for localOnMedium it says where the copy is.
//
// A localValid verdict carries a Reason only when the check found
// something an operator still has to know about, which today means one
// thing: the row's own two size records contradict each other and the file
// settled it (issue #662). A fault nobody is told about is how #662's
// empty record survived four states of a lifecycle, so the sentence
// travels with the verdict rather than being dropped on the floor because
// the answer happened to be "valid".
type localValidity struct {
	Verdict    localVerdict
	Reason     string
	Changed    bool
	Unreadable bool
}

// invalid builds the quarantining verdict.
func invalid(reason string) localValidity {
	return localValidity{Verdict: localInvalid, Reason: reason}
}

func readFailure(reason string, err error) localValidity {
	v := invalid(reason)
	v.Unreadable = !errors.Is(err, fs.ErrNotExist)
	return v
}

// note renders a localValid verdict's Reason as a clause a handler can
// append to its own sentence, or nothing when there is nothing to add.
//
// It is a method rather than four string concatenations in reconcile.go so
// that the four handlers cannot drift on whether a reported record fault
// reaches the operator at all.
func (v localValidity) note() string {
	out := ""
	if v.Reason != "" {
		out = "; " + v.Reason
	}
	if v.Changed {
		out += "; its file changed since the content was last verified, so it is queued for the scrub to read"
	}
	return out
}

// recordFault reports whether v is the localValid verdict issue #663
// cares about: the row's own two size records disagreed and the file,
// not the record, settled it. leftOnMedium also carries a non-empty
// Reason (where the durable copy is) on localOnMedium, which is not a
// fault, so this checks Verdict as well as Reason rather than trusting
// "Reason is non-empty" alone.
func (v localValidity) recordFault() bool {
	return v.Verdict == localValid && v.Reason != ""
}

func checkLocalFinal(ctx context.Context, reads *localread.Reader, rec state.Record) localValidity {
	v, _ := localChecker{reads: reads, now: func() time.Time { return time.Now().UTC() }}.check(ctx, rec)
	return v
}

type localChecker struct {
	checks        LocalChecks
	reads         *localread.Reader
	now           func() time.Time
	full          bool
	op            localread.Op
	scrubInterval time.Duration
	settled       *localValidity
	explain       state.AbsenceExplainer
}

func (c localChecker) retentionDeleted(ctx context.Context, rec state.Record, medium, location string) (localValidity, bool, error) {
	if c.explain == nil {
		return localValidity{}, false, nil
	}
	d, ok, err := c.explain.ExplainAbsence(ctx, rec, medium, location, c.now())
	if err != nil || !ok {
		return localValidity{}, false, err
	}
	return localValidity{Verdict: localDeletedByRetention, Reason: fmt.Sprintf(
		"retention deleted the copy on %s at %s, so there is nothing to check",
		d.Medium, d.RemovedAt.UTC().Format(time.RFC3339))}, true, nil
}

type scrubRecorder interface {
	RecordCopyScrub(ctx context.Context, c state.CopyScrub) error
}

func (c localChecker) countForScrubSchedule(ctx context.Context, rec state.Record, size int64, at time.Time) error {
	scrubs, ok := c.checks.(scrubRecorder)
	placement, local := rec.LocalPlacement()
	if !ok || !local || c.scrubInterval <= 0 {
		return nil
	}
	identity := placement.Identity()
	err := scrubs.RecordCopyScrub(ctx, state.CopyScrub{
		Artifact: rec.Artifact, Medium: placement.Medium, Verdict: state.ScrubPassed, Class: state.VerificationContent,
		At: at, NextDue: at.Add(c.scrubInterval), BytesRead: &size, Expect: &identity,
	})
	if errors.Is(err, state.ErrCopyChanged) || errors.Is(err, state.ErrPlacementRetired) || errors.Is(err, state.ErrPlacementNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("counting the full read of %s for the scrub schedule: %w", rec.Artifact, err)
	}
	return nil
}

func (c localChecker) check(ctx context.Context, rec state.Record) (localValidity, error) {
	if c.settled != nil {
		return *c.settled, nil
	}
	localPath, ok := rec.ReadableLocalPath()
	if !ok {
		if mediums := rec.ActiveMediumPlacements(); len(mediums) > 0 {
			return localValidity{Verdict: localOnMedium, Reason: fmt.Sprintf(
				"no local copy to check: the durable copy is on storage medium %s, which reconciliation does not read (revalidation existence-checks it, FR-31)",
				describeMediumPlacements(mediums))}, nil
		}
		if len(rec.Placements) > 0 {
			if v, ok, err := c.retentionDeleted(ctx, rec, "", ""); err != nil || ok {
				return v, err
			}
			return invalid("no ACTIVE copy of this artifact is recorded anywhere: every placement in the journal is GONE or DELETE_PENDING"), nil
		}
		return invalid("no local final path is recorded in the journal"), nil
	}

	info, err := c.reads.Stat(localPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			if v, ok, err := c.retentionDeleted(ctx, rec, state.MediumLocal, localPath); err != nil || ok {
				return v, err
			}
			return invalid(fmt.Sprintf("local final file %s is missing", localPath)), nil
		}
		return readFailure(fmt.Sprintf("stat %s: %v", localPath, err), err), nil
	}
	if info.IsDir() {
		return invalid(fmt.Sprintf("local final path %s is a directory, not a file", localPath)), nil
	}

	expected, source, contradiction := expectedLocalSize(rec)
	if contradiction != nil {
		return settleRecordContradiction(ctx, c.reads, rec, localPath, info.Size(), contradiction), nil
	}
	if source != "" && info.Size() != expected {
		return invalid(fmt.Sprintf(
			"local final file %s is %d bytes, expected %d (from %s)", localPath, info.Size(), expected, source)), nil
	}

	if rec.LocalHashAlg == "" {
		return localValidity{Verdict: localValid}, nil
	}
	if !strings.EqualFold(rec.LocalHashAlg, string(transport.SHA256)) {
		return invalid(fmt.Sprintf("cannot verify local identity: unsupported recorded hash algorithm %q", rec.LocalHashAlg)), nil
	}
	if c.checks == nil {
		return c.hashAgainstRecord(ctx, rec, localPath), nil
	}

	current := state.IdentityOf(info)
	row, found, err := c.checks.LocalContentCheck(ctx, rec.Artifact, localPath)
	if err != nil {
		return localValidity{}, fmt.Errorf("reading the identity recorded for %s: %w", localPath, err)
	}
	at := c.now()

	switch {
	case c.full:
		verdict := c.hashAgainstRecord(ctx, rec, localPath)
		if verdict.Verdict != localValid {
			return verdict, nil
		}
		err = c.checks.RecordLocalContentCheck(ctx, state.LocalContentCheck{
			Artifact: rec.Artifact, Path: localPath, Identity: current,
			HashAlg: rec.LocalHashAlg, Hash: rec.LocalHash, ContentVerifiedAt: at, Generation: row.Generation,
		})
		if err != nil && !errors.Is(err, state.ErrLocalCheckSuperseded) {
			return localValidity{}, fmt.Errorf("recording the content check of %s: %w", localPath, err)
		}
		if err := c.countForScrubSchedule(ctx, rec, info.Size(), at); err != nil {
			return localValidity{}, err
		}
		return verdict, nil

	case !found:
		baseline := state.LocalContentCheck{
			Artifact: rec.Artifact, Path: localPath, Identity: current, HashAlg: rec.LocalHashAlg, Hash: rec.LocalHash,
		}
		if err := c.checks.RecordLocalContentCheck(ctx, baseline); err != nil && !errors.Is(err, state.ErrLocalCheckSuperseded) {
			return localValidity{}, fmt.Errorf("recording the baseline of %s: %w", localPath, err)
		}
		return localValidity{Verdict: localValid}, nil

	case row.Identity.Same(current) && strings.EqualFold(row.Hash, rec.LocalHash) && strings.EqualFold(row.HashAlg, rec.LocalHashAlg):
		return localValidity{Verdict: localValid, Changed: row.ChangedAt != nil}, nil

	default:
		if err := c.checks.MarkLocalContentChanged(ctx, rec.Artifact, localPath, current, at); err != nil {
			return localValidity{}, fmt.Errorf("queueing %s for a content check: %w", localPath, err)
		}
		return localValidity{Verdict: localValid, Changed: true}, nil
	}
}

func (c localChecker) hashAgainstRecord(ctx context.Context, rec state.Record, localPath string) localValidity {
	op := c.op
	if op == "" {
		op = localread.OpReconcile
	}
	sum, _, err := c.reads.SHA256(ctx, op, localPath)
	if err != nil {
		return readFailure(fmt.Sprintf("hashing %s: %v", localPath, err), err)
	}
	if !strings.EqualFold(sum, rec.LocalHash) {
		return invalid(fmt.Sprintf(
			"local final file %s hash %s does not match the %s hash recorded at verification, %s",
			localPath, sum, rec.LocalHashAlg, rec.LocalHash))
	}
	return localValidity{Verdict: localValid}
}

// settleRecordContradiction answers a row whose own two independent size
// records contradict each other, by reading the file instead of condemning
// it (issue #662, defect 2), and then still runs FR-17's content check
// against that same file rather than stopping at the size question
// (issue #663, defect 2).
//
// # Why this is not a verdict about the artifact
//
// "recorded remote size 294 disagrees with recorded transfer size 0" was
// the sentence a live deployment quarantined an intact 294-byte backup on.
// Both of its operands are journal fields. A disagreement between two
// records is a fault in the RECORDS; which of them is wrong is a question
// only the bytes can answer, and the file has already been stat'ed by the
// time this runs.
//
// # Which records the file is compared against, and why those
//
// The remote identity, captured at discovery from the remote object's own
// stat: rec.Remote.Size for the size question, rec.Remote.Hash for the
// content question. Both are operands #662's own fault could not have
// produced: that row recorded 0 bytes transferred AND the sha256 of the
// empty string, one answer from one empty read of one file, so the
// transfer size and the recorded local hash are that same answer twice and
// neither can be used to check the other's story. That is why the
// recorded local hash (rec.LocalHash) is never consulted below, on either
// branch: half of a self-contradictory record is not evidence.
//
// rec.Remote.Size is corrected here from an earlier, broader claim this
// comment used to make about it: that discovery-time remote size can
// never come from a local observation. It can. internal/lifecycle
// commit.go writes a recovery manifest's SizeBytes from a local
// measurement of the final file, and a `catalog rebuild` over that
// manifest copies it straight into a fresh row's RemoteIdentity.Size —
// so a size contradiction is not immune to the exact class of bug this
// function exists to answer. It remains the right operand for the size
// question asked here because the path that could poison it (rebuild
// over a #662 sidecar, then a later re-fetch that adds a Transfer record)
// is narrow and does not touch rec.Remote.Hash at all: catalog rebuild
// sets only Size and ModTime, never Hash or HashAlg. That makes
// rec.Remote.Hash the one operand in this row provably never written by
// any local read-back, and is why it, not a re-derivation of size
// agreement, is what the content question below is checked against.
//
// # What happens when there is nothing to check content against
//
// Not every backend reports a hash at discovery (a hardened, shell-less
// SFTP account is the documented case, internal/discovery/discovery.go's
// captureRemoteIdentity), and this build can only compute what
// internal/transport.SHA256 names. Either gap means the content question
// has no answer, and the row stays valid on the size agreement alone —
// but the Reason says so. A content check that silently degrades to no
// content check is the whole subject of this defect: the degradation has
// to be in the sentence an operator reads, not only in the code path that
// produced it.
//
// A file whose size matches neither record IS refused, and the refusal
// names the digest this function measured. A reason built only out of
// record fields cannot tell an operator whether the file was inspected or
// only the bookkeeping was, and in the field it was only the bookkeeping.
func settleRecordContradiction(ctx context.Context, reads *localread.Reader, rec state.Record, localPath string, onDisk int64, contradiction error) localValidity {
	if rec.Remote.Size == nil {
		// Unreachable through expectedLocalSize, which only contradicts
		// itself when both sizes are recorded. Stated rather than assumed,
		// because a nil dereference here would be a panic inside a
		// reconciliation pass.
		return invalid(contradiction.Error())
	}
	remote := *rec.Remote.Size

	if onDisk != remote {
		sum, _, err := reads.SHA256(ctx, localread.OpReconcile, localPath)
		if err != nil {
			return readFailure(fmt.Sprintf(
				"this artifact's own records contradict each other (%v) and hashing %s to settle it failed: %v",
				contradiction, localPath, err), err)
		}
		return invalid(fmt.Sprintf(
			"local final file %s is %d bytes and hashes to %s, which is not the %d bytes the remote object was recorded as at discovery; "+
				"this artifact's own records also contradict each other (%v), so the copy was checked against the remote identity, "+
				"the one figure the local read-back could not have written",
			localPath, onDisk, sum, remote, contradiction))
	}

	settled := fmt.Sprintf(
		"this artifact's journal row needs repair (%v)", contradiction)
	sizeCheck := fmt.Sprintf(
		"the durable local copy agrees with the remote identity's recorded size (%s is %d bytes)", localPath, onDisk)
	degradedNote := "the recorded local hash was not used, because it was recorded from the same read of the same copy as the contradicted byte count"

	if rec.Remote.Hash == "" {
		return localValidity{Verdict: localValid, Reason: fmt.Sprintf(
			"%s; %s. No remote digest was recorded at discovery, so this copy is size-checked only and has not been content-verified; %s",
			settled, sizeCheck, degradedNote)}
	}
	if !strings.EqualFold(rec.Remote.HashAlg, string(transport.SHA256)) {
		return localValidity{Verdict: localValid, Reason: fmt.Sprintf(
			"%s; %s. The digest recorded for the remote object at discovery is %q, which this build cannot compute, "+
				"so this copy is size-checked only and has not been content-verified; %s",
			settled, sizeCheck, rec.Remote.HashAlg, degradedNote)}
	}

	sum, _, err := reads.SHA256(ctx, localread.OpReconcile, localPath)
	if err != nil {
		return localValidity{Verdict: localValid, Reason: fmt.Sprintf(
			"%s; %s, but hashing it to check content against the remote digest failed (%v), so this copy is size-checked only and has not been "+
				"content-verified; %s",
			settled, sizeCheck, err, degradedNote)}
	}
	if !strings.EqualFold(sum, rec.Remote.Hash) {
		return invalid(fmt.Sprintf(
			"local final file %s is %d bytes, the size the remote object was recorded as at discovery, but its content hashes to %s, "+
				"which is not the %s digest recorded for that remote object at discovery, %s; this artifact's own records also contradict "+
				"each other (%v), so the copy was checked against the remote identity, the one operand the local read-back could not have written",
			localPath, onDisk, sum, rec.Remote.HashAlg, rec.Remote.Hash, contradiction))
	}

	return localValidity{Verdict: localValid, Reason: fmt.Sprintf(
		"%s, and the durable local copy was checked against the remote identity instead: %s, and its content hashes to %s, the %s digest "+
			"recorded for that remote object at discovery, so this copy is content-verified against the one operand the local read-back could "+
			"not have written; %s",
		settled, sizeCheck, sum, rec.Remote.HashAlg, degradedNote)}
}

// describeMediumPlacements names each medium copy and the verification
// class it has achieved, for the one reason an operator reads when
// reconciliation leaves a moved artifact alone. The class is there
// because "on cold_offsite, unverified" and "on cold_offsite, content
// verified" are different facts about how safe that artifact is, and the
// reason is the only place this package says either.
func describeMediumPlacements(ps []state.Placement) string {
	parts := make([]string, 0, len(ps))
	for _, p := range ps {
		class := p.VerificationClass
		if class == "" {
			class = "unverified"
		}
		parts = append(parts, fmt.Sprintf("%q (%s)", p.Medium, class))
	}
	return strings.Join(parts, ", ")
}

// expectedLocalSize picks the size the local final file must have from
// whichever of the journal's two independent size records is present, and
// reports the two disagreeing with each other rather than silently
// preferring one. source is "" only when neither is recorded at all, in
// which case there is nothing to compare a file size against and
// checkLocalFinal skips that part of the check; the hash check, when a
// hash was recorded, still applies regardless.
//
// The returned error is a fault in the ROW, not a verdict about the file,
// and issue #662 is what the difference cost. checkLocalFinal used to turn
// it straight into invalid(), which quarantines, so an intact 294-byte
// backup was condemned on two numbers disagreeing with each other while
// the file itself, already stat'ed, was never asked.
// settleRecordContradiction is what answers it now.
func expectedLocalSize(rec state.Record) (size int64, source string, err error) {
	haveRemote := rec.Remote.Size != nil
	haveTransfer := rec.Transfer != nil

	switch {
	case haveRemote && haveTransfer:
		if *rec.Remote.Size != rec.Transfer.BytesTransferred {
			return 0, "", fmt.Errorf(
				"recorded remote size %d disagrees with recorded transfer size %d", *rec.Remote.Size, rec.Transfer.BytesTransferred)
		}
		return *rec.Remote.Size, "recorded remote size", nil
	case haveRemote:
		return *rec.Remote.Size, "recorded remote size", nil
	case haveTransfer:
		return rec.Transfer.BytesTransferred, "recorded transfer size", nil
	default:
		return 0, "", nil
	}
}
