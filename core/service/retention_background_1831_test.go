package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/lifecycle"
	"github.com/retnd/retnd/core/internal/localread"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

type gatedReadFS struct {
	gated   string
	started chan struct{}
	release chan struct{}
	once    sync.Once
	freed   sync.Once
	opens   atomic.Int32
}

type gatedReadFile struct {
	*os.File
	fs   *gatedReadFS
	hold bool
}

func (g *gatedReadFS) Open(path string) (localread.File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	hold := filepath.Base(path) == g.gated
	if hold {
		g.opens.Add(1)
	}
	return &gatedReadFile{File: f, fs: g, hold: hold}, nil
}

func (g *gatedReadFS) free() { g.freed.Do(func() { close(g.release) }) }

func (g *gatedReadFS) Stat(path string) (fs.FileInfo, error) { return os.Stat(path) }

func (f *gatedReadFile) Read(p []byte) (int, error) {
	if f.hold {
		f.fs.once.Do(func() { close(f.fs.started) })
		<-f.fs.release
	}
	return f.File.Read(p)
}

func seedHashedArtifact(t *testing.T, ctx context.Context, journal *state.Journal, bs config.BackupSet, name string, at time.Time, content string) {
	t.Helper()
	artifact, err := model.NewArtifactID(bs.ID, name)
	if err != nil {
		t.Fatal(err)
	}
	localPath := filepath.Join(bs.LocalPath, name)
	if err := os.WriteFile(localPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(content))
	steps := []state.Transition{
		{Artifact: artifact, Key: "discover-" + name, To: string(lifecycle.Discovered), OccurredAt: at, RemotePath: "/backups/" + name},
		{Artifact: artifact, Key: "complete-" + name, From: string(lifecycle.Discovered), To: string(lifecycle.Complete), OccurredAt: at,
			LocalPath: &localPath, Transfer: &state.TransferResult{BytesTransferred: int64(len(content))},
			Hashes: &state.HashUpdate{Hash: hex.EncodeToString(sum[:]), Alg: "sha256"}},
	}
	for _, step := range steps {
		if _, err := journal.RecordTransition(ctx, step); err != nil {
			t.Fatal(err)
		}
	}
}

type backgroundApplyRig struct {
	svc    *BackupService
	bs     config.BackupSet
	gate   *gatedReadFS
	planID string
	ctx    context.Context
	at     time.Time
	j      *state.Journal
}

func newBackgroundApplyRig(t *testing.T) *backgroundApplyRig {
	t.Helper()
	bs := retentionTestBackupSet(t, t.TempDir())
	journal := openTestJournal(t)
	ctx := context.Background()
	at := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	seedHashedArtifact(t, ctx, journal, bs, "old.dump", at, "old payload")
	seedHashedArtifact(t, ctx, journal, bs, "new.dump", at.Add(time.Hour), "new payload")
	svc := New(retentionTestConfig(bs, restorePointRetention()), journal, nil, nil)
	t.Cleanup(func() { svc.cancel() })
	gate := &gatedReadFS{gated: "new.dump", started: make(chan struct{}), release: make(chan struct{})}
	t.Cleanup(gate.free)
	svc.state.Load().inner.Reads = localread.New(localread.Options{FS: gate})
	plan, err := svc.PreviewRetention(ctx, bs.ID.Source, bs.ID.Set)
	if err != nil {
		t.Fatal(err)
	}
	return &backgroundApplyRig{svc: svc, bs: bs, gate: gate, planID: plan.PlanID, ctx: ctx, at: at, j: journal}
}

func (r *backgroundApplyRig) request() ApplyRetentionRequest {
	return ApplyRetentionRequest{PlanID: r.planID, Source: r.bs.ID.Source, Set: r.bs.ID.Set, Actor: "alice"}
}

func (r *backgroundApplyRig) waitForTheRead(t *testing.T) {
	t.Helper()
	select {
	case <-r.gate.started:
	case <-time.After(5 * time.Second):
		t.Fatal("the restore point was never read")
	}
}

func (r *backgroundApplyRig) requireOldDump(t *testing.T, want bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, err := os.Lstat(filepath.Join(r.bs.LocalPath, "old.dump"))
		gone := errors.Is(err, fs.ErrNotExist)
		if gone == !want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("old.dump present = %v, want %v", !gone, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestIssue1831_AnApplyThatIsReadingGoesOnWhenTheCallerGivesUp(t *testing.T) {
	r := newBackgroundApplyRig(t)
	callerCtx, giveUp := context.WithCancel(context.Background())
	returned := make(chan struct{})
	go func() {
		defer close(returned)
		_, _ = r.svc.ApplyRetentionPlan(callerCtx, r.request())
	}()
	r.waitForTheRead(t)
	giveUp()
	select {
	case <-returned:
	case <-time.After(time.Second):
	}
	r.gate.free()

	r.requireOldDump(t, false)
}

func TestIssue1831_AnApplyThatIsReadingDoesNotHoldTheCycleLock(t *testing.T) {
	r := newBackgroundApplyRig(t)
	go func() { _, _ = r.svc.ApplyRetentionPlan(context.Background(), r.request()) }()
	r.waitForTheRead(t)

	if !r.svc.runOnce.TryLock() {
		t.Error("a cycle cannot start while the restore point is being read")
	} else {
		r.svc.runOnce.Unlock()
	}
	r.gate.free()
	r.requireOldDump(t, false)
}

func TestIssue1831_ARetryOfAnApplyThatIsReadingJoinsTheOneInFlight(t *testing.T) {
	r := newBackgroundApplyRig(t)
	first := make(chan RetentionPlan, 1)
	go func() {
		plan, _ := r.svc.ApplyRetentionPlan(context.Background(), r.request())
		first <- plan
	}()
	r.waitForTheRead(t)
	retry := r.request()
	retry.Detach = true
	joined, err := r.svc.ApplyRetentionPlan(context.Background(), retry)
	if err != nil {
		t.Fatalf("a retry of an apply that is reading was refused: %v", err)
	}
	r.gate.free()

	select {
	case done := <-first:
		if joined.OperationID == "" || joined.OperationID != done.OperationID {
			t.Errorf("the retry got operation %q, the apply it joined is %q", joined.OperationID, done.OperationID)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the apply never returned")
	}
	if got := r.gate.opens.Load(); got != 1 {
		t.Errorf("the restore point was opened %d times, want 1: a retry must not start the read again", got)
	}
}

func TestIssue1831_AnApplyIsCheckedForStalenessAgainAfterTheRestorePointWasRead(t *testing.T) {
	r := newBackgroundApplyRig(t)
	result := make(chan error, 1)
	go func() { _, err := r.svc.ApplyRetentionPlan(context.Background(), r.request()); result <- err }()
	r.waitForTheRead(t)
	seedHashedArtifact(t, r.ctx, r.j, r.bs, "newest.dump", r.at.Add(2*time.Hour), "newest payload")
	r.gate.free()

	select {
	case err := <-result:
		if !errors.Is(err, ErrRetentionPlanStale) {
			t.Errorf("err = %v, want ErrRetentionPlanStale: the backup set changed while the restore point was read", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the apply never returned")
	}
	r.requireOldDump(t, true)
}

func TestIssue1831_ADetachedApplyReturnsItsOperationWhileTheRestorePointIsStillBeingRead(t *testing.T) {
	r := newBackgroundApplyRig(t)
	req := r.request()
	req.Detach = true
	returned := make(chan RetentionPlan, 1)
	go func() {
		plan, _ := r.svc.ApplyRetentionPlan(context.Background(), req)
		returned <- plan
	}()

	var plan RetentionPlan
	select {
	case plan = <-returned:
	case <-time.After(4 * time.Second):
		t.Fatal("a detached apply waited for the read")
	}
	if plan.OperationID == "" || !plan.Running {
		t.Fatalf("a detached apply that is still reading returned %+v, want an operation to follow and Running set", plan)
	}
	r.waitForTheRead(t)
	op, err := r.svc.GetOperation(r.ctx, plan.OperationID)
	if err != nil || op.Status != "running" {
		t.Fatalf("operation while reading = %+v (%v), want running", op, err)
	}
	r.gate.free()
	r.requireOldDump(t, false)
	deadline := time.Now().Add(5 * time.Second)
	for op.Status != "completed" && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		op, _ = r.svc.GetOperation(r.ctx, plan.OperationID)
	}
	if op.Status != "completed" {
		t.Errorf("operation after the delete = %s, want completed", op.Status)
	}
}

func TestIssue1831_ADetachedApplyThatWentStaleWhileReadingFailsItsOperationAndDeletesNothing(t *testing.T) {
	r := newBackgroundApplyRig(t)
	req := r.request()
	req.Detach = true
	submitted := make(chan RetentionPlan, 1)
	go func() {
		plan, _ := r.svc.ApplyRetentionPlan(r.ctx, req)
		submitted <- plan
	}()
	var plan RetentionPlan
	select {
	case plan = <-submitted:
	case <-time.After(4 * time.Second):
		t.Fatal("a detached apply waited for the read")
	}
	r.waitForTheRead(t)
	seedHashedArtifact(t, r.ctx, r.j, r.bs, "newest.dump", r.at.Add(2*time.Hour), "newest payload")
	r.gate.free()

	var op Operation
	deadline := time.Now().Add(5 * time.Second)
	for op.Status != "failed" && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		op, _ = r.svc.GetOperation(r.ctx, plan.OperationID)
	}
	if op.Status != "failed" || !strings.Contains(op.Error, "RETENTION_PLAN_STALE") {
		t.Errorf("operation = %s %q, want failed with RETENTION_PLAN_STALE", op.Status, op.Error)
	}
	r.requireOldDump(t, true)
}
