package main

import (
	"strings"
	"testing"
)

func TestRun_SnapshotRetentionApplyRefusesWithoutTheAcknowledgement_1699(t *testing.T) {
	f := writeRetentionApplyConfig(t)

	var code int
	stderr := captureStderr(t, func() {
		code = run([]string{"snapshot", "retention", "--config", f.configPath, "apply", "production/uploads-tree"})
	})
	if code != exitUsage {
		t.Fatalf("snapshot retention apply without --acknowledge: %d, want %d", code, exitUsage)
	}
	if !strings.Contains(stderr, "--acknowledge") || !strings.Contains(stderr, "delete") {
		t.Errorf("the refusal has to name the flag and say what it consents to.\ngot: %s", stderr)
	}
}

func TestRun_SnapshotRetentionApplyRefusesTheWrongOperandShape_1699(t *testing.T) {
	f := writeRetentionApplyConfig(t)
	for _, args := range [][]string{
		{"snapshot", "retention", "--config", f.configPath, "apply", "--acknowledge"},
		{"snapshot", "retention", "--config", f.configPath, "apply", "not-an-id", "--acknowledge"},
		{"snapshot", "retention", "--config", f.configPath, "apply", "production/a", "production/b", "--acknowledge"},
	} {
		if got := run(args); got != exitUsage {
			t.Errorf("run(%v) = %d, want %d", args, got, exitUsage)
		}
	}
}

func TestRun_SnapshotRetentionApplyOnAnArtifactSetRefusesAndPrintsNoPlan_1699(t *testing.T) {
	f := writeRetentionApplyConfig(t)
	f.seed(t, "forty-days-old.dump", 40, "outside every window")
	before := f.localTree(t)

	var code int
	var stderr string
	stdout := captureStdout(t, func() {
		stderr = captureStderr(t, func() {
			code = run([]string{"snapshot", "retention", "--config", f.configPath, "apply", f.set.String(), "--acknowledge"})
		})
	})
	if code != exitFailure {
		t.Fatalf("snapshot retention apply on an artifact set: %d, want %d", code, exitFailure)
	}
	if strings.Contains(stdout, "snapplan_") {
		t.Errorf("a plan was printed for a set that stores no snapshots:\n%s", stdout)
	}
	if !strings.Contains(stderr, "incremental") {
		t.Errorf("the refusal does not say why no snapshot retention can run here.\ngot: %s", stderr)
	}
	if got := namesOf(f.localTree(t)); !equalNames(got, namesOf(before)) {
		t.Errorf("the backup set changed under a refused apply: it was %v and is now %v", namesOf(before), got)
	}
}

func TestUsage_ListsSnapshotRetentionApply_1699(t *testing.T) {
	out := captureStderr(t, usage)
	if !strings.Contains(out, "snapshot retention apply ") {
		t.Error("usage() does not list \"snapshot retention apply\"; an operator cannot discover the verb")
	}
}
