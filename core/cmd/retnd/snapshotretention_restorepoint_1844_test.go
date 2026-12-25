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

func TestIssue1844_TheApplyHeadlineReadsAsHeldWhenNothingWasDeleted(t *testing.T) {
	held := service.SnapshotRetentionPreview{PlanID: "snapplan_1", DeleteCount: 0, Verdicts: []service.SnapshotRetentionVerdict{{Action: "REFUSE", HoldReason: "the restore point m-d0 found damage"}}}
	if got := snapshotApplyHeadline("production/x", held); !strings.Contains(got, "held") || !strings.Contains(got, "nothing was deleted") || strings.Contains(got, "applied plan") {
		t.Errorf("headline %q, want it to say the plan was held and nothing was deleted, not applied", got)
	}

	some := service.SnapshotRetentionPreview{PlanID: "snapplan_1", DeleteCount: 1, Verdicts: []service.SnapshotRetentionVerdict{{Action: "REFUSE", HoldReason: "x"}, {Action: "REFUSE", HoldReason: "x"}}}
	if got := snapshotApplyHeadline("production/x", some); !strings.Contains(got, "1 deleted") || !strings.Contains(got, "2 held") {
		t.Errorf("headline %q, want 1 deleted and 2 held", got)
	}

	all := service.SnapshotRetentionPreview{PlanID: "snapplan_1", DeleteCount: 3}
	if got := snapshotApplyHeadline("production/x", all); got != "production/x: applied plan snapplan_1: 3 deleted" {
		t.Errorf("headline %q, want the plain applied line", got)
	}
}

func TestIssue1844_PrintSnapshotRetentionSaysNothingExtraWhenNothingIsRead(t *testing.T) {
	preview := service.SnapshotRetentionPreview{PlanID: "snapplan_1"}

	out := captureStdout(t, func() { printSnapshotRetention(preview) })

	if strings.Contains(out, "restore point") {
		t.Errorf("the printed plan says something about a read that is not planned:\n%s", out)
	}
}
