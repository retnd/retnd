package service

import (
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/localread"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

func (r *backgroundApplyRig) applyAsync() chan error {
	out := make(chan error, 1)
	go func() { _, err := r.svc.ApplyRetentionPlan(r.ctx, r.request()); out <- err }()
	return out
}

func awaitApply(t *testing.T, c chan error) error {
	t.Helper()
	select {
	case err := <-c:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("the apply never returned")
		return nil
	}
}

func TestIssue1831_AScrubOfACopyDuringTheReadIsNotAChangeOfThePlan(t *testing.T) {
	r := newBackgroundApplyRig(t)
	size := int64(11)
	var id model.ArtifactID
	for _, name := range []string{"old.dump", "new.dump"} {
		id, _ = model.NewArtifactID(r.bs.ID, name)
		rec, err := r.j.Get(r.ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.j.RecordTransition(r.ctx, state.Transition{Artifact: id, Key: "placed-" + name, From: rec.State, To: rec.State, OccurredAt: rec.UpdatedAt,
			Placement: &state.PlacementUpdate{Medium: state.MediumLocal, Location: filepath.Join(r.bs.LocalPath, name), Size: &size, Hash: rec.LocalHash, HashAlg: "sha256", Status: state.PlacementActive}}); err != nil {
			t.Fatal(err)
		}
	}
	fresh, err := r.svc.PreviewRetention(r.ctx, r.bs.ID.Source, r.bs.ID.Set)
	if err != nil {
		t.Fatal(err)
	}
	r.planID = fresh.PlanID
	done := r.applyAsync()
	r.waitForTheRead(t)
	if err := r.j.RecordCopyScrub(r.ctx, state.CopyScrub{Artifact: id, Medium: state.MediumLocal, Verdict: state.ScrubPassed,
		Class: state.VerificationContent, At: time.Now(), NextDue: time.Now().Add(24 * time.Hour), BytesRead: &size, Duration: time.Second}); err != nil {
		t.Fatal(err)
	}
	r.gate.free()

	if err := awaitApply(t, done); err != nil {
		t.Errorf("a scrub that found a copy good while the restore point was read made the apply end with: %v", err)
	}
	r.requireOldDump(t, false)
}

type lockWatchFS struct {
	mu     sync.Mutex
	svc    *BackupService
	broken string
	opens  map[string][]string
}

func (l *lockWatchFS) Open(path string) (localread.File, error) {
	free := l.svc.runOnce.TryLock()
	if free {
		l.svc.runOnce.Unlock()
	}
	name := filepath.Base(path)
	l.mu.Lock()
	word := "lock held"
	if free {
		word = "lock free"
	}
	l.opens[name] = append(l.opens[name], word)
	l.mu.Unlock()
	if name == l.broken {
		return nil, &fs.PathError{Op: "read", Path: path, Err: syscall.EIO}
	}
	return os.Open(path)
}

func (l *lockWatchFS) Stat(path string) (fs.FileInfo, error) { return os.Stat(path) }

func TestIssue1831_EveryReadOfARestorePointHappensOutsideTheCycleLock(t *testing.T) {
	for _, kind := range []string{"good", "rotten", "unreadable"} {
		t.Run(kind, func(t *testing.T) {
			r := newBackgroundApplyRig(t)
			r.gate.free()
			seedHashedArtifact(t, r.ctx, r.j, r.bs, "newest.dump", r.at.Add(2*time.Hour), "newest payload")
			watch := &lockWatchFS{svc: r.svc, opens: map[string][]string{}}
			switch kind {
			case "rotten":
				if err := os.WriteFile(filepath.Join(r.bs.LocalPath, "newest.dump"), []byte("newest PAYLOAD"), 0o644); err != nil {
					t.Fatal(err)
				}
			case "unreadable":
				watch.broken = "newest.dump"
			}
			r.svc.state.Load().inner.Reads = localread.New(localread.Options{FS: watch})
			plan, err := r.svc.PreviewRetention(r.ctx, r.bs.ID.Source, r.bs.ID.Set)
			if err != nil {
				t.Fatal(err)
			}
			r.planID = plan.PlanID

			err = awaitApply(t, r.applyAsync())
			if err != nil {
				t.Fatalf("apply: %v", err)
			}
			watch.mu.Lock()
			defer watch.mu.Unlock()
			for name, words := range watch.opens {
				for _, word := range words {
					if word != "lock free" {
						t.Errorf("%s was read with the cycle lock held (%v)", name, words)
					}
				}
			}
			if got := len(watch.opens["newest.dump"]); got != 1 {
				t.Errorf("newest.dump was opened %d times, want 1", got)
			}
			switch kind {
			case "good":
				r.requireOldDump(t, false)
			case "rotten":
				if got := len(watch.opens["new.dump"]); got != 1 {
					t.Errorf("the next restore point was opened %d times, want 1", got)
				}
				r.requireOldDump(t, false)
			case "unreadable":
				r.requireOldDump(t, true)
			}
		})
	}
}

