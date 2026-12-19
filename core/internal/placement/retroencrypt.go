package placement

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/retnd/retnd/core/internal/artifactstore"
	"github.com/retnd/retnd/core/internal/copycrypt"
	"github.com/retnd/retnd/core/internal/keycustody"
	"github.com/retnd/retnd/core/internal/state"
	"github.com/retnd/retnd/core/internal/transport"
)

// This file is the operator's way out of a refusal EPIC N left standing
// (#1291, follow-up to #967): a plaintext copy that already sits on a medium,
// under a backup set whose retained-copy encryption is now "required", may not
// hop medium to medium (the hop would stage and upload it in the clear), and
// nothing encrypted existing copies. EncryptExisting does, when an operator
// asks it to and not otherwise.
//
// # It is an ordinary move with one extra fact
//
// There is no second state machine here. The encrypted copy is made by the
// same journaled move every other copy is made by, from the medium the
// plaintext copy is on to a destination medium the operator names, and the
// whole safety argument is the one phases.go already makes: the source is
// retired only after the destination has been decrypt-verified against the
// artifact's recorded plaintext digest and recorded, in one write, with its
// per-copy encryption record. Until then the plaintext object and its ACTIVE
// placement are untouched, a crash at any phase boundary resumes from the
// journal (core/tests/movecrash has a cell for each), and a copy that fails
// verification is discarded, never catalogued.
//
// The one extra fact is the opt-in, state.RecordEncryptExisting: a row bound
// to the move's id. copyMediumToMedium consults it, and without it the
// refusal that was there stays exactly as it was, now naming this verb. The
// retention cycle never writes one, so a policy change cannot turn into a
// rewrite, and because the row names a move and not an artifact, a later
// move of the same artifact to the same medium finds none.
//
// # Why a different medium
//
// The journal holds one placement per artifact per medium, and the object key
// on a medium is a function of the artifact, so an encrypted sibling cannot
// sit beside its plaintext source on the same medium: the placement row would
// be overwritten and the plaintext object left behind with nothing recording
// it, or the key would be overwritten and the only good copy lost. The
// destination therefore has to be another medium, and "encrypt in place" is
// not offered. See Plan.DestinationMedium.
//
// # What the plaintext is read through
//
// The plaintext object is streamed from its medium straight into the
// encrypting pass (copycrypt.EncryptToStaging checks it against the recorded
// digest as it goes), so plaintext is never written to local disk and no
// buffer holds the artifact. The only local file is the ciphertext in the
// staging directory, which the move engine already sweeps.
//
// # Cancel
//
// A cancelled context ends a run in one of two documented states. Before
// VERIFIED the move is abandoned: the destination object and the staging area
// are discarded and the plaintext copy is exactly as it was. From VERIFIED on
// the encrypted copy is already a catalogued, verified copy, and discarding
// verified data to tidy up is the thing phases.go refuses to do, so the move
// is left where it is and the next run (or the next ordinary cycle, which
// needs no opt-in to finish a move that is past VERIFIED) retires the
// plaintext. The terminal's interrupt and the browser's cancel both end in a
// cancelled context handed to EncryptExisting, which is why they leave the
// same state.
//
// # Re-encrypting an encrypted copy (#1317, EPIC T)
//
// The source may also be an ENCRYPTED copy whose suite or key is not the
// active one, when the plan says Reencrypt. Nothing about the move changes:
// same journal, same opt-in row (the 0019 table, reused as it is), same
// destination rule, same decrypt-verify against the artifact's recorded
// plaintext digest before the source is retired. The only difference is the
// bytes the encrypting pass reads: the ciphertext object is streamed from its
// medium through the old suite's Open, under the key its own record names,
// straight into the active suite's Seal (withEncryptionSource). The plaintext
// exists only in the two passes' buffers; it is never written to local disk,
// and the only local file is the new ciphertext in the staging directory.
//
// A superseded key still opens its copies, so a copy under one is
// re-encrypted. A key that cannot be resolved at all is a refusal before
// anything is planned, ErrReencryptSourceKeyUnavailable, and the copy is left
// as it is and named. A copy already under the active suite and key is
// ErrReencryptAlreadyCurrent. The same medium is refused for the reason above,
// ErrEncryptExistingSameMedium, and the refusal says what to do instead.

// The refusals. Each is a distinct error so the dry run can say which one
// applies to which copy and a caller can ask errors.Is. None of them is
// returned after anything has been written, and none touches a plaintext copy.
var (
	// ErrEncryptExistingNotRequired: the backup set does not require
	// retained-copy encryption, so there is nothing to bring a copy into line
	// with. Turn the policy on first.
	ErrEncryptExistingNotRequired = errors.New("placement: the backup set does not require retained-copy encryption")

	// ErrEncryptExistingAlreadyEncrypted: the copy is already ciphertext.
	ErrEncryptExistingAlreadyEncrypted = errors.New("placement: the copy is already encrypted")

	// ErrEncryptExistingNoPlaintextCopy: the artifact has no ACTIVE copy on a
	// medium. A copy on local disk is plaintext by design, and a hop from it
	// to a medium already encrypts.
	ErrEncryptExistingNoPlaintextCopy = errors.New("placement: the artifact has no ACTIVE copy on a medium to encrypt")

	// ErrEncryptExistingNoKey: no key is available to encrypt to. It also
	// wraps ErrClassUnavailable, the class every key problem already is.
	ErrEncryptExistingNoKey = errors.New("placement: no key is available to encrypt the copy under")

	// ErrEncryptExistingDestinationClass: the destination cannot prove an
	// encrypted copy decrypts (only a content-class verification can), or is
	// local disk, which is plaintext by design.
	ErrEncryptExistingDestinationClass = errors.New("placement: the destination cannot prove an encrypted copy decrypts")

	// ErrEncryptExistingNoRoom: the staging area on the backup set's own disk
	// cannot hold the ciphertext.
	ErrEncryptExistingNoRoom = errors.New("placement: no room to stage the ciphertext")

	// ErrEncryptExistingSourceUnreadable: the plaintext copy cannot be read
	// right now (an archive class with no restore in effect, say). It also
	// wraps the class error the reading check returned.
	ErrEncryptExistingSourceUnreadable = errors.New("placement: the plaintext copy cannot be read")

	// ErrEncryptExistingSameMedium: the destination is the medium the copy is
	// already on. The journal holds one placement per artifact per medium and
	// the object key is derived from the artifact, so the new copy would
	// overwrite the only good one. The refusal names the alternatives.
	ErrEncryptExistingSameMedium = errors.New("placement: the destination is the medium the copy is already on")

	// ErrReencryptAlreadyCurrent: the encrypted copy is already under the
	// active suite and the active key, so there is nothing to rewrite (#1317).
	ErrReencryptAlreadyCurrent = errors.New("placement: the copy is already under the active suite and key")

	// ErrReencryptSourceKeyUnavailable: the key the encrypted copy was written
	// under cannot be resolved, so the copy cannot be opened to be rewritten.
	// The copy is left exactly as it is. It also wraps ErrClassUnavailable,
	// the class every key problem already is (#1317).
	ErrReencryptSourceKeyUnavailable = errors.New("placement: the key the copy was written under cannot be resolved")

	// ErrReencryptLocalCopyGone: a --from-local run resumed a move that had
	// uploaded nothing, and the artifact's local copy is gone (#1545).
	ErrReencryptLocalCopyGone = errors.New("placement: the local copy this re-encryption was to be written from is gone")

	ErrReencryptTierStillSelects = errors.New("placement: a retention tier still selects the copy on its medium")
)

// consentJournal is the slice of the journal the opt-in lives in. *state.Journal
// satisfies it; a journal that does not has no way to record an opt-in, so
// nothing is encrypted in place of an existing copy against it. It is a type
// the engine needs by contract (Journal is the narrow MoveJournal and a crash
// harness decorates it), not a wrapper.
type consentJournal interface {
	RecordEncryptExisting(ctx context.Context, moveID int64, at time.Time) error
	EncryptExistingConsented(ctx context.Context, moveID int64) (bool, error)
}

// retroConsented reports whether an operator opted this move in. A journal
// that cannot say has no opted-in moves.
func (e *Engine) retroConsented(ctx context.Context, mv state.Move) (bool, error) {
	j, ok := e.Journal.(consentJournal)
	if !ok {
		return false, nil
	}
	return j.EncryptExistingConsented(ctx, mv.ID)
}

// CheckEncryptExisting answers whether p could be run, in the order a run
// would find out, and returns one of the named refusals (or ErrNotEligible,
// which eligibleSource wraps for the move engine's own reasons) when it
// cannot. It writes nothing and reads no object, which is what lets the
// dry run share it with the run: the two cannot disagree about a copy.
func (e *Engine) CheckEncryptExisting(ctx context.Context, p Plan) error {
	rec, err := e.Journal.Get(ctx, p.Artifact)
	if err != nil {
		return err
	}
	on, err := e.encryptedSet(p.Artifact.Set)
	if err != nil {
		return err
	}
	if !on {
		return fmt.Errorf("%w: %s does not require it, so turn the policy on first", ErrEncryptExistingNotRequired, p.Artifact.Set)
	}
	key, err := e.activeKey(ctx, p.Artifact)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrEncryptExistingNoKey, err)
	}

	if p.FromLocal && !p.Reencrypt {
		return fmt.Errorf("%w: %s: writing the new copy from the local copy is a mode of re-encryption, and this plan did not ask to re-encrypt",
			ErrNotEligible, p.Artifact)
	}

	var src state.Placement
	var found bool
	for _, pl := range rec.Placements {
		if pl.Status == state.PlacementActive && pl.Medium != state.MediumLocal {
			src, found = pl, true
			break
		}
	}
	if !found {
		return fmt.Errorf("%w: %s has no ACTIVE copy on a medium (a copy on local disk is plaintext by design, and a hop from it to a medium already encrypts)",
			ErrEncryptExistingNoPlaintextCopy, p.Artifact)
	}
	enc, encrypted, err := e.encryptionOf(ctx, p.Artifact, src.Medium)
	if err != nil {
		return err
	}
	local, hasLocal := activeLocal(rec)
	fromLocal := p.FromLocal && encrypted && hasLocal
	if encrypted {
		if err := e.checkReencryptSource(ctx, p, src, enc, key, fromLocal); err != nil {
			return err
		}
	}

	if p.DestinationMedium == src.Medium {
		return fmt.Errorf("%w: the copy of %s is on %q already, and the journal holds one copy per medium with an object key derived from the artifact, so a new copy there would overwrite the only good one; name a second medium, or, where a plaintext local copy still exists, let the ordinary move write a fresh copy from it (that needs no verb)",
			ErrEncryptExistingSameMedium, p.Artifact, src.Medium)
	}
	if p.DestinationMedium == state.MediumLocal {
		return fmt.Errorf("%w: local disk is plaintext by design, so an encrypted copy has to go to a medium", ErrEncryptExistingDestinationClass)
	}
	dest, class, err := e.resolve(p.DestinationMedium)
	if err != nil {
		return err
	}
	if class != Content {
		return fmt.Errorf("%w: %q verifies at %s, and nothing weaker than a completed decrypt-verify may stand in for content", ErrEncryptExistingDestinationClass, dest.ID, class)
	}

	// The move engine's own eligibility: COMPLETE, one ACTIVE copy, a recorded
	// SHA-256, a destination that is not the source's medium, somewhere to stage.
	if _, err := e.eligibleSource(rec, p.DestinationMedium, fromLocal); err != nil {
		return err
	}

	remedy := fmt.Sprintf("point that tier at %q first (retnd settings patch --tier-medium NAME=%s, or retnd backup-set retention for a set with its own chain), then run this again",
		p.DestinationMedium, p.DestinationMedium)
	if e.Tiers == nil {
		return fmt.Errorf("%w: no retention-tier guard is configured, so nothing can show that no tier still wants the copy of %s on %q, and its delete would be refused after the new copy was written; %s",
			ErrReencryptTierStillSelects, p.Artifact, src.Medium, remedy)
	}
	selected, why, err := e.Tiers.SourceStillSelected(ctx, rec, src.Medium)
	if err != nil {
		return fmt.Errorf("%w: asking whether a retention tier still selects the copy of %s on %q failed (%v), and its delete would be refused after the new copy was written; %s",
			ErrReencryptTierStillSelects, p.Artifact, src.Medium, err, remedy)
	}
	if selected && encrypted {
		return fmt.Errorf("%w: a retention tier still selects the copy of %s on %q (%s), so a run would write and verify the new copy and then be refused the old copy's delete, and key %s would count no ACTIVE copy while that tier still reads under it; %s",
			ErrReencryptTierStillSelects, p.Artifact, src.Medium, why, enc.KeyID, remedy)
	}
	if selected {
		return fmt.Errorf("%w: a retention tier still selects the plaintext copy of %s on %q (%s), so a run would write and verify the encrypted copy and then be refused the plaintext copy's delete, leaving it on %q in the clear; %s",
			ErrReencryptTierStillSelects, p.Artifact, src.Medium, why, src.Medium, remedy)
	}

	// What is read: the old remote copy, or (#1545) the local copy.
	read := src
	if fromLocal {
		read = local
		if !strings.EqualFold(local.HashAlg, string(transport.SHA256)) || local.Hash == "" {
			return fmt.Errorf("%w: the local copy of %s records no %s digest, so what is read from it could not be checked",
				ErrEncryptExistingSourceUnreadable, p.Artifact, transport.SHA256)
		}
		if e.Local == nil {
			return fmt.Errorf("%w: no local store is configured", ErrEncryptExistingSourceUnreadable)
		}
		if _, err := e.Local.Stat(ctx, local.Location); err != nil {
			return fmt.Errorf("%w: the local copy of %s cannot be read: %w", ErrEncryptExistingSourceUnreadable, p.Artifact, err)
		}
	} else {
		source, _, err := e.resolve(src.Medium)
		if err != nil {
			return err
		}
		if err := e.sourceCanBeStaged(ctx, source, src); err != nil {
			return fmt.Errorf("%w: %w", ErrEncryptExistingSourceUnreadable, err)
		}
	}
	staged, err := e.stagingPath(p.Artifact)
	if err != nil {
		return err
	}
	if err := e.roomToStage(staged, read); err != nil {
		return fmt.Errorf("%w: %w", ErrEncryptExistingNoRoom, err)
	}
	return nil
}

// checkReencryptSource is CheckEncryptExisting's part for an encrypted source:
// it is refused unless the plan asked for a re-encryption, unless the copy is
// under something other than the active suite and key, and unless the copy
// can be opened (its suite is one this build reads and its key resolves). It
// reads no object: resolving the key is a callback that returns at once.
//
// With fromLocal (#1545) nothing is read from the old copy, so whether its
// suite is readable and its key resolves is beside the point, and a key that
// is lost or withdrawn is no obstacle.
func (e *Engine) checkReencryptSource(ctx context.Context, p Plan, src state.Placement, enc state.PlacementEncryption, active keycustody.KeyRecord, fromLocal bool) error {
	if !p.Reencrypt {
		return fmt.Errorf("%w: the copy of %s on %q is ciphertext already", ErrEncryptExistingAlreadyEncrypted, p.Artifact, src.Medium)
	}
	if enc.FormatID == keySuite(active) && enc.KeyID == active.ID {
		return fmt.Errorf("%w: the copy of %s on %q is under suite %s and key %s, which are the active ones",
			ErrReencryptAlreadyCurrent, p.Artifact, src.Medium, enc.FormatID, enc.KeyID)
	}
	if fromLocal {
		return nil
	}
	if _, ok := copycrypt.Lookup(enc.FormatID); !ok {
		return fmt.Errorf("%w: the copy of %s on %q records suite %q, which this build cannot read, so it is left as it is",
			ErrEncryptExistingSourceUnreadable, p.Artifact, src.Medium, enc.FormatID)
	}
	if err := e.Keys.WithKey(ctx, enc.KeyID, func([]byte) error { return nil }); err != nil {
		return fmt.Errorf("%w: %w: the copy of %s on %q was written under key %s, which does not resolve (%v), so it is left as it is",
			ErrReencryptSourceKeyUnavailable, ErrClassUnavailable, p.Artifact, src.Medium, enc.KeyID, err)
	}
	return nil
}

// EncryptExisting is the operator's entry point: for each plan, encrypt the
// plaintext copy that already sits on a medium onto plan.DestinationMedium,
// retiring the plaintext copy only after the encrypted one has been
// decrypt-verified. It is not part of RunCycle and nothing calls it on a
// schedule.
//
// It first resumes moves an earlier run left in flight (those with a recorded
// opt-in, and a move planned for one of these plans but never opted in, which
// is what a crash between the plan and the opt-in write leaves), then plans
// and runs the rest. A plan that cannot be run is reported as refused with its
// reason and plans nothing. The per-run bound is MaxMovesPerCycle, as for a
// cycle; refusals do not spend it. Moves run one at a time, so memory is the
// encrypting pass's fixed buffers and nothing more.
func (e *Engine) EncryptExisting(ctx context.Context, plans []Plan) (CycleReport, error) {
	ctx, end := keycustody.WithResolutionSession(ctx)
	defer end()
	var report CycleReport
	if e.Journal == nil {
		return report, fmt.Errorf("placement: the move engine needs a journal")
	}
	consents, ok := e.Journal.(consentJournal)
	if !ok {
		return report, fmt.Errorf("placement: this journal cannot record an opt-in, so nothing can be encrypted in place of an existing copy")
	}
	if e.MaxMovesPerCycle <= 0 {
		return report, nil
	}

	live, err := e.Journal.ListMoves(ctx, NonTerminalPhaseStrings()...)
	if err != nil {
		return report, err
	}
	wanted := make(map[string]Plan, len(plans))
	for _, p := range plans {
		wanted[p.Artifact.String()] = p
	}

	budget := e.MaxMovesPerCycle
	handled := map[string]bool{}
	for _, mv := range live {
		if ctx.Err() != nil {
			return report, nil
		}
		consented, err := consents.EncryptExistingConsented(ctx, mv.ID)
		if err != nil {
			return report, err
		}
		if !consented {
			adopt, err := e.adoptable(ctx, mv, wanted)
			if err != nil {
				return report, err
			}
			if !adopt {
				continue
			}
		}
		if budget == 0 {
			break
		}
		if !consented {
			if err := consents.RecordEncryptExisting(ctx, mv.ID, e.now()); err != nil {
				return report, err
			}
		}
		budget--
		report.Resumed++
		handled[mv.Artifact.String()] = true
		if out, gone, err := e.abandonIfLocalCopyGone(ctx, mv, wanted); err != nil {
			return report, err
		} else if gone {
			report.record(out)
			continue
		}
		report.record(e.advanceEncryptExisting(ctx, mv, true))
	}

	for _, p := range plans {
		if ctx.Err() != nil {
			break
		}
		if handled[p.Artifact.String()] {
			continue
		}
		if budget == 0 {
			break
		}
		if err := e.CheckEncryptExisting(ctx, p); err != nil {
			report.Refused++
			report.Outcomes = append(report.Outcomes, Outcome{Artifact: p.Artifact, Refused: err.Error(), Err: err})
			continue
		}
		mv, err := e.plan(ctx, p)
		if err != nil {
			report.Refused++
			report.Outcomes = append(report.Outcomes, Outcome{Artifact: p.Artifact, Refused: err.Error(), Err: err})
			continue
		}
		budget--
		report.Planned++
		if err := consents.RecordEncryptExisting(ctx, mv.ID, e.now()); err != nil {
			// Planned and not opted in: nothing has been copied, and the next
			// run for this artifact and destination adopts it.
			report.Refused++
			report.Outcomes = append(report.Outcomes, Outcome{Artifact: p.Artifact, MoveID: mv.ID, Phase: Planned, Refused: err.Error(), Err: err})
			continue
		}
		report.record(e.advanceEncryptExisting(ctx, mv, false))
	}
	return report, nil
}

// adoptable reports whether a live move nobody opted in to is the one an
// explicit run was asked for: the same artifact and destination, from a
// plaintext medium copy (or, for a plan that asked to re-encrypt, an encrypted
// one), before anything was copied.
func (e *Engine) adoptable(ctx context.Context, mv state.Move, wanted map[string]Plan) (bool, error) {
	p, ok := wanted[mv.Artifact.String()]
	if !ok || p.DestinationMedium != mv.DestinationMedium || mv.SourceMedium == state.MediumLocal {
		return false, nil
	}
	if ph := Phase(mv.Phase); ph != Planned && ph != Copying {
		return false, nil
	}
	encrypted, err := e.sourceIsEncrypted(ctx, mv.Artifact, mv.SourceMedium)
	if err != nil {
		return false, err
	}
	return !encrypted || p.Reencrypt, nil
}

// advanceEncryptExisting drives one move and, if the run was cancelled,
// brings it to one of the two documented end states. The cleanup runs on a
// context that outlives the cancel, because a cancel that could not clean up
// after itself would leave exactly the half-finished state it was asked to
// avoid.
func (e *Engine) advanceEncryptExisting(ctx context.Context, mv state.Move, resumed bool) Outcome {
	out := e.advance(ctx, mv, resumed)
	if out.Phase == Abandoned && out.Err == nil && out.Refused == localCopyGoneWhy {
		// Abandoned in the copy phase (#1545): the same named refusal as the
		// resume check, so the run report and the CLI say local_copy_gone.
		out.Err = fmt.Errorf("%w: %s", ErrReencryptLocalCopyGone, mv.Artifact)
	}
	if ctx.Err() == nil {
		return out
	}
	cleanup := context.WithoutCancel(ctx)
	live, err := e.Journal.ListMoves(cleanup, NonTerminalPhaseStrings()...)
	if err != nil {
		out.Err, out.Refused = err, err.Error()
		return out
	}
	for _, cur := range live {
		if cur.ID != mv.ID {
			continue
		}
		switch Phase(cur.Phase) {
		case Planned, Copying, Copied, Verifying:
			next, err := e.abandon(cleanup, cur, "cancelled before the encrypted copy was verified; the copy it was made from was not touched")
			if err != nil {
				out.Err, out.Refused = err, err.Error()
				return out
			}
			out.Phase, out.Err, out.Refused = Phase(next.Phase), nil, next.Error
		default:
			out.Phase = Phase(cur.Phase)
			out.Refused = "cancelled after the encrypted copy was verified; the next run, or the next ordinary cycle, finishes retiring the copy it was made from"
		}
		return out
	}
	return out
}

// withEncryptionSource hands fn the plaintext an encrypting pass reads, and
// closes what it opened when fn returns. For a plaintext source that is the
// local artifact (a local-to-medium copy) or the plaintext object on its
// medium (#1291). For an encrypted source (#1317) it is the ciphertext object
// streamed through the suite its own record names, opened under the key its
// own record names, never the active ones: the plaintext lives in the two
// passes' buffers and is never written to local disk.
//
// The key is resolved BEFORE the object is opened, inside custody's callback,
// so a key that cannot be had costs no read, and fn runs inside the same
// callback because custody's secret does not outlive it.
func (e *Engine) withEncryptionSource(ctx context.Context, mv state.Move, src state.Placement, fn func(plaintext io.Reader) error) error {
	enc, encrypted := state.PlacementEncryption{}, false
	if src.Medium != state.MediumLocal {
		var err error
		if enc, encrypted, err = e.encryptionOf(ctx, mv.Artifact, src.Medium); err != nil {
			return err
		}
	}
	if !encrypted {
		rc, err := e.openEncryptionSource(ctx, src)
		if err != nil {
			return err
		}
		defer rc.Close()
		return fn(rc)
	}

	suite, ok := copycrypt.Lookup(enc.FormatID)
	if !ok {
		return fmt.Errorf("%w: %w: the copy of %s on %q records suite %q, which this build cannot read",
			ErrClassUnavailable, ErrEncryptExistingSourceUnreadable, mv.Artifact, src.Medium, enc.FormatID)
	}
	if e.Keys == nil {
		return fmt.Errorf("%w: %w: no key custody is configured to open the copy of %s on %q",
			ErrClassUnavailable, ErrReencryptSourceKeyUnavailable, mv.Artifact, src.Medium)
	}
	if e.Store == nil {
		return fmt.Errorf("no medium store is configured")
	}
	medium, _, err := e.resolve(src.Medium)
	if err != nil {
		return err
	}
	if err := e.sourceCanBeStaged(ctx, medium, src); err != nil {
		return err
	}

	var (
		resolved bool
		in       notingReader // the ciphertext as it comes off the medium
		out      notingReader // the plaintext as the old suite releases it
	)
	err = e.Keys.WithKey(ctx, enc.KeyID, func(secret []byte) error {
		resolved = true
		rc, err := e.Store.OpenObject(ctx, medium, src.Location)
		if err != nil {
			return readFailure{err}
		}
		defer rc.Close()
		in.r = rc
		plain, err := suite.Open(secret, &in)
		if err != nil {
			if in.err != nil {
				return readFailure{in.err}
			}
			return undecryptable{err}
		}
		out.r = plain
		err = fn(&out)
		switch {
		case err == nil:
			return nil
		case in.err != nil:
			return readFailure{in.err}
		case out.err != nil:
			return undecryptable{out.err}
		}
		return err
	})
	var rf readFailure
	var bad undecryptable
	switch {
	case err == nil:
		return nil
	case !resolved:
		return fmt.Errorf("%w: %w: key %s, which the copy of %s on %q was written under, cannot be resolved, so the copy is left as it is: %w",
			ErrClassUnavailable, ErrReencryptSourceKeyUnavailable, enc.KeyID, mv.Artifact, src.Medium, err)
	case errors.As(err, &rf):
		// A read that failed is the medium's problem, not the copy's, and the
		// move retries it like any other failed copy.
		return fmt.Errorf("reading the copy of %s on %q: %w", mv.Artifact, src.Medium, rf.err)
	case errors.As(err, &bad):
		// The bytes at the key do not open under their own key and suite. No
		// retry can change that, so the move is abandoned with the copy as it
		// is; nothing was uploaded.
		return fmt.Errorf("%w: the copy of %s on %q does not decrypt under key %s and suite %s, so it cannot be re-encrypted and is left as it is: %v",
			ErrClassRefused, mv.Artifact, src.Medium, enc.KeyID, enc.FormatID, bad.err)
	}
	return err
}

// notingReader remembers the first error other than EOF its reader returned,
// so a failure of the medium read is told apart from a failure of the
// decryption that reads from it.
type notingReader struct {
	r   io.Reader
	err error
}

func (n *notingReader) Read(p []byte) (int, error) {
	k, err := n.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) && n.err == nil {
		n.err = err
	}
	return k, err
}

// undecryptable marks an error from opening or authenticating the old
// ciphertext, as opposed to one from reading it off the medium.
type undecryptable struct{ err error }

func (u undecryptable) Error() string { return u.err.Error() }
func (u undecryptable) Unwrap() error { return u.err }

// openEncryptionSource opens the bytes an encrypting pass reads from a
// plaintext source: the local artifact for a local-to-medium copy, or the
// plaintext object on its medium for #1291's encrypt-existing. A medium source
// is asked first whether it can be read at all (an archive class with no
// restore in effect cannot), so the engine spends no GET on an object it knows
// will answer InvalidObjectState.
func (e *Engine) openEncryptionSource(ctx context.Context, src state.Placement) (io.ReadCloser, error) {
	if src.Medium == state.MediumLocal {
		return e.Local.Open(ctx, src.Location)
	}
	if e.Store == nil {
		return nil, fmt.Errorf("no medium store is configured")
	}
	medium, _, err := e.resolve(src.Medium)
	if err != nil {
		return nil, err
	}
	if err := e.sourceCanBeStaged(ctx, medium, src); err != nil {
		return nil, err
	}
	return e.Store.OpenObject(ctx, medium, src.Location)
}

// activeLocal is the artifact's ACTIVE local copy, if it has one.
func activeLocal(rec state.Record) (state.Placement, bool) {
	for _, p := range rec.Placements {
		if p.Medium == state.MediumLocal && p.Status == state.PlacementActive && p.Location != "" {
			return p, true
		}
	}
	return state.Placement{}, false
}

// fromLocalSource says whether this move writes its new copy from the
// artifact's local copy (#1545), and returns that copy.
//
// It is derived from the journal each time rather than stored, so it needs no
// migration and cannot disagree with the journal: the move carries the
// operator's opt-in, its source is an encrypted remote copy (a re-encryption),
// and the artifact has an ACTIVE local copy. The ordinary retention cycle
// never writes the opt-in, so it never answers yes. If the local copy has gone
// by the time a crashed run is resumed, this answers no and the run is an
// ordinary re-encryption that reads the old copy (safe, but it costs the
// egress the dry run said it would not).
func (e *Engine) fromLocalSource(ctx context.Context, mv state.Move, rec state.Record) (state.Placement, bool, error) {
	if mv.SourceMedium == state.MediumLocal || mv.DestinationMedium == state.MediumLocal {
		return state.Placement{}, false, nil
	}
	local, ok := activeLocal(rec)
	if !ok {
		return state.Placement{}, false, nil
	}
	consented, err := e.retroConsented(ctx, mv)
	if err != nil || !consented {
		return state.Placement{}, false, err
	}
	_, encrypted, err := e.encryptionOf(ctx, mv.Artifact, mv.SourceMedium)
	if err != nil || !encrypted {
		return state.Placement{}, false, err
	}
	return local, true, nil
}

// copyFromLocal is the copy phase of a re-encryption written from the local
// copy: the same encrypting pass a local-to-medium copy under a required set
// makes, with the move's source (the old remote copy) left alone. The local
// file is streamed through the pass and checked against the recorded digest as
// it goes, so a local copy that has changed is never uploaded, and the only
// new file on disk is the ciphertext in the staging directory.
func (e *Engine) copyFromLocal(ctx context.Context, mv state.Move, local state.Placement) (int64, error) {
	on, err := e.encryptedSet(mv.Artifact.Set)
	if err != nil {
		return 0, err
	}
	if !on {
		return 0, fmt.Errorf("%w: %w: %s was opted in to be re-encrypted, and its backup set no longer requires encryption",
			ErrClassRefused, ErrEncryptExistingNotRequired, mv.Artifact)
	}
	bytes, err := e.copyEncryptedToMedium(ctx, mv, local)
	// How the local copy is told apart from a hiccup: the store answered "not
	// there" (artifactstore.ErrNotPresent), or the bytes it served failed the
	// recorded digest (copycrypt.ErrDigestMismatch). Both are deterministic, so
	// the move is abandoned by name. Anything else (permissions, an I/O error)
	// is not known to be gone and is retried like any failed copy.
	if errors.Is(err, artifactstore.ErrNotPresent) || errors.Is(err, copycrypt.ErrDigestMismatch) {
		return 0, fmt.Errorf("%w: %w", ErrReencryptLocalCopyGone, err)
	}
	return bytes, err
}

// localCopyGoneWhy is what an abandoned from-local move says. The last clause
// is true in both of its halves: while the local placement is still ACTIVE the
// plain run is refused (two ACTIVE copies), and once it is not, the plain run is
// an ordinary re-encryption that reads the old copy.
const localCopyGoneWhy = "the local copy this re-encryption was to be written from is missing, changed or gone, so the move was abandoned rather than read from the old copy; fix or restore the local copy and run with --from-local again, or, once the artifact has no ACTIVE local copy, run the dry run again and run without --from-local to read it from the old copy"

// abandonIfLocalCopyGone is #1545's rule for a resumed move. A run that asked
// for --from-local and finds a consented re-encryption that has uploaded
// nothing yet (PLANNED or COPYING), whose artifact no longer has an ACTIVE
// local copy, abandons it by name instead of carrying it on as an ordinary
// re-encryption: that would read the old copy, which is egress the dry run did
// not show. The destination and staging are discarded and the old copy is
// untouched (the documented cancel state). From COPIED on the upload already
// happened and finishing it reads nothing from the old copy, so those moves
// are left to finish. The way to read the old copy is a run without
// --from-local, which the sentence names.
func (e *Engine) abandonIfLocalCopyGone(ctx context.Context, mv state.Move, wanted map[string]Plan) (Outcome, bool, error) {
	p, ok := wanted[mv.Artifact.String()]
	if !ok || !p.FromLocal || !p.Reencrypt || mv.SourceMedium == state.MediumLocal {
		return Outcome{}, false, nil
	}
	if ph := Phase(mv.Phase); ph != Planned && ph != Copying {
		return Outcome{}, false, nil
	}
	encrypted, err := e.sourceIsEncrypted(ctx, mv.Artifact, mv.SourceMedium)
	if err != nil || !encrypted {
		return Outcome{}, false, err
	}
	rec, err := e.Journal.Get(ctx, mv.Artifact)
	if err != nil {
		return Outcome{}, false, err
	}
	if _, has := activeLocal(rec); has {
		return Outcome{}, false, nil
	}
	next, err := e.abandon(ctx, mv, localCopyGoneWhy)
	if err != nil {
		return Outcome{}, false, err
	}
	return Outcome{
		Artifact: mv.Artifact, MoveID: mv.ID, Resumed: true, Phase: Phase(next.Phase),
		Refused: localCopyGoneWhy, Err: fmt.Errorf("%w: %s", ErrReencryptLocalCopyGone, mv.Artifact),
	}, true, nil
}
