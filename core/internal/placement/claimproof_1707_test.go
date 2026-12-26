package placement_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/internal/placement"
	"github.com/retnd/retnd/core/internal/state"
	"github.com/retnd/retnd/core/internal/transport"
)

const advice1707 = "That object may be the only copy of an older backup. Copy it to another key or bucket and check it before you remove it from this one."

const adviceTail1707 = "Delete the original only after that, and remove your copy once the new upload of this artifact is verified."

type landsThenFails struct {
	placement.MediumStore
	armed bool
}

func (s *landsThenFails) UploadFromLocal(ctx context.Context, medium transport.Medium, localPath, key string, opts transport.UploadOptions) (transport.UploadResult, error) {
	res, err := s.MediumStore.UploadFromLocal(ctx, medium, localPath, key, opts)
	if s.armed && err == nil {
		return transport.UploadResult{}, errors.New("the answer to the upload was lost")
	}
	return res, err
}

type networkDown struct {
	placement.MediumStore
	down bool
}

func (s *networkDown) UploadFromLocal(ctx context.Context, medium transport.Medium, localPath, key string, opts transport.UploadOptions) (transport.UploadResult, error) {
	if s.down {
		return transport.UploadResult{}, errors.New("the network is down")
	}
	return s.MediumStore.UploadFromLocal(ctx, medium, localPath, key, opts)
}

func TestALostAnswerToTheFirstUploadIsOursOnTheNextCycle_1707(t *testing.T) {
	for _, suite := range []string{"plaintext", "encrypted"} {
		t.Run(suite, func(t *testing.T) {
			var f *fixture
			if suite == "encrypted" {
				f = newEncryptedFixture(t, fixtureOpts{}).fixture
			} else {
				f = newFixture(t, fixtureOpts{})
			}
			lost := &landsThenFails{MediumStore: f.engine.Store, armed: true}
			f.engine.Store = lost

			f.runCycle()
			if !f.medium.has(f.key) {
				t.Fatal("the first attempt left nothing on the medium, so this proved nothing")
			}
			lost.armed = false
			report, err := f.engine.RunCycle(f.ctx, nil)
			if err != nil {
				t.Fatalf("RunCycle: %v", err)
			}
			f.guard.fail()

			if report.Resumed != 1 || report.Completed != 1 {
				t.Fatalf("a lost answer blocked our own copy: %+v", report.Outcomes)
			}
		})
	}
}

func TestAClaimThatOutlivesAFailedUploadDoesNotLetAStrangerBeOverwritten_1707(t *testing.T) {
	for _, suite := range []string{"plaintext", "encrypted"} {
		t.Run(suite, func(t *testing.T) {
			var f *fixture
			if suite == "encrypted" {
				f = newEncryptedFixture(t, fixtureOpts{}).fixture
			} else {
				f = newFixture(t, fixtureOpts{})
			}
			down := &networkDown{MediumStore: f.engine.Store, down: true}
			f.engine.Store = down
			f.runCycle()

			seedStranger(f, f.key)
			down.down = false
			report, err := f.engine.RunCycle(f.ctx, nil)
			if err != nil {
				t.Fatalf("RunCycle: %v", err)
			}

			requireStrangerUntouched(t, f, f.key)
			requireRefusedAndSourceKept(t, f, report, testMedium)
		})
	}
}

func TestAMoveFromTheOldBuildAtCopyingNeverOverwritesWhatItCannotProveIsItsOwn_1707(t *testing.T) {
	cases := []struct {
		name      string
		encrypted bool
		occupant  func(f *fixture) []byte
		completes bool
	}{
		{"plaintext, other bytes", false, func(*fixture) []byte { return someoneElsesBytes }, false},
		{"encrypted, anything at the key", true, func(*fixture) []byte { return someoneElsesBytes }, false},
		{"plaintext, the very same bytes", false, func(f *fixture) []byte { return f.content }, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var f *fixture
			if c.encrypted {
				f = newEncryptedFixture(t, fixtureOpts{}).fixture
			} else {
				f = newFixture(t, fixtureOpts{})
			}
			mv := plantMoveAt(t, f, placement.Copying)
			if err := f.journal.ReleaseDestination(f.ctx, mv.ID); err != nil {
				t.Fatal(err)
			}
			if err := f.journal.ClaimDestination(f.ctx, mv.ID, "", f.clock); err != nil {
				t.Fatal(err)
			}
			f.medium.mu.Lock()
			f.medium.putLocked(f.key, c.occupant(f))
			f.medium.mu.Unlock()

			report, err := f.engine.RunCycle(f.ctx, nil)
			if err != nil {
				t.Fatalf("RunCycle: %v", err)
			}
			f.guard.fail()

			if c.completes {
				if report.Completed != 1 {
					t.Fatalf("an object with the artifact's own bytes stopped the move: %+v", report.Outcomes)
				}
				return
			}
			if got := f.medium.bytesAt(f.key); !bytes.Equal(got, someoneElsesBytes) {
				t.Fatal("an object the old build's claim cannot vouch for was replaced")
			}
			requireRefusedAndSourceKept(t, f, report, testMedium)
		})
	}
}

func TestARefusalNamesTheOnlyCopyOfAnOlderBackupAndWhatToDoAboutIt_1707(t *testing.T) {
	f := newFixture(t, fixtureOpts{})
	seedStranger(f, f.key)

	f.runCycle()

	reason := f.moves()[0].Error
	if !strings.Contains(reason, advice1707) {
		t.Fatalf("the refusal reads %q, which does not carry the advice %q", reason, advice1707)
	}
	if placement.OccupiedAdvice != advice1707+" "+adviceTail1707 {
		t.Errorf("OccupiedAdvice is %q", placement.OccupiedAdvice)
	}
}

func TestAHomeMoveLeavesAFileThatWasAlreadyAtTheNameWhenTheVerifyFails_1707(t *testing.T) {
	f := newFixture(t, fixtureOpts{})
	f.runCycle()
	f.guard.fail()
	if f.localExists() {
		t.Fatal("the outward move did not remove the local copy")
	}
	foreign := []byte("a file somebody else already keeps at this name")
	if err := os.WriteFile(f.localPath(), foreign, 0o600); err != nil {
		t.Fatal(err)
	}

	report, err := f.engine.RunCycle(f.ctx, []placement.Plan{{Artifact: f.artifact, DestinationMedium: state.MediumLocal}})
	if err != nil {
		t.Fatalf("RunCycle: %v", err)
	}

	if report.Completed != 0 {
		t.Fatalf("a move home completed over a file that is not the artifact: %+v", report.Outcomes)
	}
	got, err := os.ReadFile(f.localPath())
	if err != nil {
		t.Fatalf("the file that was already at the name was deleted: %v", err)
	}
	if !bytes.Equal(got, foreign) {
		t.Fatalf("the file that was already at the name now holds %d bytes, want the %d it held", len(got), len(foreign))
	}
	if !f.medium.has(f.key) {
		t.Error("the object on the medium is gone although the move home did not complete")
	}
}

func TestAHomeMoveStillDiscardsAFileItCreatedItselfWhenTheVerifyFails_1707(t *testing.T) {
	f := newFixture(t, fixtureOpts{})
	f.runCycle()
	f.guard.fail()
	f.medium.mu.Lock()
	f.medium.objects[f.key] = []byte("bytes that are not the artifact, in the place the artifact was moved to")
	f.medium.mu.Unlock()

	report, err := f.engine.RunCycle(f.ctx, []placement.Plan{{Artifact: f.artifact, DestinationMedium: state.MediumLocal}})
	if err != nil {
		t.Fatalf("RunCycle: %v", err)
	}

	if report.Completed != 0 {
		t.Fatalf("a move home completed with the wrong bytes: %+v", report.Outcomes)
	}
	if f.localExists() {
		t.Error("a local file this move created, and could not verify, was left behind")
	}
}

type replacedAfterUpload struct {
	placement.MediumStore
	f     *fixture
	owner string
}

func (s *replacedAfterUpload) UploadFromLocal(ctx context.Context, medium transport.Medium, localPath, key string, opts transport.UploadOptions) (transport.UploadResult, error) {
	res, err := s.MediumStore.UploadFromLocal(ctx, medium, localPath, key, opts)
	if err == nil && s.owner != "" {
		s.f.medium.claims[key] = s.owner
	}
	return res, err
}

func TestAFailedCopyIsDiscardedOnlyWhileTheObjectStillCarriesThisMovesClaim_1707(t *testing.T) {
	for _, localFolder := range []bool{false, true} {
		discardOnlyWhileOurs(t, localFolder)
	}
}

func discardOnlyWhileOurs(t *testing.T, localFolder bool) {
	kind := map[bool]string{false: "s3 ", true: "folder "}[localFolder]
	for _, c := range []struct {
		name        string
		owner       string
		wantDeletes int
	}{
		{"nobody replaced it", "", -1},
		{"somebody else's object is at the key by then", "someone-elses-claim", 0},
	} {
		t.Run(kind+c.name, func(t *testing.T) {
			f := newFixture(t, fixtureOpts{localFolder: localFolder})
			f.medium.corrupt = []byte("the endpoint kept something else")
			f.engine.Store = &replacedAfterUpload{MediumStore: f.engine.Store, f: f, owner: c.owner}

			f.runCycle()

			got := f.medium.deleteCount()
			if c.wantDeletes < 0 && got == 0 || c.wantDeletes == 0 && got != 0 {
				t.Fatalf("%d deletes sent, want %d", got, max(c.wantDeletes, 0))
			}
			if c.wantDeletes == 0 && !f.medium.has(f.key) {
				t.Error("an object that was not this move's was removed from the medium")
			}
		})
	}
}
