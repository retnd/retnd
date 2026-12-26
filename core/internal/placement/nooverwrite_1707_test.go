package placement_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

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

func requireRefusedAndSourceKept(t *testing.T, f *fixture, report placement.CycleReport, destination string) {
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
	if rec, ok := f.placement(destination); ok && rec.Status == state.PlacementActive {
		t.Error("the journal now claims an ACTIVE copy on the medium that this engine never wrote")
	}
}

func TestAnOccupiedKeyNoRowKnowsIsNotOverwrittenByAPlaintextMove_1707(t *testing.T) {
	f := newFixture(t, fixtureOpts{})
	seedStranger(f, f.key)

	report := f.runCycle()

	requireStrangerUntouched(t, f, f.key)
	requireRefusedAndSourceKept(t, f, report, testMedium)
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
	requireRefusedAndSourceKept(t, f.fixture, report, testMedium)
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
	requireRefusedAndSourceKept(t, f.fixture, report, mediumB)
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
	broken bool
}

func (s *interruptedUploads) UploadFromLocal(ctx context.Context, medium transport.Medium, localPath, key string, opts transport.UploadOptions) (transport.UploadResult, error) {
	if s.broken {
		s.f.mu.Lock()
		s.f.putLocked(key, []byte("half of an earlier attempt"))
		s.f.claims[key] = opts.ClaimID
		s.f.mu.Unlock()
		return transport.UploadResult{}, errors.New("the connection dropped in the middle of the upload")
	}
	return s.MediumStore.UploadFromLocal(ctx, medium, localPath, key, opts)
}

func TestOurOwnInterruptedAttemptIsStillResumedOverItsHalfWrittenObject_1707(t *testing.T) {
	f := newFixture(t, fixtureOpts{})
	crash := &interruptedUploads{MediumStore: f.engine.Store, f: f.medium, broken: true}
	f.engine.Store = crash

	f.runCycle()
	if got := f.medium.bytesAt(f.key); string(got) != "half of an earlier attempt" {
		t.Fatalf("the first attempt left %q at the key", got)
	}

	crash.broken = false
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
	crash := &interruptedUploads{MediumStore: f.engine.Store, f: f.medium, broken: true}
	f.engine.Store = crash

	f.runCycle()
	crash.broken = false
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

type racingWriter struct {
	placement.MediumStore
	f *fakeMedium
}

func (s *racingWriter) UploadFromLocal(ctx context.Context, medium transport.Medium, localPath, key string, opts transport.UploadOptions) (transport.UploadResult, error) {
	s.f.mu.Lock()
	s.f.putLocked(key, someoneElsesBytes)
	s.f.mu.Unlock()
	return s.MediumStore.UploadFromLocal(ctx, medium, localPath, key, opts)
}

func TestAnObjectThatAppearsBetweenTheCheckAndTheUploadIsNotReplaced_1707(t *testing.T) {
	f := newFixture(t, fixtureOpts{})
	f.engine.Store = &racingWriter{MediumStore: f.engine.Store, f: f.medium}

	report := f.runCycle()

	if got := f.medium.bytesAt(f.key); !bytes.Equal(got, someoneElsesBytes) {
		t.Fatal("the object that arrived while the upload was being sent was replaced")
	}
	if n := f.medium.deleteCount(); n != 0 {
		t.Errorf("%d objects were deleted while backing out of a lost race", n)
	}
	requireRefusedAndSourceKept(t, f, report, testMedium)
	if claimed, err := f.journal.DestinationClaimed(f.ctx, f.onlyMove().ID); err != nil || claimed {
		t.Errorf("the claim on a key somebody else holds was kept (claimed=%v, err=%v), so a retry would overwrite it", claimed, err)
	}
}

func TestAFirstUploadAsksForAKeyThatIsFreeAndAResumeDoesNot_1707(t *testing.T) {
	f := newFixture(t, fixtureOpts{})
	crash := &interruptedUploads{MediumStore: f.engine.Store, f: f.medium, broken: true}
	f.engine.Store = crash

	f.runCycle()
	crash.broken = false
	if _, err := f.engine.RunCycle(f.ctx, nil); err != nil {
		t.Fatalf("RunCycle: %v", err)
	}

	f.medium.mu.Lock()
	defer f.medium.mu.Unlock()
	if len(f.medium.uploadOptions) != 1 {
		t.Fatalf("the medium saw %d completed uploads, want the 1 that resumed", len(f.medium.uploadOptions))
	}
	if f.medium.uploadOptions[0].OnlyIfAbsent {
		t.Error("the resumed upload asked for a free key, but its own earlier attempt is sitting there")
	}
}

func TestANormalFirstUploadAsksForAKeyThatIsFree_1707(t *testing.T) {
	f := newFixture(t, fixtureOpts{})

	f.runCycle()

	f.medium.mu.Lock()
	defer f.medium.mu.Unlock()
	if len(f.medium.uploadOptions) != 1 || !f.medium.uploadOptions[0].OnlyIfAbsent {
		t.Errorf("the first upload's options were %+v, want one upload asking for a free key", f.medium.uploadOptions)
	}
}

func TestARefusedMoveAsksAgainOnceTheWindowHasPassedAndTheKeyIsFree_1707(t *testing.T) {
	f := newFixture(t, fixtureOpts{})
	seedStranger(f, f.key)
	f.runCycle()

	f.medium.mu.Lock()
	delete(f.medium.objects, f.key)
	f.medium.mu.Unlock()
	f.runCycle()
	if f.medium.uploadCount() != 0 {
		t.Fatal("the engine asked again inside the window")
	}

	f.clock = f.clock.Add(7 * time.Hour)
	report := f.runCycle()
	f.guard.fail()
	if report.Completed != 1 {
		t.Fatalf("the move did not complete once the key was free and the window had passed: %+v", report)
	}
	if got := f.medium.bytesAt(f.key); !bytes.Equal(got, f.content) {
		t.Error("the artifact is not at the key")
	}
}

func TestTheSameBytesAtAKeyNoRowKnowsAreTheSameCopyAndTheMoveGoesOnAsBefore_1707(t *testing.T) {
	f := newFixture(t, fixtureOpts{})
	f.medium.mu.Lock()
	f.medium.putLocked(f.key, f.content)
	f.medium.mu.Unlock()

	report := f.runCycle()
	f.guard.fail()

	if report.Completed != 1 {
		t.Fatalf("an object with the artifact's own bytes at the key stopped the move: %+v", report.Outcomes)
	}
	if got := f.medium.bytesAt(f.key); !bytes.Equal(got, f.content) {
		t.Error("the object at the key no longer holds the artifact")
	}
}

func TestAnObjectOfTheSameSizeIsReadBackOnceAndNeverAgainWhileItIsUnchanged_1707(t *testing.T) {
	f := newFixture(t, fixtureOpts{})
	other := bytes.Repeat([]byte("x"), len(f.content))
	f.medium.mu.Lock()
	f.medium.putLocked(f.key, other)
	f.medium.mu.Unlock()

	report := f.runCycle()
	if got := f.medium.bytesAt(f.key); !bytes.Equal(got, other) {
		t.Fatal("an object of the same size but other bytes was replaced")
	}
	requireRefusedAndSourceKept(t, f, report, testMedium)
	if n := f.medium.openCount(); n != 1 {
		t.Fatalf("the object was read back %d times to compare it, want 1", n)
	}

	for i := 0; i < 3; i++ {
		f.clock = f.clock.Add(7 * time.Hour)
		f.runCycle()
	}
	if n := f.medium.openCount(); n != 1 {
		t.Errorf("an unchanged object was read back %d times over four windows, want 1", n)
	}
	if got := f.medium.bytesAt(f.key); !bytes.Equal(got, other) {
		t.Error("the object was replaced in a later window")
	}
}

func TestAnObjectOfAnotherSizeIsRefusedWithoutReadingAByteOfIt_1707(t *testing.T) {
	f := newFixture(t, fixtureOpts{})
	seedStranger(f, f.key)

	f.runCycle()

	if n := f.medium.openCount(); n != 0 {
		t.Errorf("an object of another size was read back %d times", n)
	}
}

func TestARefusedMoveStaysRefusedThroughEveryCycleInsideTheSixHoursAndUploadsOnTheFirstAfter_1707(t *testing.T) {
	f := newFixture(t, fixtureOpts{})
	seedStranger(f, f.key)
	f.runCycle()
	f.medium.mu.Lock()
	delete(f.medium.objects, f.key)
	f.medium.mu.Unlock()

	for _, wait := range []time.Duration{time.Minute, time.Hour, 4 * time.Hour, 58 * time.Minute} {
		f.clock = f.clock.Add(wait)
		f.runCycle()
		if f.medium.uploadCount() != 0 {
			t.Fatalf("a cycle %s into the window uploaded: running again does not shorten the wait", wait)
		}
	}

	f.clock = f.clock.Add(3 * time.Minute)
	report := f.runCycle()
	if report.Completed != 1 {
		t.Fatalf("the first cycle after the six hours did not upload: %+v", report)
	}
}
