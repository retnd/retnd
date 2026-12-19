package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/internal/obs"
)

func linesOf1517(rec AssuranceOperationRecord, event string) []LiveActivityEvent {
	var out []LiveActivityEvent
	for _, e := range rec.Events {
		if e.Event == event {
			out = append(out, e)
		}
	}
	return out
}

func TestARunThatRefusesEveryCopyLeavesItsReportOnTheOperation_1517(t *testing.T) {
	f, _, current, _, activeKey := reencryptFixture(t)
	ctx := context.Background()
	started, err := f.b.StartReencrypt(ctx, apicontract.StartReencryptRequest{KeyID: activeKey, DestinationMedium: "other"})
	if err != nil {
		t.Fatalf("StartReencrypt: %v", err)
	}
	idle(t, f)

	rec, err := f.b.AssuranceOperation(ctx, started.OperationID)
	if err != nil {
		t.Fatalf("the run answered 202 and left nothing to read back: %v", err)
	}
	if rec.Kind != opKindReencrypt || rec.State != AssuranceOpDidNotComplete {
		t.Fatalf("record kind=%q state=%q, want a reencrypt that did not complete", rec.Kind, rec.State)
	}
	if !strings.Contains(rec.Reason, "0 of 1") || !strings.Contains(rec.Reason, "1 refused") {
		t.Errorf("reason %q, want it to say none of the one copy moved and one was refused", rec.Reason)
	}
	refused := linesOf1517(rec, obs.EventReencryptRefused)
	if len(refused) != 1 || fieldValue(refused[0].Fields, "artifact") != current.String() || fieldValue(refused[0].Fields, "refusal") != "already_current" || fieldValue(refused[0].Fields, "reason") == "" {
		t.Fatalf("refusal lines %+v, want one naming %s as already_current with its reason", refused, current)
	}
	ends := linesOf1517(rec, obs.EventReencryptEnd)
	if len(ends) != 1 || fieldValue(ends[0].Fields, "refused") != "1" || fieldValue(ends[0].Fields, "completed") != "0" || fieldValue(ends[0].Fields, "selected") != "1" {
		t.Fatalf("end lines %+v, want one with selected=1 completed=0 refused=1", ends)
	}
	if len(linesOf1517(rec, obs.EventReencryptStart)) != 1 {
		t.Errorf("no start line under %s", started.OperationID)
	}
	if !strings.Contains(f.log.String(), obs.EventReencryptEnd) {
		t.Errorf("the process log has no %s line", obs.EventReencryptEnd)
	}
}

func TestARunThatWritesTheNewCopyButCannotRetireTheOldOneSaysWhichCopyWaits_1517(t *testing.T) {
	f, kept, plain, oldKey := fromLocalFixture(t)
	ctx := context.Background()
	started, err := f.b.StartReencrypt(ctx, apicontract.StartReencryptRequest{KeyID: oldKey, DestinationMedium: "other", FromLocal: true})
	if err != nil {
		t.Fatalf("StartReencrypt: %v", err)
	}
	idle(t, f)
	rec, err := f.b.AssuranceOperation(ctx, started.OperationID)
	if err != nil {
		t.Fatalf("AssuranceOperation: %v", err)
	}
	if rec.Kind != opKindReencrypt || rec.State != AssuranceOpDidNotComplete {
		t.Fatalf("record kind=%q state=%q, want a reencrypt that did not complete", rec.Kind, rec.State)
	}
	byArtifact := map[string]string{}
	for _, e := range linesOf1517(rec, obs.EventReencryptRefused) {
		byArtifact[fieldValue(e.Fields, "artifact")] = fieldValue(e.Fields, "refusal")
	}
	if byArtifact[kept.String()] != "source_delete_pending" || byArtifact[plain.String()] == "" {
		t.Fatalf("refusal lines by artifact %v, want %s waiting on its source delete and %s named too", byArtifact, kept, plain)
	}
	ends := linesOf1517(rec, obs.EventReencryptEnd)
	if len(ends) != 1 || fieldValue(ends[0].Fields, "selected") != "2" || fieldValue(ends[0].Fields, "planned") != "2" || fieldValue(ends[0].Fields, "completed") != "0" {
		t.Fatalf("end lines %+v, want one with selected=2 planned=2 completed=0", ends)
	}
}

func TestReencryptLinesAddUpToTheRecord_1517(t *testing.T) {
	at := time.Date(2026, 12, 19, 1, 0, 0, 0, time.UTC)
	start := LiveActivityEvent{Sequence: 1, At: at, Event: obs.EventReencryptStart, Action: obs.ActionReencrypt, Fields: []LiveActivityField{{Key: "op_id", Value: "op"}}}
	end := func(result string, extra ...LiveActivityField) LiveActivityEvent {
		return LiveActivityEvent{Sequence: 3, At: at.Add(time.Minute), Event: obs.EventReencryptEnd, Action: obs.ActionReencrypt, Result: result,
			Fields: append([]LiveActivityField{{Key: "op_id", Value: "op"}, {Key: "reason", Value: "said why"}}, extra...)}
	}
	for _, tc := range []struct {
		name    string
		events  []LiveActivityEvent
		running bool
		state   string
	}{
		{"passed", []LiveActivityEvent{start, end(string(obs.ResultSuccess))}, false, AssuranceOpPassed},
		{"refused copies", []LiveActivityEvent{start, end(string(obs.ResultWarn))}, false, AssuranceOpDidNotComplete},
		{"failed", []LiveActivityEvent{start, end(string(obs.ResultError))}, false, AssuranceOpFailed},
		{"cancelled", []LiveActivityEvent{start, end(string(obs.ResultWarn), LiveActivityField{Key: "cancelled", Value: "true"})}, false, AssuranceOpCancelled},
		{"still going", []LiveActivityEvent{start}, true, AssuranceOpRunning},
		{"cut off", []LiveActivityEvent{start}, false, AssuranceOpUnfinished},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := summariseAssuranceOperation("op", tc.events, tc.running)
			if rec.Kind != opKindReencrypt || rec.State != tc.state {
				t.Fatalf("kind=%q state=%q, want reencrypt %s", rec.Kind, rec.State, tc.state)
			}
			if len(tc.events) == 2 && (rec.Reason != "said why" || !rec.EndedAt.Equal(at.Add(time.Minute))) {
				t.Errorf("reason=%q ended=%v, want the end line's reason and time", rec.Reason, rec.EndedAt)
			}
		})
	}
}
