package service

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"time"

	"github.com/retnd/retnd/core/internal/obs"
)

// One assurance operation, read back by its id (#1200).
//
// The Operation page and `retnd assurance show <op>` both answer "what did
// this scrub or recovery test do", for a run that is still going and for one
// that ended an hour ago. The live feed can't answer the second: it is a
// bounded ring, and a run's lines fall off it. The durable activity record
// (migration 0018) can, because every line a recovery test writes carries its
// op_id, and since #1200 so does a scrub started with "scrub now". That
// record keeps a run's start, the LAST stage it reached (stage lines are
// coalesced) and its end, for activityRetention.
//
// So this reads the record by op_id and adds whatever of the run the ring
// still holds, merged by sequence, because the writer batches (a line can be
// a quarter of a second from the journal) and the ring has every stage line
// rather than the last one. Then it says, from those lines and nothing else,
// what kind of run it was, where it got to and how it ended. The one fact
// the lines can't carry is "still running in this process", and the
// registry of running operations answers that.
//
// Nothing on record is ErrOperationNotFound (NotOnRecordWords): an id that
// never existed, and one whose lines were pruned, look the same from here.
// A run this process is running is never that, even before it has written a
// line: the registry is asked first.

// The states an assurance operation can be in, as the record says. They are a
// closed vocabulary, declared as an enum in the OpenAPI document.
const (
	AssuranceOpRunning        = "running"
	AssuranceOpPassed         = "passed"
	AssuranceOpFailed         = "failed"
	AssuranceOpDidNotComplete = "did_not_complete"
	AssuranceOpCancelled      = "cancelled"
	// AssuranceOpUnfinished is a run with no end line that this process is
	// not running: it is still going in another process, or the process
	// running it stopped before it could write one.
	AssuranceOpUnfinished = "unfinished"
)

// AssuranceOpStates and AssuranceOpKinds are the vocabularies, for a test
// that holds the service to the contract's enums.
var (
	AssuranceOpStates = []string{
		AssuranceOpRunning, AssuranceOpPassed, AssuranceOpFailed, AssuranceOpDidNotComplete, AssuranceOpCancelled, AssuranceOpUnfinished,
	}
	AssuranceOpKinds = []string{opKindScrub, opKindRecoveryTest, obs.ActionRecovery, opKindReencrypt, opKindEncryptExisting}
)

// NotOnRecordWords is what a caller says for an id nothing is on record
// under, so the route, the terminal and the page use one sentence and the
// retention is stated once.
func NotOnRecordWords() string {
	return fmt.Sprintf("nothing is on record for this operation id: it never existed here, or its lines were pruned (a run's lines are kept for %d days)", int(activityRetention.Hours()/24))
}

// AssuranceOperationRecord is one scrub's or recovery test's lines and what
// they add up to.
type AssuranceOperationRecord struct {
	OperationID string
	// Kind is scrub, recovery_test or recovery.
	Kind        string
	BackupSetID string
	State       string
	// Stage is the last named stage the run reached ("complete" for a
	// recovery or recovery test that passed). Empty for a scrub, which
	// names none.
	Stage string
	// Reason is the end line's own words for a run that did not pass.
	Reason string
	// BytesRead is the plaintext a decrypt-verify scrub has read: the live
	// count while it runs, the pass line's total once it has ended. Zero for
	// anything else, and never more than the objects' plaintext size (#1303).
	BytesRead int64
	StartedAt time.Time
	EndedAt   time.Time
	// Events are the run's lines, oldest first, as the feed carries them.
	Events []LiveActivityEvent
}

// AssuranceOperation reads one scrub or recovery test back by its operation
// id. ErrOperationNotFound when nothing of it is on record.
func (b *BackupService) AssuranceOperation(ctx context.Context, id string) (AssuranceOperationRecord, error) {
	if id == "" {
		return AssuranceOperationRecord{}, fmt.Errorf("%w: an operation id is required", ErrInvalidRequest)
	}
	var events []LiveActivityEvent
	setID := ""
	if b.journal != nil {
		rows, err := b.journal.ActivityEventsOfOperation(ctx, id)
		if err != nil {
			return AssuranceOperationRecord{}, err
		}
		for _, r := range rows {
			events = append(events, eventOf(r))
			if setID == "" {
				setID = r.SetID
			}
		}
	}
	events = append(events, b.activity.linesOf(id)...)
	events = uniqueBySequence(events)
	op := b.ops.get(id)
	if len(events) == 0 {
		if op == nil {
			return AssuranceOperationRecord{}, fmt.Errorf("%w: %s", ErrOperationNotFound, NotOnRecordWords())
		}
		// Running, and so far silent: the writer batches, and a scrub that
		// selects nothing writes only at the end. The registry knows it.
		return AssuranceOperationRecord{
			OperationID: id, Kind: op.kind, BackupSetID: op.set, State: AssuranceOpRunning, StartedAt: op.startedAt,
			BytesRead: op.bytesRead.Load(),
		}, nil
	}
	rec := summariseAssuranceOperation(id, events, op != nil)
	if op != nil && rec.State == AssuranceOpRunning {
		// The pass line has not been written, the work's own count is the
		// only reading there is.
		rec.BytesRead = op.bytesRead.Load()
	}
	if rec.BackupSetID == "" {
		rec.BackupSetID = setID
	}
	return rec, nil
}

// linesOf is every line the rings still hold that carries op_id id.
func (l *liveActivity) linesOf(id string) []LiveActivityEvent {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []LiveActivityEvent
	take := func(r *liveActivityRing) {
		if r == nil {
			return
		}
		for i := 0; i < r.len(); i++ {
			if e := r.at(i); fieldValue(e.Fields, "op_id") == id {
				out = append(out, e)
			}
		}
	}
	// A scrub pass names its set in words rather than in a backup_set
	// field, so it lands in the deployment's bucket, not the set's.
	take(l.deployment)
	for _, st := range l.sets {
		if st != nil {
			take(st.ring)
		}
	}
	return out
}

func uniqueBySequence(in []LiveActivityEvent) []LiveActivityEvent {
	sort.SliceStable(in, func(i, j int) bool { return in[i].Sequence < in[j].Sequence })
	out := in[:0]
	for i, e := range in {
		if i > 0 && e.Sequence == in[i-1].Sequence {
			continue
		}
		out = append(out, e)
	}
	return out
}

func fieldValue(fields []LiveActivityField, key string) string {
	for _, f := range fields {
		if f.Key == key {
			return f.Value
		}
	}
	return ""
}

// summariseAssuranceOperation says what a run's lines add up to. It is pure,
// so the tests can hold it to every shape of record.
func summariseAssuranceOperation(id string, events []LiveActivityEvent, running bool) AssuranceOperationRecord {
	rec := AssuranceOperationRecord{OperationID: id, Events: events}
	var end, pass *LiveActivityEvent
	for i := range events {
		e := &events[i]
		if rec.BackupSetID == "" {
			rec.BackupSetID = fieldValue(e.Fields, "backup_set")
		}
		if rec.StartedAt.IsZero() || e.At.Before(rec.StartedAt) {
			rec.StartedAt = e.At
		}
		switch e.Event {
		case obs.EventRecoveryTestStart, obs.EventRecoveryTestEnd:
			rec.Kind = opKindRecoveryTest
		case obs.EventRecoveryStart, obs.EventRecoveryEnd:
			rec.Kind = obs.ActionRecovery
		case obs.EventRecoveryStage:
			if rec.Kind == "" {
				rec.Kind = e.Action
			}
			if s := fieldValue(e.Fields, "stage"); s != "" {
				rec.Stage = s
			}
		case obs.EventScrubStart, obs.EventScrubPass, obs.EventScrubFailure:
			rec.Kind = opKindScrub
		case obs.EventReencryptStart, obs.EventReencryptRefused, obs.EventReencryptEnd:
			rec.Kind = opKindReencrypt
		case obs.EventEncryptExistingStart, obs.EventEncryptExistingRefused, obs.EventEncryptExistingEnd:
			rec.Kind = opKindEncryptExisting
		}
		switch e.Event {
		case obs.EventRecoveryTestEnd, obs.EventRecoveryEnd, obs.EventReencryptEnd, obs.EventEncryptExistingEnd:
			end = e
		case obs.EventScrubPass:
			pass = e
		}
	}
	if rec.Kind == opKindScrub && rec.BackupSetID == "" {
		rec.BackupSetID = scrubSetOf(events)
	}
	switch {
	case end != nil:
		rec.EndedAt = end.At
		rec.Reason = fieldValue(end.Fields, "reason")
		switch {
		case fieldValue(end.Fields, "cancelled") == "true":
			rec.State = AssuranceOpCancelled
		case end.Result == string(obs.ResultSuccess):
			rec.State, rec.Stage = AssuranceOpPassed, "complete"
		case end.Result == string(obs.ResultError):
			rec.State = AssuranceOpFailed
		default:
			rec.State = AssuranceOpDidNotComplete
		}
	case pass != nil:
		rec.EndedAt = pass.At
		if n, err := strconv.ParseInt(fieldValue(pass.Fields, "bytes_read"), 10, 64); err == nil && n > 0 {
			rec.BytesRead = n
		}
		failed, _ := strconv.Atoi(fieldValue(pass.Fields, "failed"))
		incomplete, _ := strconv.Atoi(fieldValue(pass.Fields, "could_not_complete"))
		switch {
		case fieldValue(pass.Fields, "cancelled") == "true":
			rec.State = AssuranceOpCancelled
		case failed > 0:
			rec.State = AssuranceOpFailed
		case incomplete > 0:
			rec.State = AssuranceOpDidNotComplete
		default:
			rec.State = AssuranceOpPassed
		}
	case running:
		rec.State = AssuranceOpRunning
	default:
		rec.State = AssuranceOpUnfinished
	}
	return rec
}

// scrubSetOf is the set a scrub pass names in its scope ("set source/name").
func scrubSetOf(events []LiveActivityEvent) string {
	for _, e := range events {
		if s := fieldValue(e.Fields, "scope"); len(s) > 4 && s[:4] == "set " {
			return s[4:]
		}
	}
	return ""
}
