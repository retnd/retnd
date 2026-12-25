package service

import (
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/state"
)

func TestIssue1831_ARottenMediumCopyIsStillHeldAfterTheScheduledTestIsRefusedForCost(t *testing.T) {
	r, id := placedRig(t, true, true)
	r.gate.free()
	r.recoverSixth(t, id, "offsite", state.RecoveryFailed, time.Now().Add(-10*time.Minute))
	r.recoverSixth(t, id, "offsite", state.RecoveryRefusedForCost, time.Now())
	r.replan(t)
	t.Logf("apply: %v", awaitApply(t, r.applyAsync()))
	r.requireOldDump(t, true)
}

func TestIssue1831_AHealthyMediumCopyIsReleasedByAFullReadAlthoughItsRecoveryTestNeverCompletes(t *testing.T) {
	r, id := placedRig(t, true, true)
	r.gate.free()
	start := time.Now().Add(-20 * 24 * time.Hour)
	released := 0
	for h := 0; h < 20*24; h += 6 {
		tick := start.Add(time.Duration(h) * time.Hour)
		if err := r.j.RecordRecoveryTest(r.ctx, state.RecoveryTest{Copy: state.CopyRef{Artifact: id, Medium: "offsite"}, State: state.RecoveryCouldNotComplete,
			At: tick, NextDue: tick.Add(6 * time.Hour), Duration: time.Second, Reason: "the validator could not be run"}); err != nil {
			t.Fatal(err)
		}
		read := tick.Add(5 * time.Hour)
		r.scrubSixth(t, id, "offsite", state.ScrubPassed, read)
		rec, _ := r.j.Get(r.ctx, id)
		for _, p := range rec.Placements {
			if p.Medium == "offsite" {
				if at, bad := p.BadNewsAt(); !bad || !at.After(*p.ContentVerifiedAt) {
					released++
				}
			}
		}
	}
	t.Logf("released after %d of 80 full reads", released)
	r.replan(t)
	t.Logf("apply: %v", awaitApply(t, r.applyAsync()))
	r.requireOldDump(t, false)
}
