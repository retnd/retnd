package service

import (
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/state"
)

func TestIssue1831_ARecoveryTestOfTheRestorePointAroundTheReadStopsTheDeletesWhenItIsBad(t *testing.T) {
	no, yes := false, true
	cases := []struct {
		name string
		rt   state.RecoveryTest
		stop bool
	}{
		{"digest mismatch", state.RecoveryTest{State: state.RecoveryFailed, DigestMatched: &no, Reason: "the recovered bytes hash to something else"}, true},
		{"validator refuses it", state.RecoveryTest{State: state.RecoveryFailed, DigestMatched: &yes, ValidatorID: "pg", ValidatorHash: strings.Repeat("ab", 32), Termination: state.RecoveryTerminationExited, Reason: "validator exited 3"}, true},
		{"read error", state.RecoveryTest{State: state.RecoveryCouldNotComplete, Reason: "the copy could not be recovered to staging: input/output error"}, true},
		{"passed", state.RecoveryTest{State: state.RecoveryPassed, DigestMatched: &yes, ValidatorID: "pg", ValidatorHash: strings.Repeat("ab", 32), Termination: state.RecoveryTerminationExited}, false},
	}
	for _, when := range []string{"during the read", "before the lock"} {
		for _, tc := range cases {
			t.Run(when+"/"+tc.name, func(t *testing.T) {
				r, id := placedRig(t, false, false)
				rt := tc.rt
				rt.Copy = state.CopyRef{Artifact: id, Medium: state.MediumLocal}
				rt.At, rt.NextDue, rt.Duration = time.Now(), time.Now().Add(time.Hour), time.Second
				rt.CleanupState = state.RecoveryCleanupRemoved
				record := func() {
					if err := r.j.RecordRecoveryTest(r.ctx, rt); err != nil {
						t.Fatal(err)
					}
				}
				done := r.applyAsync()
				r.waitForTheRead(t)
				if when == "during the read" {
					record()
					r.gate.free()
				} else {
					r.svc.runOnce.Lock()
					r.gate.free()
					time.Sleep(500 * time.Millisecond)
					record()
					r.svc.runOnce.Unlock()
				}
				t.Logf("apply: %v", awaitApply(t, done))
				rec, _ := r.j.Get(r.ctx, id)
				p, _ := rec.LocalPlacement()
				t.Logf("restore point %s, assurance %q, recovery %s", rec.State, p.AssuranceState, p.RecoveryState)
				r.requireOldDump(t, tc.stop)
			})
		}
	}
}
