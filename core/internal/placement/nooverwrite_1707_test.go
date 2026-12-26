package placement_test

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/retnd/retnd/core/internal/placement"
	"github.com/retnd/retnd/core/internal/state"
	"github.com/retnd/retnd/core/internal/transport"
)

var someoneElsesBytes = []byte("the only copy of an older backup, written by an installation this journal never heard of")

func seedStranger(f *fixture, key string) {
	f.medium.mu.Lock()
	defer f.medium.mu.Unlock()
	f.medium.putLocked(key, someoneElsesBytes)
}

func requireStrangerUntouched(t *testing.T, f *fixture, key string) {
	t.Helper()
	if got := f.medium.bytesAt(key); !bytes.Equal(got, someoneElsesBytes) {
		t.Fatalf("the object at %q was replaced: it now holds %d bytes, want the %d it held before", key, len(got), len(someoneElsesBytes))
	}
	if n := f.medium.uploadCount(); n != 0 {
		t.Errorf("%d uploads were sent although the key was already taken by an object no row knows", n)
	}
	if n := f.medium.deleteCount(); n != 0 {
		t.Errorf("%d objects were deleted from the medium while refusing to write over one", n)
	}
}

func requireRefusedAndSourceKept(t *testing.T, f *fixture, report placement.CycleReport) {
	t.Helper()
	f.guard.fail()
	if report.Completed != 0 {
		t.Errorf("a move completed over an object nobody recorded: %+v", report)
	}
	mv := f.moves()[len(f.moves())-1]
	if mv.Phase != state.MoveAbandoned {
		t.Errorf("the move ended at %s, want ABANDONED with a reason an operator can read", mv.Phase)
	}
	if mv.Error == "" {
		t.Error("the refusal left no reason on the move row")
	}
	if _, ok := f.placement(testMedium); ok {
		rec, _ := f.placement(testMedium)
		if rec.Status == state.PlacementActive {
			t.Error("the journal now claims an ACTIVE copy on the medium that this engine never wrote")
		}
	}
}

func TestAnOccupiedKeyNoRowKnowsIsNotOverwrittenByAPlaintextMove_1707(t *testing.T) {
	f := newFixture(t, fixtureOpts{})
	seedStranger(f, f.key)

	report := f.runCycle()

	requireStrangerUntouched(t, f, f.key)
	requireRefusedAndSourceKept(t, f, report)
	if !f.localExists() {
		t.Fatal("the local copy was retired although nothing of ours is on the medium")
	}
	if p, ok := f.placement("local"); !ok || p.Status != state.PlacementActive {
		t.Errorf("the local placement is %+v, want it ACTIVE and untouched", p)
	}
}

func TestAnOccupiedKeyNoRowKnowsIsNotOverwrittenByAnEncryptedMove_1707(t *testing.T) {
	f := newEncryptedFixture(t, fixtureOpts{})
	seedStranger(f.fixture, f.key)

	report := f.runCycle()

	requireStrangerUntouched(t, f.fixture, f.key)
	requireRefusedAndSourceKept(t, f.fixture, report)
	if !f.localExists() {
		t.Fatal("the local copy was retired although nothing of ours is on the medium")
	}
	if left := f.staging(); len(left) != 0 {
		t.Errorf("a refused move left %v in the staging area", left)
	}
}

func TestAnOccupiedKeyNoRowKnowsIsNotOverwrittenByAMediumToMediumMove_1707(t *testing.T) {
	f := newTwoMediumFixture(t, fixtureOpts{})
	seedStranger(f.fixture, f.keyB)
	uploadsBefore := f.medium.uploadCount()
	opensBefore := f.store.opensOf(f.key)

	report := f.moveToB()

	if got := f.medium.bytesAt(f.keyB); !bytes.Equal(got, someoneElsesBytes) {
		t.Fatalf("the object at %q was replaced", f.keyB)
	}
	if n := f.medium.uploadCount() - uploadsBefore; n != 0 {
		t.Errorf("%d uploads were sent over an object no row knows", n)
	}
	if n := f.store.opensOf(f.key) - opensBefore; n != 0 {
		t.Errorf("the source was downloaded %d times to stage a copy that was going to be refused", n)
	}
	if !f.medium.has(f.key) {
		t.Fatal("the source object on the first medium is gone")
	}
	requireRefusedAndSourceKept(t, f.fixture, report)
	if left := f.stagingLeftovers(); len(left) != 0 {
		t.Errorf("a refused move left %v in the staging area", left)
	}
}

func TestARefusedMoveIsNotAttemptedAgainEveryCycle_1707(t *testing.T) {
	f := newFixture(t, fixtureOpts{})
	seedStranger(f, f.key)

	for i := 0; i < 4; i++ {
		f.runCycle()
	}

	requireStrangerUntouched(t, f, f.key)
	if n := len(f.moves()); n != 1 {
		t.Errorf("four cycles wrote %d move rows for one refused artifact, want 1", n)
	}
	if n := f.medium.statCount(); n > 1 {
		t.Errorf("the medium was asked about the key %d times in four cycles, want at most 1", n)
	}
}

type interruptedUploads struct {
	placement.MediumStore
	f      *fakeMedium
	break_ bool
}

func (s *interruptedUploads) UploadFromLocal(ctx context.Context, medium transport.Medium, localPath, key string, opts transport.UploadOptions) (transport.UploadResult, error) {
	if s.break_ {
		s.f.mu.Lock()
		s.f.putLocked(key, []byte("half of an earlier attempt"))
		s.f.mu.Unlock()
		return transport.UploadResult{}, errors.New("the connection dropped in the middle of the upload")
	}
	return s.MediumStore.UploadFromLocal(ctx, medium, localPath, key, opts)
}

func TestOurOwnInterruptedAttemptIsStillResumedOverItsHalfWrittenObject_1707(t *testing.T) {
	f := newFixture(t, fixtureOpts{})
	crash := &interruptedUploads{MediumStore: f.engine.Store, f: f.medium, break_: true}
	f.engine.Store = crash

	f.runCycle()
	if got := f.medium.bytesAt(f.key); string(got) != "half of an earlier attempt" {
		t.Fatalf("the first attempt left %q at the key", got)
	}

	crash.break_ = false
	report, err := f.engine.RunCycle(f.ctx, nil)
	if err != nil {
		t.Fatalf("RunCycle: %v", err)
	}
	f.guard.fail()

	if report.Resumed != 1 || report.Completed != 1 {
		t.Fatalf("our own earlier attempt was not resumed: %+v", report)
	}
	if got := f.medium.bytesAt(f.key); !bytes.Equal(got, f.content) {
		t.Error("the resumed upload did not replace the half-written object with the artifact")
	}
	if f.localExists() {
		t.Error("the source is still on disk after the resumed move completed")
	}
}

func TestOurOwnInterruptedEncryptedAttemptIsResumedAndTheCiphertextMayDiffer_1707(t *testing.T) {
	f := newEncryptedFixture(t, fixtureOpts{})
	crash := &interruptedUploads{MediumStore: f.engine.Store, f: f.medium, break_: true}
	f.engine.Store = crash

	f.runCycle()
	crash.break_ = false
	report, err := f.engine.RunCycle(f.ctx, nil)
	if err != nil {
		t.Fatalf("RunCycle: %v", err)
	}
	f.guard.fail()

	if report.Resumed != 1 || report.Completed != 1 {
		t.Fatalf("our own earlier encrypted attempt was not resumed: %+v", report)
	}
	if got := f.medium.bytesAt(f.key); !bytes.HasPrefix(got, []byte("age-encryption.org/v1\n")) {
		t.Error("the object at the key is not the resumed ciphertext")
	}
}
