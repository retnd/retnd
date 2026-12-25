package main

import (
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/service"
)

func TestIssue1844_PrintSnapshotRetentionSaysWhichRestorePointIsReadAndWhyAnApplyHeldBack(t *testing.T) {
	preview := service.SnapshotRetentionPreview{
		PlanID:           "snapplan_1",
		RestorePointRead: "Before the first delete, m-d0 is read in full.",
		Verdicts: []service.SnapshotRetentionVerdict{{
			RunID: "run-d2", Action: "REFUSE", StartedAt: time.Date(2026, 9, 10, 9, 0, 0, 0, time.UTC),
			Reason: "refusing to delete snapshot m-d2: the restore point m-d0 could not be read in full", HoldReason: "the restore point m-d0 found damage",
		}},
	}

	out := captureStdout(t, func() { printSnapshotRetention(preview) })

	if !strings.Contains(out, "restore point: Before the first delete, m-d0 is read in full.") {
		t.Errorf("the printed plan does not say which restore point is read:\n%s", out)
	}
	if !strings.Contains(out, "set-wide refusal: the restore point m-d0 found damage") {
		t.Errorf("the printed plan does not say why the delete was held back:\n%s", out)
	}
}

func TestIssue1844_PrintSnapshotRetentionSaysNothingExtraWhenNothingIsRead(t *testing.T) {
	preview := service.SnapshotRetentionPreview{PlanID: "snapplan_1"}

	out := captureStdout(t, func() { printSnapshotRetention(preview) })

	if strings.Contains(out, "restore point") {
		t.Errorf("the printed plan says something about a read that is not planned:\n%s", out)
	}
}
