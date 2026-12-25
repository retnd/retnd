package reconcile

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/lifecycle"
	"github.com/retnd/retnd/core/internal/state"
)

func TestIssue1831_AnEarlierReadIsNotReusedOnceACheckOfTheCopyReportedBadNewsSinceItStarted(t *testing.T) {
	no, yes := false, true
	validatorHash := strings.Repeat("ab", 32)
	rows := []struct {
		name   string
		record func(t *testing.T, rig *metadataRig, copy state.CopyRef, at time.Time)
		reuse  bool
	}{
		{"scrub could not complete", func(t *testing.T, rig *metadataRig, c state.CopyRef, at time.Time) {
			scrub(t, rig, state.CopyScrub{Artifact: c.Artifact, Medium: c.Medium, Verdict: state.ScrubCouldNotComplete, Reason: "input/output error", At: at, NextDue: at.Add(time.Hour), Duration: time.Second})
		}, false},
		{"scrub failed", func(t *testing.T, rig *metadataRig, c state.CopyRef, at time.Time) {
			scrub(t, rig, state.CopyScrub{Artifact: c.Artifact, Medium: c.Medium, Verdict: state.ScrubFailed, Class: state.VerificationContent, Reason: "hash differs", At: at, NextDue: at.Add(time.Hour), Duration: time.Second})
		}, false},
		{"recovery digest mismatch", func(t *testing.T, rig *metadataRig, c state.CopyRef, at time.Time) {
			recovery(t, rig, state.RecoveryTest{Copy: c, State: state.RecoveryFailed, DigestMatched: &no, Reason: "digest differs", At: at, NextDue: at.Add(time.Hour), Duration: time.Second, CleanupState: state.RecoveryCleanupRemoved})
		}, false},
		{"recovery validator refuses", func(t *testing.T, rig *metadataRig, c state.CopyRef, at time.Time) {
			recovery(t, rig, state.RecoveryTest{Copy: c, State: state.RecoveryFailed, DigestMatched: &yes, ValidatorID: "pg", ValidatorHash: validatorHash, Termination: state.RecoveryTerminationExited, Reason: "validator exited 3", At: at, NextDue: at.Add(time.Hour), Duration: time.Second, CleanupState: state.RecoveryCleanupRemoved})
		}, false},
		{"recovery could not complete", func(t *testing.T, rig *metadataRig, c state.CopyRef, at time.Time) {
			recovery(t, rig, state.RecoveryTest{Copy: c, State: state.RecoveryCouldNotComplete, Reason: "input/output error", At: at, NextDue: at.Add(time.Hour), Duration: time.Second, CleanupState: state.RecoveryCleanupRemoved})
		}, false},
		{"scrub passed", func(t *testing.T, rig *metadataRig, c state.CopyRef, at time.Time) {
			n := int64(64 << 10)
			scrub(t, rig, state.CopyScrub{Artifact: c.Artifact, Medium: c.Medium, Verdict: state.ScrubPassed, Class: state.VerificationContent, At: at, NextDue: at.Add(time.Hour), BytesRead: &n, Duration: time.Second})
		}, true},
		{"recovery passed", func(t *testing.T, rig *metadataRig, c state.CopyRef, at time.Time) {
			recovery(t, rig, state.RecoveryTest{Copy: c, State: state.RecoveryPassed, DigestMatched: &yes, ValidatorID: "pg", ValidatorHash: validatorHash, Termination: state.RecoveryTerminationExited, At: at, NextDue: at.Add(time.Hour), Duration: time.Second, CleanupState: state.RecoveryCleanupRemoved})
		}, true},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			rig := newMetadataRig(t, lifecycle.Complete, "a.dump")
			ctx := context.Background()
			artifact := rig.order[0]
			rec, err := rig.journal.Get(ctx, artifact)
			if err != nil {
				t.Fatal(err)
			}
			size := int64(64 << 10)
			if _, err := rig.journal.RecordTransition(ctx, state.Transition{Artifact: artifact, Key: "placed-a", From: rec.State, To: rec.State, OccurredAt: rec.UpdatedAt,
				Placement: &state.PlacementUpdate{Medium: state.MediumLocal, Location: rig.paths[artifact], Size: &size, Hash: rec.LocalHash, HashAlg: "sha256", Status: state.PlacementActive}}); err != nil {
				t.Fatal(err)
			}
			if rec, err = rig.journal.Get(ctx, artifact); err != nil {
				t.Fatal(err)
			}
			reading, err := ReadBeforeDelete(ctx, rig.deps, rec)
			if err != nil {
				t.Fatal(err)
			}
			readBefore := rig.fs.total()

			row.record(t, rig, state.CopyRef{Artifact: artifact, Medium: state.MediumLocal}, rig.deps.Now().Add(time.Minute))
			if rec, err = rig.journal.Get(ctx, artifact); err != nil {
				t.Fatal(err)
			}
			deps := rig.deps
			deps.Prior = &reading
			if _, _, err := ConfirmBeforeDelete(ctx, deps, testSource, rec); err != nil {
				t.Fatal(err)
			}
			reused := rig.fs.total() == readBefore
			if reused != row.reuse {
				t.Errorf("the earlier read was reused = %v, want %v", reused, row.reuse)
			}
		})
	}
}

func scrub(t *testing.T, rig *metadataRig, c state.CopyScrub) {
	t.Helper()
	if err := rig.journal.RecordCopyScrub(context.Background(), c); err != nil {
		t.Fatal(err)
	}
}

func recovery(t *testing.T, rig *metadataRig, r state.RecoveryTest) {
	t.Helper()
	if err := rig.journal.RecordRecoveryTest(context.Background(), r); err != nil {
		t.Fatal(err)
	}
}
