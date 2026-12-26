package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/health"
	"github.com/retnd/retnd/core/internal/lifecycle"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

type reusedWorld1707 struct {
	svc      *Service
	tr       *fakeTransport
	journal  *state.Journal
	bs       config.BackupSet
	artifact model.ArtifactID
}

func newReusedWorld1707(t *testing.T, readOnly, deleteFails bool) reusedWorld1707 {
	t.Helper()
	bs := testBackupSet(t, t.TempDir())
	bs.StaleAfter = mustParseDuration(t, "24h")
	bs.ReadOnly = readOnly
	tr := newFakeTransport()
	tr.put("backup.dump", "the first content", epoch.Unix())
	if deleteFails {
		tr.deleteErr = errors.New("the remote refuses the delete")
	}
	journal := openJournal(t)
	svc := New(testConfig(t, testSource("production", bs)), journal, tr, nil)
	svc.Now = fixedNow(epoch)
	svc.RunCycle(context.Background())
	artifact, err := model.NewArtifactID(bs.ID, "backup.dump")
	if err != nil {
		t.Fatal(err)
	}
	tr.deleteErr = nil
	return reusedWorld1707{svc: svc, tr: tr, journal: journal, bs: bs, artifact: artifact}
}

func (w reusedWorld1707) stateOf(t *testing.T) lifecycle.State {
	t.Helper()
	rec, err := w.journal.Get(context.Background(), w.artifact)
	if err != nil {
		t.Fatal(err)
	}
	return lifecycle.State(rec.State)
}

func (w reusedWorld1707) cycleAt(t *testing.T, at time.Time) {
	t.Helper()
	w.svc.Now = fixedNow(at)
	w.svc.RunCycle(context.Background())
}

func (w reusedWorld1707) deleteAndReuseTheName(t *testing.T) {
	t.Helper()
	deleteByRetention1707(t, w.journal, w.artifact)
	w.tr.put("backup.dump", "completely different, newer content", epoch.Add(time.Hour).Unix())
	w.cycleAt(t, epoch.Add(2*time.Hour))
}

func (w reusedWorld1707) healthState(t *testing.T) health.State {
	t.Helper()
	report, err := w.svc.BuildHealthReport(context.Background(), VersionInfo{})
	if err != nil {
		t.Fatal(err)
	}
	return report.BackupSets[0].State
}

func TestAReusedNameIsFlaggedFromTheRowsRealState_1707(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		readOnly, deleteFails bool
		before, after         lifecycle.State
	}{
		{"complete", false, false, lifecycle.Complete, lifecycle.QuarantinedLost},
		{"remote retained", true, false, lifecycle.RemoteRetained, lifecycle.Quarantined},
		{"remote delete pending", false, true, lifecycle.RemoteDeletePending, lifecycle.Quarantined},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newReusedWorld1707(t, tc.readOnly, tc.deleteFails)
			if got := w.stateOf(t); got != tc.before {
				t.Fatalf("precondition: state = %s, want %s", got, tc.before)
			}
			w.deleteAndReuseTheName(t)
			if got := w.stateOf(t); got != tc.after {
				t.Fatalf("state = %s, want %s: new content under a deleted name is not backed up", got, tc.after)
			}
			if got := w.healthState(t); got == health.Healthy {
				t.Fatalf("the set reads %s with data nobody backed up", got)
			}
		})
	}
}

func TestAFlaggedRowInAReadOnlySetCanBeRetriedAsOnMain_1707(t *testing.T) {
	w := newReusedWorld1707(t, true, false)
	w.deleteAndReuseTheName(t)
	if err := w.svc.RetryQuarantinedIngestion(context.Background(), w.artifact); err != nil {
		t.Fatalf("RetryQuarantinedIngestion = %v, want the retry to work as it does for any quarantined row", err)
	}
	if got := w.stateOf(t); got == lifecycle.Quarantined {
		t.Fatalf("state = %s after the retry", got)
	}
}

func TestAFlaggedRowClearsOnceAGoodListingNoLongerShowsTheName_1707(t *testing.T) {
	w := newReusedWorld1707(t, false, false)
	w.deleteAndReuseTheName(t)
	if got := w.stateOf(t); got != lifecycle.QuarantinedLost {
		t.Fatalf("precondition: state = %s, want QUARANTINED_LOST", got)
	}
	delete(w.tr.objects, "backup.dump")
	w.tr.put("renamed.dump", "completely different, newer content", epoch.Add(3*time.Hour).Unix())
	w.cycleAt(t, epoch.Add(4*time.Hour))

	if got := w.stateOf(t); got != lifecycle.Complete {
		t.Fatalf("state = %s, want COMPLETE: the name is gone from the source, so nothing is left unbacked under it", got)
	}
	if got := w.healthState(t); got != health.Healthy {
		t.Fatalf("the set reads %s after the rename, want HEALTHY", got)
	}
}

func TestAFailedListingNeverClearsAFlaggedRow_1707(t *testing.T) {
	w := newReusedWorld1707(t, false, false)
	w.deleteAndReuseTheName(t)
	delete(w.tr.objects, "backup.dump")
	w.tr.listErr = errors.New("the source cannot be listed")
	w.cycleAt(t, epoch.Add(4*time.Hour))
	if got := w.stateOf(t); got != lifecycle.QuarantinedLost {
		t.Fatalf("state = %s, want it left QUARANTINED_LOST: a failed listing says nothing about the name", got)
	}
}

func TestADeletedBackupDoesNotSupersedeAFailedOne_1707(t *testing.T) {
	failed := state.Record{Artifact: model.ArtifactID{Name: "a.dump"}, State: "FAILED", DiscoveredAt: epoch}
	deleted := state.Record{Artifact: model.ArtifactID{Name: "b.dump"}, State: "COMPLETE", DiscoveredAt: epoch.Add(time.Hour), DeletedByRetention: true}
	if newerGood(failed, deleted) {
		t.Fatal("a backup retention deleted was taken as the newer good backup that supersedes a failed one")
	}
	deleted.DeletedByRetention = false
	if !newerGood(failed, deleted) {
		t.Fatal("precondition: the same row alive supersedes the failed one")
	}
}

func TestAPartialListingNeverClearsAFlaggedRow_1707(t *testing.T) {
	bs := testBackupSet(t, t.TempDir())
	bs.StaleAfter = mustParseDuration(t, "24h")
	tr := newRefusingTransport()
	tr.put("backup.dump", "the first content", epoch.Unix())
	journal := openJournal(t)
	svc := New(testConfig(t, testSource("production", bs)), journal, tr, nil)
	svc.Now = fixedNow(epoch)
	svc.RunCycle(context.Background())
	artifact, err := model.NewArtifactID(bs.ID, "backup.dump")
	if err != nil {
		t.Fatal(err)
	}
	deleteByRetention1707(t, journal, artifact)
	tr.put("backup.dump", "completely different, newer content", epoch.Add(time.Hour).Unix())
	svc.Now = fixedNow(epoch.Add(2 * time.Hour))
	svc.RunCycle(context.Background())

	delete(tr.objects, "backup.dump")
	tr.put("renamed.dump", "completely different, newer content", epoch.Add(3*time.Hour).Unix())
	tr.statRefused["renamed.dump"] = true
	svc.Now = fixedNow(epoch.Add(4 * time.Hour))
	svc.RunCycle(context.Background())

	rec, err := journal.Get(context.Background(), artifact)
	if err != nil {
		t.Fatal(err)
	}
	if lifecycle.State(rec.State) != lifecycle.QuarantinedLost {
		t.Fatalf("state = %s, want it left QUARANTINED_LOST: a listing with an object it could not read is partial", rec.State)
	}
}
