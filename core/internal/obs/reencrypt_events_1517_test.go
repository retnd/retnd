package obs

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestAReencryptRunIsAStartANoteForEachRefusalAndAnEndUnderItsOperationID_1517(t *testing.T) {
	l, buf := newRecorder(t)
	ctx := context.Background()
	l.CopyRunStart(ctx, ReencryptRun, "op-r", "", 3)
	l.CopyRunRefused(ctx, ReencryptRun, "op-r", "", "prod/db/a.dump", "already_current", "the copy is under the active key")
	l.CopyRunEnd(ctx, ReencryptRun, CopyRunCounts{OpID: "op-r", Selected: 3, Planned: 2, Completed: 2, Refused: 1, Duration: time.Second, Reason: "2 of 3 copies re-encrypted; 1 refused"})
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
		counts CopyRunCounts
		result Result
	}{
		{"every copy re-encrypted", CopyRunCounts{Selected: 2, Planned: 2, Completed: 2}, ResultSuccess},
		{"nothing selected", CopyRunCounts{}, ResultSuccess},
		{"every copy refused", CopyRunCounts{Selected: 3, Refused: 3, Reason: "0 of 3"}, ResultWarn},
		{"a move abandoned", CopyRunCounts{Selected: 1, Planned: 1, Abandoned: 1, Reason: "x"}, ResultWarn},
		{"copies left for a later run", CopyRunCounts{Selected: 5, Planned: 4, Completed: 4, Reason: "x"}, ResultWarn},
		{"cancelled", CopyRunCounts{Selected: 2, Planned: 1, Cancelled: true, Reason: "x"}, ResultWarn},
		{"the run failed", CopyRunCounts{Selected: 2, Failed: true, Reason: "journal is read-only"}, ResultError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, buf := newRecorder(t)
			tc.counts.OpID = "op"
			l.CopyRunEnd(context.Background(), ReencryptRun, tc.counts)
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
	l.CopyRunRefused(context.Background(), ReencryptRun, "op", "", "a/b/c", "no_room", "bad\x1b]0;pwned\x07 news\n"+strings.Repeat("x", 5000))
	l.CopyRunEnd(context.Background(), ReencryptRun, CopyRunCounts{OpID: "op", Selected: 1, Failed: true, Reason: "\x1b[2Jboom"})
	for _, ln := range decodeLines(t, buf) {
		reason, _ := ln["reason"].(string)
		if reason == "" || strings.ContainsAny(reason, "\x1b\x07\n") || len(reason) > 300 {
			t.Errorf("reason %q is not bounded plain text", reason)
		}
	}
}

func TestACopyRunEndSaysHowManyCopiesItLeftForTheNextRun_1517(t *testing.T) {
	l, buf := newRecorder(t)
	l.CopyRunEnd(context.Background(), ReencryptRun, CopyRunCounts{OpID: "op", Selected: 3, Resumed: 3, Completed: 3, Left: 2, Reason: "1 of 3 copies re-encrypted; 2 left for the next run"})
	ln := decodeLines(t, buf)[0]
	if ln["left"] != float64(2) {
		t.Errorf("left = %v, want 2", ln["left"])
	}
	if ln["result"] != string(ResultWarn) {
		t.Errorf("result = %v, want warn: two selected copies were never reached, whatever the moves resumed from an earlier run add up to", ln["result"])
	}
}

func TestAnEncryptExistingRunIsBracketedUnderItsOperationIDAndItsSet_1517(t *testing.T) {
	l, buf := newRecorder(t)
	ctx := context.Background()
	l.CopyRunStart(ctx, EncryptExistingRun, "op-e", "alpha/nightly", 2)
	l.CopyRunRefused(ctx, EncryptExistingRun, "op-e", "alpha/nightly", "alpha/nightly/a.dump", "already_encrypted", "the copy is ciphertext already")
	l.CopyRunEnd(ctx, EncryptExistingRun, CopyRunCounts{OpID: "op-e", Set: "alpha/nightly", Selected: 2, Planned: 1, Completed: 1, Refused: 1, Reason: "1 of 2 copies encrypted; 1 refused"})
	lines := decodeLines(t, buf)
	if len(lines) != 3 {
		t.Fatalf("%d lines, want a start, one refusal and an end", len(lines))
	}
	want := []string{EventEncryptExistingStart, EventEncryptExistingRefused, EventEncryptExistingEnd}
	for i, ln := range lines {
		if ln["event"] != want[i] || ln["op_id"] != "op-e" || ln["backup_set"] != "alpha/nightly" {
			t.Errorf("line %d = %v, want %s carrying op_id op-e and backup_set alpha/nightly", i, ln, want[i])
		}
	}
	if lines[0]["action"] != ActionEncryptExisting || lines[2]["action"] != ActionEncryptExisting || lines[2]["action_id"] != "op-e" {
		t.Errorf("start %v / end %v, want the encrypt_existing action opened and closed under op-e", lines[0], lines[2])
	}
	if lines[1]["refusal"] != "already_encrypted" || lines[2]["result"] != string(ResultWarn) || lines[2]["refused"] != float64(1) {
		t.Errorf("refusal %v / end %v, want the refusal code and a warn end counting it", lines[1], lines[2])
	}
}

func TestTheObservabilityDocListsEveryActionThisPackageBrackets_1517(t *testing.T) {
	var actions []string
	fset := token.NewFileSet()
	for _, f := range []string{"action.go", "assurance_events.go"} {
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			vs, ok := n.(*ast.ValueSpec)
			if !ok {
				return true
			}
			for i, id := range vs.Names {
				if !strings.HasPrefix(id.Name, "Action") || i >= len(vs.Values) {
					continue
				}
				if lit, ok := vs.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
					v, _ := strconv.Unquote(lit.Value)
					actions = append(actions, v)
				}
			}
			return true
		})
	}
	doc, err := os.ReadFile(observabilityDoc)
	if err != nil {
		t.Fatal(err)
	}
	var row string
	for _, line := range strings.Split(string(doc), "\n") {
		if strings.HasPrefix(line, "| `action` |") {
			row = line
		}
	}
	if row == "" || len(actions) == 0 {
		t.Fatalf("no action row in %s, or no Action constants (%v)", observabilityDoc, actions)
	}
	for _, a := range actions {
		if !strings.Contains(row, "`"+a+"`") {
			t.Errorf("the action row of %s does not list %q: %s", observabilityDoc, a, row)
		}
	}
}
