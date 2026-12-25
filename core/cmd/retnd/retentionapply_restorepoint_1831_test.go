package main

import (
	"strings"
	"testing"

	"github.com/retnd/retnd/core/service"
)

func TestIssue1831_PrintRetentionPlanSaysWhichRestorePointIsReadAndWhichCopyWasSetAside(t *testing.T) {
	plan := service.RetentionPlan{
		BackupSetID:      "production/postgres-primary",
		PlanID:           "retplan_1",
		RestorePointRead: "Before the first delete, new.dump is read in full.",
		SetAside:         []string{"new.dump"},
		Verdicts:         []service.RetentionArtifactVerdict{{Artifact: "old.dump", Action: "KEEP"}},
	}

	out := captureStdout(t, func() { printRetentionPlan("about to apply", plan) })

	if !strings.Contains(out, "Before the first delete, new.dump is read in full.") {
		t.Errorf("the printed plan does not say which restore point is read:\n%s", out)
	}
	if !strings.Contains(out, "set aside") || !strings.Contains(out, "new.dump") {
		t.Errorf("the printed plan does not name the copy set aside:\n%s", out)
	}
}

func TestIssue1831_PrintRetentionPlanSaysNothingExtraWhenThereIsNothingToSay(t *testing.T) {
	plan := service.RetentionPlan{
		BackupSetID: "production/postgres-primary",
		PlanID:      "retplan_1",
		Verdicts:    []service.RetentionArtifactVerdict{{Artifact: "old.dump", Action: "KEEP"}},
	}

	out := captureStdout(t, func() { printRetentionPlan("applied", plan) })

	if strings.Contains(out, "set aside") || strings.Contains(out, "read in full") {
		t.Errorf("the printed plan says something about a read that did not happen:\n%s", out)
	}
}
