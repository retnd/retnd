package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/obs"
)

func TestSnapshotRetention_TheOperationResultSaysHowManyWereHeldAndWhy_1844(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	ctx := context.Background()
	engine.verifyHook = func(context.Context, backupengine.SnapshotID) (backupengine.VerifyReport, error) {
		return backupengine.VerifyReport{Errors: []string{"file a.bin could not be read back: pack p1 is missing"}}, errors.New("1 finding")
	}
	plan, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatalf("SnapshotRetention: %v", err)
	}
	applied, err := svc.ApplySnapshotRetentionPlan(ctx, snapshotApplyRequest(plan))
	if err != nil {
		t.Fatalf("ApplySnapshotRetentionPlan: %v", err)
	}

	op, err := svc.GetOperation(ctx, applied.OperationID)
	if err != nil {
		t.Fatalf("GetOperation: %v", err)
	}
	var result struct {
		DeleteCount      int    `json:"delete_count"`
		HeldCount        int    `json:"held_count"`
		RestorePointRead string `json:"restore_point_read"`
	}
	if err := json.Unmarshal([]byte(op.Result), &result); err != nil {
		t.Fatalf("the operation result %q is not JSON: %v", op.Result, err)
	}
	if result.DeleteCount != 0 || result.HeldCount != 3 {
		t.Errorf("the operation result says %d deleted and %d held, want 0 deleted and the 3 planned deletes held", result.DeleteCount, result.HeldCount)
	}
	if !strings.Contains(result.RestorePointRead, "found damage") || !strings.Contains(result.RestorePointRead, "pack p1 is missing") {
		t.Errorf("the operation result says %q about the restore point, want the damage the read found", result.RestorePointRead)
	}
}

func TestSnapshotRetention_AnApplyThatDeletesEverythingHoldsNothing_1844(t *testing.T) {
	svc, _ := openSnapshotApplyService(t)
	ctx := context.Background()
	plan, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatalf("SnapshotRetention: %v", err)
	}
	applied, err := svc.ApplySnapshotRetentionPlan(ctx, snapshotApplyRequest(plan))
	if err != nil {
		t.Fatalf("ApplySnapshotRetentionPlan: %v", err)
	}
	op, err := svc.GetOperation(ctx, applied.OperationID)
	if err != nil {
		t.Fatalf("GetOperation: %v", err)
	}
	var result struct {
		DeleteCount int `json:"delete_count"`
		HeldCount   int `json:"held_count"`
	}
	if err := json.Unmarshal([]byte(op.Result), &result); err != nil {
		t.Fatalf("the operation result %q is not JSON: %v", op.Result, err)
	}
	if result.DeleteCount != 3 || result.HeldCount != 0 {
		t.Errorf("the operation result says %d deleted and %d held, want 3 and 0", result.DeleteCount, result.HeldCount)
	}
}

func TestSnapshotRetention_ARestorePointWhoseReadsKeepNotFinishingIsLoggedAsAWarning_1844(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	ctx := context.Background()
	var log bytes.Buffer
	svc.logger = obs.New(&log, obs.LevelInfo)
	engine.verifyHook = func(context.Context, backupengine.SnapshotID) (backupengine.VerifyReport, error) {
		return backupengine.VerifyReport{}, errors.New("the repository could not be reached")
	}

	for i := 0; i < 2; i++ {
		plan, err := svc.SnapshotRetention(ctx, snapshotSetID)
		if err != nil {
			t.Fatalf("SnapshotRetention: %v", err)
		}
		if _, err := svc.ApplySnapshotRetentionPlan(ctx, snapshotApplyRequest(plan)); err != nil {
			t.Fatalf("apply %d: %v", i, err)
		}
	}

	lines := 0
	for _, line := range strings.Split(log.String(), "\n") {
		if strings.Contains(line, "snapshot_restore_point_unfinished") {
			lines++
			if !strings.Contains(strings.ToUpper(line), "WARN") || !strings.Contains(line, "m-d0") {
				t.Errorf("the unfinished-read line %q is not a warning naming the restore point m-d0", line)
			}
		}
	}
	if lines != 2 {
		t.Fatalf("%d unfinished-read lines, want one per attempt:\n%s", lines, log.String())
	}
	if !regexp.MustCompile(`attempts[=":]+2`).MatchString(log.String()) {
		t.Errorf("the second line does not say it is the second attempt that did not finish:\n%s", log.String())
	}
}
