package obs

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestAReencryptRunIsAStartANoteForEachRefusalAndAnEndUnderItsOperationID_1517(t *testing.T) {
	l, buf := newRecorder(t)
	ctx := context.Background()
	l.ReencryptStart(ctx, "op-r", 3)
	l.ReencryptRefused(ctx, "op-r", "prod/db/a.dump", "already_current", "the copy is under the active key")
	l.ReencryptEnd(ctx, ReencryptCounts{OpID: "op-r", Selected: 3, Planned: 2, Completed: 2, Refused: 1, Duration: time.Second, Reason: "2 of 3 copies re-encrypted; 1 refused"})
	lines := decodeLines(t, buf)
	if len(lines) != 3 {
		t.Fatalf("%d lines, want a start, one refusal and an end", len(lines))
	}
	want := []string{EventReencryptStart, EventReencryptRefused, EventReencryptEnd}
	for i, ln := range lines {
		if ln["event"] != want[i] || ln["op_id"] != "op-r" {
			t.Errorf("line %d = %v, want %s carrying op_id op-r", i, ln, want[i])
		}
	}
	start, refused, end := lines[0], lines[1], lines[2]
	if start["action"] != ActionReencrypt || start["action_id"] != "op-r" || start["selected"] != float64(3) {
		t.Errorf("start line = %v, want action reencrypt, action_id op-r and selected 3", start)
	}
	if _, ok := start["result"]; ok {
		t.Errorf("the start line states a result: %v", start)
	}
	if refused["artifact"] != "prod/db/a.dump" || refused["refusal"] != "already_current" || refused["reason"] != "the copy is under the active key" {
		t.Errorf("refusal line = %v, want the artifact, the refusal code and its reason", refused)
	}
	if _, ok := refused["result"]; ok {
		t.Errorf("a refusal note states a result: %v", refused)
	}
	if end["action"] != ActionReencrypt || end["action_id"] != "op-r" || end["result"] != string(ResultWarn) {
		t.Errorf("end line = %v, want the reencrypt action closed as warn, since a copy was refused", end)
	}
	for k, v := range map[string]float64{"selected": 3, "planned": 2, "resumed": 0, "completed": 2, "abandoned": 0, "refused": 1} {
		if end[k] != v {
			t.Errorf("end %s = %v, want %v", k, end[k], v)
		}
	}
	if end["reason"] != "2 of 3 copies re-encrypted; 1 refused" {
		t.Errorf("end reason = %v", end["reason"])
	}
}

func TestAReencryptEndStatesHowTheRunEnded_1517(t *testing.T) {
	for _, tc := range []struct {
		name   string
		counts ReencryptCounts
		result Result
	}{
		{"every copy re-encrypted", ReencryptCounts{Selected: 2, Planned: 2, Completed: 2}, ResultSuccess},
		{"nothing selected", ReencryptCounts{}, ResultSuccess},
		{"every copy refused", ReencryptCounts{Selected: 3, Refused: 3, Reason: "0 of 3"}, ResultWarn},
		{"a move abandoned", ReencryptCounts{Selected: 1, Planned: 1, Abandoned: 1, Reason: "x"}, ResultWarn},
		{"copies left for a later run", ReencryptCounts{Selected: 5, Planned: 4, Completed: 4, Reason: "x"}, ResultWarn},
		{"cancelled", ReencryptCounts{Selected: 2, Planned: 1, Cancelled: true, Reason: "x"}, ResultWarn},
		{"the run failed", ReencryptCounts{Selected: 2, Failed: true, Reason: "journal is read-only"}, ResultError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, buf := newRecorder(t)
			tc.counts.OpID = "op"
			l.ReencryptEnd(context.Background(), tc.counts)
			ln := decodeLines(t, buf)[0]
			if ln["result"] != string(tc.result) {
				t.Fatalf("result = %v, want %s (%v)", ln["result"], tc.result, ln)
			}
			if c, ok := ln["cancelled"]; tc.counts.Cancelled != ok || (ok && c != true) {
				t.Errorf("cancelled = %v (present %v), want present only for a cancelled run", c, ok)
			}
		})
	}
}

func TestReencryptReasonsReachTheFeedAsBoundedPlainText_1517(t *testing.T) {
	l, buf := newRecorder(t)
	l.ReencryptRefused(context.Background(), "op", "a/b/c", "no_room", "bad\x1b]0;pwned\x07 news\n"+strings.Repeat("x", 5000))
	l.ReencryptEnd(context.Background(), ReencryptCounts{OpID: "op", Selected: 1, Failed: true, Reason: "\x1b[2Jboom"})
	for _, ln := range decodeLines(t, buf) {
		reason, _ := ln["reason"].(string)
		if reason == "" || strings.ContainsAny(reason, "\x1b\x07\n") || len(reason) > 300 {
			t.Errorf("reason %q is not bounded plain text", reason)
		}
	}
}
