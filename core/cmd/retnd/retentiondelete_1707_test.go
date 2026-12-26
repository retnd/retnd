package main

import (
	"os"
	"path/filepath"
	"testing"
)

func applyRetention1707(t *testing.T, f retentionApplyFixture) {
	t.Helper()
	var code int
	out := captureStdout(t, func() {
		code = run([]string{"retention", "--config", f.configPath, "apply", f.set.String(), "--acknowledge"})
	})
	if code != 0 {
		t.Fatalf("retention apply: %d\n%s", code, out)
	}
}

func checkSetAfter1707(t *testing.T, f retentionApplyFixture, how string) {
	t.Helper()
	captureStderr(t, func() {
		captureStdout(t, func() {
			switch how {
			case "scrub":
				run([]string{"scrub", "--config", f.configPath, f.set.String()})
			case "cycle":
				run([]string{"run", "--config", f.configPath})
			case "validate":
				for _, n := range []string{"today.dump", "forty-days-old.dump", "four-hundred-days-old.dump", "kept-by-hand.dump"} {
					run([]string{"validate", "--config", f.configPath, f.set.String() + "/" + n})
				}
			}
		})
	})
}

func TestRetentionDeletedFilesStayCompleteAndAHandRemovedOneReadsLost_1707(t *testing.T) {
	for _, how := range []string{"scrub", "cycle", "validate"} {
		t.Run(how, func(t *testing.T) {
			f := writeRetentionApplyConfig(t)
			seedHashed1707(t, f, "today.dump", 0, "inside the daily window")
			seedHashed1707(t, f, "kept-by-hand.dump", 1, "inside the daily window too")
			seedHashed1707(t, f, "forty-days-old.dump", 40, "outside every window")
			seedHashed1707(t, f, "four-hundred-days-old.dump", 400, "outside every window as well")

			applyRetention1707(t, f)
			for _, n := range []string{"forty-days-old.dump", "four-hundred-days-old.dump"} {
				if _, err := os.Stat(filepath.Join(f.localDir, n)); !os.IsNotExist(err) {
					t.Fatalf("%s should have been deleted by the apply: %v", n, err)
				}
			}
			if err := os.Remove(filepath.Join(f.localDir, "kept-by-hand.dump")); err != nil {
				t.Fatal(err)
			}

			checkSetAfter1707(t, f, how)

			for _, n := range []string{"forty-days-old.dump", "four-hundred-days-old.dump"} {
				if got := stateOf1707(t, f, n); got != "COMPLETE" {
					t.Errorf("%s was deleted on purpose by retention and reads %s after a %s, want COMPLETE", n, got, how)
				}
			}
			if got := stateOf1707(t, f, "today.dump"); got != "COMPLETE" {
				t.Errorf("today.dump reads %s, want COMPLETE", got)
			}
			if how != "validate" {
				if got := stateOf1707(t, f, "kept-by-hand.dump"); got != "QUARANTINED_LOST" {
					t.Errorf("kept-by-hand.dump was removed by hand and reads %s after a %s, want QUARANTINED_LOST", got, how)
				}
			}
		})
	}
}
