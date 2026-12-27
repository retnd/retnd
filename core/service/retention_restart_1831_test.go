package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/state"
)

func TestIssue1831_ARestartInTheMiddleOfTheDeletesSaysSomeFilesMayBeGone(t *testing.T) {
	bs := retentionTestBackupSet(t, t.TempDir())
	journal := openTestJournal(t)
	ctx := context.Background()
	for _, id := range []string{"op_deleting", "op_reading", "op_unknown"} {
		if _, err := journal.CreateOperation(ctx, state.OperationRequest{
			OperationID: id, IdempotencyKey: "retention_apply_" + id, Actor: "alice", BackupSet: bs.ID.String(), ConfigRevision: "rev",
			Action: ActionRetentionApply, Parameters: `{"plan_id":"p"}`, CreatedAt: time.Now(),
		}); err != nil {
			t.Fatal(err)
		}
		if err := journal.MarkOperationRunning(ctx, id, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := journal.RecordOperationProgress(ctx, "op_deleting", `{"deleting":["old.dump","older.dump"]}`); err != nil {
		t.Fatal(err)
	}
	if err := journal.RecordOperationProgress(ctx, "op_reading", `{"deleting":[]}`); err != nil {
		t.Fatal(err)
	}
	svc := New(retentionTestConfig(bs, restorePointRetention()), journal, nil, nil)
	t.Cleanup(func() { svc.cancel() })
	svc.SettleInterruptedOperations()

	deleting, err := svc.GetOperation(ctx, "op_deleting")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"may already", "old.dump", "older.dump"} {
		if !strings.Contains(deleting.Error, want) {
			t.Errorf("an apply interrupted while deleting says %q, want it to contain %q", deleting.Error, want)
		}
	}
	reading, err := svc.GetOperation(ctx, "op_reading")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(reading.Error, "no files were deleted") {
		t.Errorf("an apply interrupted before it deleted says %q, want it to say no files were deleted", reading.Error)
	}
	unknown, err := svc.GetOperation(ctx, "op_unknown")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(unknown.Error, "may have been deleted") {
		t.Errorf("an apply interrupted with no note of what it was doing says %q, want it to say some files may have been deleted", unknown.Error)
	}
}
