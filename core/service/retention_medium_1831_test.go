package service

import (
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

func (r *backgroundApplyRig) scrubSixth(t *testing.T, id model.ArtifactID, medium string, v state.ScrubVerdict, at time.Time) {
	t.Helper()
	c := state.CopyScrub{Artifact: id, Medium: medium, Verdict: v, At: at, NextDue: at.Add(time.Hour), Duration: time.Second}
	if v == state.ScrubPassed || v == state.ScrubFailed {
		c.Class = state.VerificationContent
	}
	if v == state.ScrubPassed {
		n := int64(11)
		c.BytesRead = &n
	} else {
		c.Reason = "input/output error"
	}
	if err := r.j.RecordCopyScrub(r.ctx, c); err != nil {
		t.Fatal(err)
	}
}

func (r *backgroundApplyRig) recoverSixth(t *testing.T, id model.ArtifactID, medium, st string, at time.Time) {
	t.Helper()
	yes, no := true, false
	rt := state.RecoveryTest{Copy: state.CopyRef{Artifact: id, Medium: medium}, State: st, At: at, NextDue: at.Add(time.Hour), Duration: time.Second}
	switch st {
	case state.RecoveryPassed:
		rt.DigestMatched, rt.ValidatorID, rt.ValidatorHash, rt.Termination, rt.CleanupState = &yes, "pg", strings.Repeat("ab", 32), state.RecoveryTerminationExited, state.RecoveryCleanupRemoved
	case state.RecoveryFailed:
		rt.DigestMatched, rt.Reason, rt.CleanupState = &no, "the bytes hash to something else", state.RecoveryCleanupRemoved
	default:
		rt.Reason = "no verdict"
	}
	if err := r.j.RecordRecoveryTest(r.ctx, rt); err != nil {
		t.Fatal(err)
	}
}

func (r *backgroundApplyRig) replan(t *testing.T) {
	t.Helper()
	fresh, err := r.svc.PreviewRetention(r.ctx, r.bs.ID.Source, r.bs.ID.Set)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("plan deletes %d", fresh.DeleteCount)
	r.planID = fresh.PlanID
}

func TestIssue1831_AMediumOnlyRestorePointWithBadNewsFromBeforeThePlanHoldsTheDeletes(t *testing.T) {
	for name, bad := range map[string]func(t *testing.T, r *backgroundApplyRig, id model.ArtifactID){
		"scrub could not complete": func(t *testing.T, r *backgroundApplyRig, id model.ArtifactID) {
			r.scrubSixth(t, id, "offsite", state.ScrubCouldNotComplete, time.Now())
		},
		"recovery digest mismatch": func(t *testing.T, r *backgroundApplyRig, id model.ArtifactID) {
			r.recoverSixth(t, id, "offsite", state.RecoveryFailed, time.Now())
		},
		"recovery could not complete": func(t *testing.T, r *backgroundApplyRig, id model.ArtifactID) {
			r.recoverSixth(t, id, "offsite", state.RecoveryCouldNotComplete, time.Now())
		},
	} {
		t.Run(name, func(t *testing.T) {
			r, id := placedRig(t, true, true)
			r.gate.free()
			bad(t, r, id)
			r.replan(t)
			preview, err := r.svc.PreviewRetention(r.ctx, r.bs.ID.Source, r.bs.ID.Set)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(preview.RestorePointRead, "can be deleted yet") {
				t.Errorf("the preview says %q, want it to say nothing can be deleted yet", preview.RestorePointRead)
			}
			t.Logf("apply: %v", awaitApply(t, r.applyAsync()))
			rec, _ := r.j.Get(r.ctx, id)
			t.Logf("restore point is %s", rec.State)
			r.requireOldDump(t, true)
		})
	}
}
