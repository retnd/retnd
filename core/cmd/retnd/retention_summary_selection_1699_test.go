package main

import (
	"regexp"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/internal/app"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/retention"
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

// The CLI what-if test has one backup, so it can only show zeros. This
// gives printSelectionWhatIf a case where switching releases two backups
// and keeps one that is not kept today, and checks both counts land.
func TestPrintSelectionWhatIfCountsWhatSwitchingReleasesAndKeeps_1699(t *testing.T) {
	id := func(name string) model.ArtifactID { return model.ArtifactID{Name: name} }
	before := app.RetentionSetReport{
		Retention: config.Retention{},
		Verdicts: []retention.GFSVerdict{
			{Artifact: id("a"), Keep: true},
			{Artifact: id("b"), Keep: true},
			{Artifact: id("c"), Keep: false},
			{Artifact: id("d"), Keep: true},
		},
	}
	after := app.RetentionSetReport{
		Retention: config.Retention{Selection: config.RetentionSelectionAdditional},
		Verdicts: []retention.GFSVerdict{
			{Artifact: id("a"), Keep: true},
			{Artifact: id("b"), Keep: false},
			{Artifact: id("c"), Keep: true},
			{Artifact: id("d"), Keep: false},
		},
	}
	out := captureStdout(t, func() { printSelectionWhatIf(before, after) })
	want := "what-if: switching from overlapping to additional, 2 backup(s) kept today would become delete candidates, and 1 not kept today would be kept"
	if !strings.Contains(out, want) {
		t.Errorf("the what-if miscounts a switch that releases two and keeps one.\nwant %q\ngot %s", want, out)
	}
}
