package main

// Issue #1699: retention.selection on the command line. The writes have to
// keep it (a policy file that says additional is written as additional),
// the reads have to say it, and a preview under additional prints each
// tier's slots and, for a released backup, the backup that took its slot.

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/config"
)

const additionalTiersBlock = "" +
	"  selection: additional\n" +
	"  tiers:\n" +
	"    - {name: daily, granularity: day, keep: 7}\n" +
	"    - {name: weekly, granularity: week, keep: 5}\n" +
	"    - {name: monthly, granularity: month, keep: 12}\n"

// writeAdditionalTestConfig is writeTestConfig with the deployment's
// policy written as the 7/5/12 additional chain.
func writeAdditionalTestConfig(t *testing.T) string {
	t.Helper()
	return withDeploymentRetention(t, writeTestConfig(t), additionalTiersBlock)
}

func withDeploymentRetention(t *testing.T, configPath, block string) string {
	t.Helper()
	raw := readFile(t, configPath)
	const anchor = "retention:\n  timezone: UTC\n  week_starts_on: monday\n"
	if !strings.Contains(raw, anchor) {
		t.Fatalf("the fixture's retention block did not match; this helper is out of date:\n%s", raw)
	}
	if err := os.WriteFile(configPath, []byte(strings.Replace(raw, anchor, anchor+block, 1)), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	return configPath
}

func loadSelections(t *testing.T, configPath string) (deployment string, sets map[string]string) {
	t.Helper()
	cfg, err := config.Load(configPath)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	sets = map[string]string{}
	for _, src := range cfg.Sources {
		for _, bs := range src.BackupSets {
			if bs.RetentionConfig != nil {
				sets[src.Name+"/"+bs.Name] = bs.RetentionConfig.Selection
			}
		}
	}
	return cfg.Retention.Selection, sets
}

func writePolicy(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "policy.yaml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	return path
}

const additionalPolicy = "selection: additional\n" +
	"tiers:\n" +
	"  - {name: daily, granularity: day, keep: 7}\n" +
	"  - {name: weekly, granularity: week, keep: 5}\n" +
	"  - {name: monthly, granularity: month, keep: 12}\n"

const overlappingTiersPolicy = "tiers:\n" +
	"  - {name: daily, granularity: day, keep: 7}\n" +
	"  - {name: weekly, granularity: week, keep: 5}\n" +
	"  - {name: monthly, granularity: month, keep: 12}\n"

func TestRun_BackupSetRetentionPolicyFileKeepsSelection_1699(t *testing.T) {
	configPath := writeTestConfigWithDeploymentPolicy(t)
	out := captureStdout(t, func() {
		if got := run(retentionArgs(configPath, "--policy-file", writePolicy(t, additionalPolicy))); got != 0 {
			t.Fatalf("backup-set retention --policy-file = %d, want 0", got)
		}
	})
	if _, sets := loadSelections(t, configPath); sets[cliSet] != config.RetentionSelectionAdditional {
		t.Fatalf("a policy file saying selection: additional was written as %q", sets[cliSet])
	}
	if !strings.Contains(out, "selection: additional") {
		t.Errorf("the write's answer does not say the set's chain counts additionally:\n%s", out)
	}
}

func TestRun_BackupSetRetentionSelectionFlagBesideAPolicyFile_1699(t *testing.T) {
	configPath := writeTestConfigWithDeploymentPolicy(t)
	captureStdout(t, func() {
		if got := run(retentionArgs(configPath, "--policy-file", writePolicy(t, overlappingTiersPolicy), "--selection", "additional")); got != 0 {
			t.Fatalf("backup-set retention --policy-file --selection additional = %d, want 0", got)
		}
	})
	if _, sets := loadSelections(t, configPath); sets[cliSet] != config.RetentionSelectionAdditional {
		t.Fatalf("--selection additional beside a policy file was written as %q", sets[cliSet])
	}
}

func TestRun_BackupSetRetentionRefusesAdditionalBesideTheScalars_1699(t *testing.T) {
	configPath := writeTestConfigWithDeploymentPolicy(t)
	var code int
	captureStdout(t, func() {
		code = run(retentionArgs(configPath, "--selection", "additional", "--daily-days", "7", "--weekly-months", "3", "--monthly-months", "12"))
	})
	if code == 0 {
		t.Fatal("--selection additional beside the three scalars was accepted; weekly_months is a window in months, not a number of weekly backups")
	}
	if _, sets := loadSelections(t, configPath); sets[cliSet] != "" {
		t.Fatalf("a refused write still changed the file: %q", sets[cliSet])
	}
}

func TestRun_SettingsPatchPolicyFileKeepsSelection_1699(t *testing.T) {
	configPath := writeTestConfig(t)
	captureStdout(t, func() {
		if got := run([]string{"settings", "--config", configPath, "patch", "--policy-file", writePolicy(t, additionalPolicy)}); got != 0 {
			t.Fatalf("settings patch --policy-file = %d, want 0", got)
		}
	})
	if deployment, _ := loadSelections(t, configPath); deployment != config.RetentionSelectionAdditional {
		t.Fatalf("a policy file saying selection: additional was written to the deployment as %q", deployment)
	}
}

func TestRun_SettingsPatchSelectionSwitchesTheModeAndKeepsTheChain_1699(t *testing.T) {
	configPath := withDeploymentRetention(t, writeTestConfig(t), "  tiers:\n"+
		"    - {name: daily, granularity: day, keep: 7}\n"+
		"    - {name: weekly, granularity: week, keep: 5}\n"+
		"    - {name: monthly, granularity: month, keep: 12}\n")
	captureStdout(t, func() {
		if got := run([]string{"settings", "--config", configPath, "patch", "--selection", "additional"}); got != 0 {
			t.Fatalf("settings patch --selection additional = %d, want 0", got)
		}
	})
	if deployment, _ := loadSelections(t, configPath); deployment != config.RetentionSelectionAdditional {
		t.Fatalf("settings patch --selection additional wrote %q", deployment)
	}
	out := captureStdout(t, func() {
		if got := run([]string{"settings", "--config", configPath}); got != 0 {
			t.Fatalf("settings = %d", got)
		}
	})
	if !strings.Contains(out, "selection: additional") {
		t.Errorf("settings does not report the selection:\n%s", out)
	}
	if !strings.Contains(out, "name=weekly granularity=week keep=5") {
		t.Errorf("switching the selection lost the chain:\n%s", out)
	}
}

var (
	dailySlotLine  = regexp.MustCompile(`\n\s+DAILY\s+1\s+\d{4}-\d{2}-\d{2}\s+backup\.dump\n`)
	weeklyEmptyRow = regexp.MustCompile(`\n\s+WEEKLY\s+1\s+-\s+\(empty\)\n`)
)

func TestRun_RetentionUnderAdditionalPrintsEachTiersSlots_1699(t *testing.T) {
	configPath := writeAdditionalTestConfig(t)
	if got := run([]string{"run", "--config", configPath}); got != 0 {
		t.Fatalf("run: %d, want 0", got)
	}
	out := captureStdout(t, func() {
		if got := run([]string{"retention", "--config", configPath}); got != 0 {
			t.Fatalf("retention: %d, want 0", got)
		}
	})
	if !strings.Contains(out, "slots (selection: additional") {
		t.Errorf("a preview under additional does not print the slots:\n%s", out)
	}
	if !dailySlotLine.MatchString(out) {
		t.Errorf("daily slot 1 is not backup.dump:\n%s", out)
	}
	if !weeklyEmptyRow.MatchString(out) {
		t.Errorf("an empty weekly slot is not printed as one:\n%s", out)
	}
}

func TestRun_RetentionUnderOverlappingPrintsNoSlots_1699(t *testing.T) {
	configPath := writeTestConfig(t)
	if got := run([]string{"run", "--config", configPath}); got != 0 {
		t.Fatalf("run: %d, want 0", got)
	}
	out := captureStdout(t, func() {
		if got := run([]string{"retention", "--config", configPath}); got != 0 {
			t.Fatalf("retention: %d, want 0", got)
		}
	})
	if strings.Contains(out, "slots (") {
		t.Errorf("an overlapping preview grew a slots section, which the pinned black-box output does not have:\n%s", out)
	}
}

func TestRun_RetentionWhatIfSwitchingToAdditional_1699(t *testing.T) {
	configPath := writeTestConfig(t)
	if got := run([]string{"run", "--config", configPath}); got != 0 {
		t.Fatalf("run: %d, want 0", got)
	}
	out := captureStdout(t, func() {
		args := []string{"retention", "--config", configPath, "--selection", "additional",
			"--tier", "daily:day:7", "--tier", "weekly:week:5", "--tier", "monthly:month:12"}
		if got := run(args); got != 0 {
			t.Fatalf("retention --selection additional: %d, want 0", got)
		}
	})
	if !strings.Contains(out, "what-if: switching from overlapping to additional") {
		t.Errorf("the what-if does not say what switching would change:\n%s", out)
	}
	if !strings.Contains(out, "0 backup(s) kept today would become delete candidates") {
		t.Errorf("the what-if does not count what would be released:\n%s", out)
	}
	if !dailySlotLine.MatchString(out) {
		t.Errorf("the what-if does not print the slots it would hold:\n%s", out)
	}
	if deployment, _ := loadSelections(t, configPath); deployment != "" {
		t.Errorf("a what-if wrote the selection to the file: %q", deployment)
	}
}

func TestRun_SnapshotRetentionUnderAdditionalPrintsSlotsAndTheDisplacingRun_1699(t *testing.T) {
	configPath := aDeploymentWithARepository(t)
	withDeploymentRetention(t, configPath, "  selection: additional\n"+
		"  tiers:\n"+
		"    - {name: daily, granularity: day, keep: 1}\n"+
		"    - {name: weekly, granularity: week, keep: 1}\n")
	// Monday 2026-09-28 to Wednesday 2026-09-30: daily holds the 30th,
	// the week of the 28th is daily's already, and the week before has
	// nothing, so weekly is empty. The seeded runs have no manifest in the
	// repository, so the set-wide guard refuses every delete here; the
	// slots are what this case is about.
	seedSucceededSnapshot(t, configPath, "run_a", "k1aaaa", time.Date(2026, 9, 28, 3, 0, 0, 0, time.UTC))
	seedSucceededSnapshot(t, configPath, "run_b", "k2bbbb", time.Date(2026, 9, 29, 3, 0, 0, 0, time.UTC))
	seedSucceededSnapshot(t, configPath, "run_c", "k3cccc", time.Date(2026, 9, 30, 3, 0, 0, 0, time.UTC))

	out, code := cliJSON(t, "snapshot", "retention", "--config", configPath, incSet)
	if code != exitOK {
		t.Fatalf("snapshot retention: %d\n%s", code, out)
	}
	if !strings.Contains(out, "slots (selection: additional") {
		t.Errorf("a snapshot preview under additional does not print the slots:\n%s", out)
	}
	if !regexp.MustCompile(`\n\s+DAILY\s+1\s+2026-09-30\s+run_c\b`).MatchString(out) {
		t.Errorf("daily slot 1 is not run_c:\n%s", out)
	}
	if !regexp.MustCompile(`\n\s+WEEKLY\s+1\s+-\s+\(empty\)\n`).MatchString(out) {
		t.Errorf("the empty weekly slot is not printed:\n%s", out)
	}
}
