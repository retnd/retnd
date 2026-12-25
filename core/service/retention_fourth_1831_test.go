package service

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

func placedRig(t *testing.T, offsite, dropLocal bool) (*backgroundApplyRig, model.ArtifactID) {
	t.Helper()
	r := newBackgroundApplyRig(t)
	n := int64(11)
	var id model.ArtifactID
	place := func(name string, u state.PlacementUpdate) {
		id, _ = model.NewArtifactID(r.bs.ID, name)
		rec, err := r.j.Get(r.ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		u.Size, u.Hash, u.HashAlg = &n, rec.LocalHash, "sha256"
		if _, err := r.j.RecordTransition(r.ctx, state.Transition{Artifact: id, Key: "placed-" + name + u.Medium + u.Status, From: rec.State, To: rec.State, OccurredAt: rec.UpdatedAt, Placement: &u}); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"old.dump", "new.dump"} {
		place(name, state.PlacementUpdate{Medium: state.MediumLocal, Location: filepath.Join(r.bs.LocalPath, name), Status: state.PlacementActive})
	}
	if offsite {
		at := time.Now().Add(-time.Hour)
		place("new.dump", state.PlacementUpdate{Medium: "offsite", Location: "k/new.dump", VerificationClass: state.VerificationContent, VerifiedAt: &at, Status: state.PlacementActive})
	}
	if dropLocal {
		place("new.dump", state.PlacementUpdate{Medium: state.MediumLocal, Location: filepath.Join(r.bs.LocalPath, "new.dump"), Status: state.PlacementGone})
	}
	fresh, err := r.svc.PreviewRetention(r.ctx, r.bs.ID.Source, r.bs.ID.Set)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("plan deletes %d", fresh.DeleteCount)
	r.planID = fresh.PlanID
	return r, id
}

func badScrub(t *testing.T, r *backgroundApplyRig, id model.ArtifactID, medium string, verdict state.ScrubVerdict) {
	t.Helper()
	c := state.CopyScrub{Artifact: id, Medium: medium, Verdict: verdict, Reason: "input/output error", At: time.Now(), NextDue: time.Now().Add(time.Hour), Duration: time.Second}
	if verdict == state.ScrubFailed {
		c.Class = state.VerificationContent
	}
	if err := r.j.RecordCopyScrub(r.ctx, c); err != nil {
		t.Fatal(err)
	}
}

func TestIssue1831_AScrubThatFindsTheRestorePointBadAroundTheReadStopsTheDeletes(t *testing.T) {
	for _, when := range []string{"during the read", "after the read, before the lock"} {
		for _, verdict := range []state.ScrubVerdict{state.ScrubCouldNotComplete, state.ScrubFailed} {
			t.Run(when+"/"+string(verdict), func(t *testing.T) {
				r, id := placedRig(t, verdict == state.ScrubFailed, false)
				done := r.applyAsync()
				r.waitForTheRead(t)
				if when == "during the read" {
					badScrub(t, r, id, state.MediumLocal, verdict)
					r.gate.free()
				} else {
					r.svc.runOnce.Lock()
					r.gate.free()
					time.Sleep(500 * time.Millisecond)
					badScrub(t, r, id, state.MediumLocal, verdict)
					r.svc.runOnce.Unlock()
				}
				t.Logf("apply: %v", awaitApply(t, done))
				rec, _ := r.j.Get(r.ctx, id)
				p, _ := rec.LocalPlacement()
				t.Logf("restore point %s, local copy %s", rec.State, p.AssuranceState)
				r.requireOldDump(t, true)
			})
		}
	}
}

func TestIssue1831_AMediumRestorePointWhoseLaterCheckFailsWhileTheApplyWaitsStopsTheDeletes(t *testing.T) {
	for _, verdict := range []state.ScrubVerdict{state.ScrubCouldNotComplete, state.ScrubFailed} {
		t.Run(string(verdict), func(t *testing.T) {
			r, id := placedRig(t, true, true)
			r.gate.free()
			req := r.request()
			req.Detach = true
			started := make(chan struct{})
			r.svc.retentionMu.Lock()
			done := make(chan error, 1)
			go func() { close(started); _, err := r.svc.ApplyRetentionPlan(r.ctx, req); done <- err }()
			<-started
			badScrub(t, r, id, "offsite", verdict)
			r.svc.retentionMu.Unlock()
			t.Logf("apply: %v", awaitApply(t, done))
			time.Sleep(time.Second)
			r.requireOldDump(t, true)
		})
	}
}
