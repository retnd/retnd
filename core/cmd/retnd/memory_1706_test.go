package main

import (
	"strings"
	"testing"
)

func TestMemoryCost_1706_TheEngineFlagSaysWhatTheIncrementalEngineNeeds(t *testing.T) {
	flag := declareBackupSetFlags().fs.Lookup("engine")
	if flag == nil {
		t.Fatal("backup-set has no --engine flag")
	}
	for _, want := range []string{"250 MiB of memory", "0.7 KiB for every file and directory"} {
		if !strings.Contains(flag.Usage, want) {
			t.Errorf("--engine says %q, which does not name %q", flag.Usage, want)
		}
	}
}

func TestMemoryCost_1706_ATwinPlanSaysWhatTheFirstRunNeedsInMemory(t *testing.T) {
	configPath := aDeploymentToTwin1704(t)

	code, stdout, stderr := runCapturing1704(t, twinArgs1704(configPath))
	if code != exitOK {
		t.Fatalf("backup-set twin exited %d, want %d\nstderr: %s", code, exitOK, stderr)
	}
	if !strings.Contains(stdout, "needs about 250 MiB of memory plus 0.7 KiB for every file and directory in the tree") {
		t.Errorf("the plan does not say what the incremental set needs in memory:\n%s", stdout)
	}
}
