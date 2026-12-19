package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

func recordUntaggedAdoption(t *testing.T, svc *BackupService, snapshotID string, startedAt time.Time) {
	t.Helper()

	ctx := context.Background()

	set, err := model.NewBackupSetID("production", "uploads-tree")
	if err != nil {
		t.Fatalf("NewBackupSetID: %v", err)
	}

	runID := "adopted:production:" + snapshotID
	if _, err := svc.journal.BeginSnapshotRun(ctx, state.SnapshotRunRequest{
		RunID: runID, IdempotencyKey: runID, Set: set, SetUUID: snapshotApplyLineage, Engine: "kopia",
		Domain: "production", SourceIdentity: "sha256:" + snapshotApplyLineage, VerificationLevel: "structural", StartedAt: startedAt,
	}); err != nil {
		t.Fatalf("BeginSnapshotRun(%s): %v", runID, err)
	}

	at := startedAt
	step := func(phase state.SnapshotPhase, upd state.SnapshotRunUpdate) {
		t.Helper()

		at = at.Add(time.Minute)
		upd.At = at

		if err := svc.journal.AdvanceSnapshotRun(ctx, runID, phase, upd); err != nil {
			t.Fatalf("AdvanceSnapshotRun(%s -> %s): %v", runID, phase, err)
		}
	}

	passed := string(state.SnapshotVerificationPassed)
	level := "structural"
	reason := "completeness not on record"

	step(state.PhaseSourceScan, state.SnapshotRunUpdate{SnapshotID: &snapshotID})
	step(state.PhaseSnapshotWrite, state.SnapshotRunUpdate{})
	step(state.PhaseManifestCommitted, state.SnapshotRunUpdate{SnapshotID: &snapshotID})
	step(state.PhaseVerification, state.SnapshotRunUpdate{})
	step(state.PhaseFailed, state.SnapshotRunUpdate{VerificationStatus: &passed, VerificationLevelAchieved: &level, Reason: &reason})
}

func TestRestoreWithoutASnapshotRefusesWhenOnlyUntaggedPointsExistAndNamesTheNewest_1707(t *testing.T) {
	svc := openRestoreTestService(t)

	base := time.Date(2026, 9, 1, 3, 0, 0, 0, time.UTC)
	recordUntaggedAdoption(t, svc, "k081oldest", base)
	recordUntaggedAdoption(t, svc, "k081newest", base.Add(48*time.Hour))
	recordUntaggedAdoption(t, svc, "k081middle", base.Add(24*time.Hour))

	op, err := submitFixtureRestore(t, svc, SnapshotRestoreRequest{IdempotencyKey: "restore-1707-untagged", Actor: "alice"})
	if err != nil {
		t.Fatalf("SubmitSnapshotRestore: %v", err)
	}

	done := waitForTerminalStatus(t, svc, op.ID)
	if done.Status != "failed" {
		t.Fatalf("status = %q, want failed: a restore without --snapshot must not pick an untagged point quietly", done.Status)
	}

	newest := strings.Index(done.Error, "k081newest")
	middle := strings.Index(done.Error, "k081middle")

	if newest < 0 || middle < 0 || newest > middle {
		t.Errorf("the refusal doesn't name the newest candidates newest first: %q", done.Error)
	}

	if !strings.Contains(done.Error, "--snapshot") || !strings.Contains(done.Error, snapshotSetID) {
		t.Errorf("the refusal doesn't say what to type: %q", done.Error)
	}

	if strings.Count(done.Error, ". ") > 0 {
		t.Errorf("the refusal is more than one sentence: %q", done.Error)
	}
}
