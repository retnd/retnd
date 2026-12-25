package service

import (
	"strings"
	"testing"
	"time"
)

func TestIssue1831_AnApplyThatCannotNoteWhatItWillDeleteDeletesNothing(t *testing.T) {
	r := newBackgroundApplyRig(t)
	done := r.applyAsync()
	r.waitForTheRead(t)
	ops, err := r.j.ListOperations(r.ctx, 5)
	if err != nil || len(ops) == 0 {
		t.Fatalf("operations: %v %v", ops, err)
	}
	if err := r.j.FailOperation(r.ctx, ops[0].OperationID, time.Now(), "taken away while reading"); err != nil {
		t.Fatal(err)
	}
	r.gate.free()
	_ = awaitApply(t, done)
	r.requireOldDump(t, true)
	op, err := r.j.GetOperation(r.ctx, ops[0].OperationID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(op.Error, "no files were deleted") {
		t.Errorf("an apply that could not note its deletes ended with %q, want it to say no files were deleted", op.Error)
	}
}
