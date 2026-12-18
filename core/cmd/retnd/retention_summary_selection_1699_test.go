package main

import (
	"regexp"
	"testing"
)

// A set with its own policy gets a one-line summary of that policy over its
// verdicts. Under additional the same tiers decide differently, so the line
// names the selection; under overlapping it stays exactly as the pinned
// black-box output has it (#1699 review).

func TestRun_RetentionSummaryNamesAnOverridesAdditionalSelection_1699(t *testing.T) {
	configPath := writeTestConfigWithDeploymentPolicy(t)
	captureStdout(t, func() {
		if got := run(retentionArgs(configPath, "--policy-file", writePolicy(t, additionalPolicy))); got != 0 {
			t.Fatalf("backup-set retention --policy-file = %d, want 0", got)
		}
	})
	if got := run([]string{"run", "--config", configPath}); got != 0 {
		t.Fatalf("run: %d, want 0", got)
	}
	out := captureStdout(t, func() {
		if got := run([]string{"retention", "--config", configPath}); got != 0 {
			t.Fatalf("retention: %d, want 0", got)
		}
	})
	want := regexp.MustCompile(`own policy: tiers=\[daily/7 weekly/5 monthly/12\] timezone=\S+ selection=additional\)`)
	if !want.MatchString(out) {
		t.Errorf("the summary of a set's own additional policy does not name the selection:\n%s", out)
	}
}

func TestRun_RetentionSummaryOfAnOverlappingOverrideIsUnchanged_1699(t *testing.T) {
	configPath := writeTestConfigWithDeploymentPolicy(t)
	captureStdout(t, func() {
		if got := run(retentionArgs(configPath, "--policy-file", writePolicy(t, overlappingTiersPolicy))); got != 0 {
			t.Fatalf("backup-set retention --policy-file = %d, want 0", got)
		}
	})
	if got := run([]string{"run", "--config", configPath}); got != 0 {
		t.Fatalf("run: %d, want 0", got)
	}
	out := captureStdout(t, func() {
		if got := run([]string{"retention", "--config", configPath}); got != 0 {
			t.Fatalf("retention: %d, want 0", got)
		}
	})
	want := regexp.MustCompile(`own policy: tiers=\[daily/7 weekly/5 monthly/12\] timezone=\S+\)`)
	if !want.MatchString(out) {
		t.Errorf("the summary of an overlapping override changed shape:\n%s", out)
	}
}
