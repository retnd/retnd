package miniointegration_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/artifactstore"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/keycustody"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/placement"
	"github.com/retnd/retnd/core/internal/state"
	"github.com/retnd/retnd/core/internal/transport"
	"github.com/retnd/retnd/core/internal/transport/rclone"
	"github.com/retnd/retnd/core/tests/machines"
)

type installation struct {
	t        *testing.T
	medium   transport.Medium
	root     string
	artifact model.ArtifactID
	path     string
	journal  *state.Journal
	store    *countedStore
	engine   *placement.Engine
	content  []byte
}

func newInstallation(t *testing.T, medium transport.Medium, root, name string, content []byte, encrypted bool, wrap func(placement.MediumStore) placement.MediumStore) *installation {
	t.Helper()
	set := model.BackupSetID{Source: "production", Set: "postgres-primary"}
	artifact := model.ArtifactID{Set: set, Name: name}
	path := filepath.Join(root, name)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatalf("writing the local artifact: %v", err)
	}
	journal := openJournal(t)
	seedArtifactOnLocal(t, journal, artifact, path, content, time.Now().UTC())
	local, err := artifactstore.NewLocal(root)
	if err != nil {
		t.Fatalf("building the local store: %v", err)
	}
	bs := config.BackupSet{Name: set.Set, ID: set, LocalPath: root}
	in := &installation{t: t, medium: medium, root: root, artifact: artifact, path: path, journal: journal, content: content}
	in.store = &countedStore{inner: rclone.New()}
	var store placement.MediumStore = in.store
	if wrap != nil {
		store = wrap(store)
	}
	in.engine = &placement.Engine{
		Journal:          journal,
		Store:            store,
		Local:            local,
		Mediums:          minioResolver{medium: medium},
		Tiers:            nothingSelectsIt{},
		MaxMovesPerCycle: 4,
	}
	if encrypted {
		keysDir := filepath.Join(t.TempDir(), "keys")
		if err := os.MkdirAll(keysDir, 0o700); err != nil {
			t.Fatal(err)
		}
		keys, err := keycustody.Open(keysDir, keycustody.NewJournalRegistry(journal), keycustody.AgeFormat{})
		if err != nil {
			t.Fatalf("keycustody.Open: %v", err)
		}
		if _, err := keys.Create(context.Background(), time.Now().UTC().Add(-time.Hour)); err != nil {
			t.Fatalf("creating the key: %v", err)
		}
		bs.RetainedCopyEncryption = config.RetainedCopyEncryption{
			Mode:        config.RetainedCopyEncryptionRequired,
			KeyProvider: config.RetainedCopyKeyProvider{Managed: true},
		}
		in.engine.Keys = keys
	}
	in.engine.Sets = minioSets{set: bs}
	return in
}

func (in *installation) key() string {
	in.t.Helper()
	key, err := transport.MediumKey(in.medium.Prefix, in.artifact)
	if err != nil {
		in.t.Fatalf("computing the key: %v", err)
	}
	return key
}

func (in *installation) cycle() placement.CycleReport {
	in.t.Helper()
	report, err := in.engine.RunCycle(context.Background(), []placement.Plan{{Artifact: in.artifact, DestinationMedium: in.medium.ID}})
	if err != nil {
		in.t.Fatalf("RunCycle: %v", err)
	}
	return report
}

func (in *installation) resume() placement.CycleReport {
	in.t.Helper()
	report, err := in.engine.RunCycle(context.Background(), nil)
	if err != nil {
		in.t.Fatalf("RunCycle: %v", err)
	}
	return report
}

func (in *installation) moves() []state.Move {
	in.t.Helper()
	moves, err := in.journal.MovesForArtifact(context.Background(), in.artifact)
	if err != nil {
		in.t.Fatalf("reading the move journal: %v", err)
	}
	return moves
}

func (in *installation) localHash() string {
	b, err := os.ReadFile(in.path)
	if err != nil {
		return "absent"
	}
	return sha256HexOf(b)
}

func objectDigest(t *testing.T, medium transport.Medium, key string) string {
	t.Helper()
	rc, err := rclone.New().OpenObject(context.Background(), medium, key)
	if err != nil {
		return "absent"
	}
	defer rc.Close()
	h := sha256.New()
	if _, err := io.Copy(h, rc); err != nil {
		t.Fatalf("reading %q: %v", key, err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func requireRefused(t *testing.T, in *installation, report placement.CycleReport, objectBefore string) {
	t.Helper()
	if report.Completed != 0 {
		t.Fatalf("a move completed over an object the journal never recorded: %+v", report.Outcomes)
	}
	if got := objectDigest(t, in.medium, in.key()); got != objectBefore {
		t.Fatalf("the object at the key changed: sha256 %s before, %s after", objectBefore, got)
	}
	if got := in.store.uploads.Load(); got != 0 {
		t.Errorf("%d uploads were sent", got)
	}
	if got := in.store.deletes.Load(); got != 0 {
		t.Errorf("%d deletes were sent to the medium", got)
	}
	if got := in.localHash(); got != sha256HexOf(in.content) {
		t.Errorf("the local copy is %s, want the artifact's %s", got, sha256HexOf(in.content))
	}
	moves := in.moves()
	if len(moves) != 1 || placement.Phase(moves[0].Phase) != placement.Abandoned || moves[0].Error == "" {
		t.Fatalf("want one ABANDONED move with a reason, got %+v", moves)
	}
	assertNoPlacement(t, in.journal, in.artifact, in.medium.ID)
	assertPlacement(t, in.journal, in.artifact, state.MediumLocal, state.PlacementActive, "")
}

func TestNoUploadOverAnObjectTheJournalHasNoRowFor_1707(t *testing.T) {
	fixture := machines.Start(t).Medium(t)
	v1 := []byte("three.dump as 0.8.1 backed it up and moved it to the medium, the only copy of this version")

	for _, suite := range []struct {
		name      string
		encrypted bool
	}{{"plaintext", false}, {"encrypted", true}} {
		t.Run(suite.name+" lost journal, the source writes the name again", func(t *testing.T) {
			medium := fixture.NewBucket(t)
			root := t.TempDir()

			first := newInstallation(t, medium, root, "three.dump", v1, suite.encrypted, nil)
			if report := first.cycle(); report.Completed != 1 {
				t.Fatalf("the first installation's move did not complete: %+v", report.Outcomes)
			}
			key := first.key()
			onTheMedium := objectDigest(t, medium, key)
			if onTheMedium == "absent" {
				t.Fatal("nothing is on the medium after the first move")
			}
			if !suite.encrypted && onTheMedium != sha256HexOf(v1) {
				t.Fatalf("the plaintext object is %s, want %s", onTheMedium, sha256HexOf(v1))
			}

			v2 := []byte("three.dump written again by the source after the rollback, other bytes and another length")
			lost := newInstallation(t, medium, root, "three.dump", v2, suite.encrypted, nil)
			requireRefused(t, lost, lost.cycle(), onTheMedium)

			for i := 0; i < 3; i++ {
				requireRefused(t, lost, lost.cycle(), onTheMedium)
			}
		})

		t.Run(suite.name+" a second installation on the same bucket and prefix", func(t *testing.T) {
			medium := fixture.NewBucket(t)

			first := newInstallation(t, medium, t.TempDir(), "nightly.dump", v1, suite.encrypted, nil)
			if report := first.cycle(); report.Completed != 1 {
				t.Fatalf("the first installation's move did not complete: %+v", report.Outcomes)
			}
			onTheMedium := objectDigest(t, medium, first.key())

			other := []byte("the second installation's nightly.dump, which must not replace the first one's")
			second := newInstallation(t, medium, t.TempDir(), "nightly.dump", other, suite.encrypted, nil)
			requireRefused(t, second, second.cycle(), onTheMedium)
		})
	}

	t.Run("plaintext, a same-size object of other bytes is read back once and refused", func(t *testing.T) {
		medium := fixture.NewBucket(t)
		root := t.TempDir()
		first := newInstallation(t, medium, root, "same.dump", v1, false, nil)
		first.cycle()
		onTheMedium := objectDigest(t, medium, first.key())

		sameSize := make([]byte, len(v1))
		copy(sameSize, "x")
		for i := 1; i < len(sameSize); i++ {
			sameSize[i] = 'y'
		}
		lost := newInstallation(t, medium, root, "same.dump", sameSize, false, nil)
		report := lost.cycle()
		requireRefused(t, lost, report, onTheMedium)
		if got := lost.store.opens.Load(); got != 1 {
			t.Errorf("the object was read back %d times to compare it, want 1", got)
		}
	})

	t.Run("plaintext, lost journal and the very same bytes: the copy is the same copy", func(t *testing.T) {
		medium := fixture.NewBucket(t)
		root := t.TempDir()
		first := newInstallation(t, medium, root, "same.dump", v1, false, nil)
		first.cycle()
		onTheMedium := objectDigest(t, medium, first.key())

		lost := newInstallation(t, medium, root, "same.dump", v1, false, nil)
		if report := lost.cycle(); report.Completed != 1 {
			t.Fatalf("the same bytes at the key stopped the move: %+v", report.Outcomes)
		}
		if got := objectDigest(t, medium, lost.key()); got != onTheMedium {
			t.Errorf("the object changed from %s to %s", onTheMedium, got)
		}
	})
}

type dropsTheConnection struct {
	placement.MediumStore
	half bool
	cut  bool
}

func (s *dropsTheConnection) UploadFromLocal(ctx context.Context, medium transport.Medium, localPath, key string, opts transport.UploadOptions) (transport.UploadResult, error) {
	if s.cut {
		return s.MediumStore.UploadFromLocal(ctx, medium, localPath, key, opts)
	}
	path := localPath
	if s.half {
		b, err := os.ReadFile(localPath)
		if err != nil {
			return transport.UploadResult{}, err
		}
		path = filepath.Join(filepath.Dir(localPath), ".half-of-"+filepath.Base(localPath))
		if err := os.WriteFile(path, b[:len(b)/2], 0o600); err != nil {
			return transport.UploadResult{}, err
		}
		defer os.Remove(path)
	}
	if _, err := s.MediumStore.UploadFromLocal(ctx, medium, path, key, opts); err != nil {
		return transport.UploadResult{}, err
	}
	return transport.UploadResult{}, errors.New("the connection dropped before the answer arrived")
}

func TestOurOwnInterruptedUploadIsResumedOverItsOwnObject_1707(t *testing.T) {
	fixture := machines.Start(t).Medium(t)
	content := []byte("an artifact whose upload was cut off, then picked up again by the next cycle of this installation")

	for _, suite := range []struct {
		name      string
		encrypted bool
	}{{"plaintext", false}, {"encrypted", true}} {
		for _, mode := range []struct {
			name string
			half bool
		}{{"the object landed and the answer was lost", false}, {"half of the object landed", true}} {
			t.Run(suite.name+" "+mode.name, func(t *testing.T) {
				medium := fixture.NewBucket(t)
				drop := &dropsTheConnection{half: mode.half}
				in := newInstallation(t, medium, t.TempDir(), "resume.dump", content, suite.encrypted, func(s placement.MediumStore) placement.MediumStore {
					drop.MediumStore = s
					return drop
				})

				in.cycle()
				afterTheCrash := objectDigest(t, medium, in.key())
				if afterTheCrash == "absent" {
					t.Fatal("the interrupted attempt left nothing on the medium, so this proved nothing")
				}
				moves := in.moves()
				if len(moves) != 1 || placement.Phase(moves[0].Phase) != placement.Copying {
					t.Fatalf("want one move left at COPYING, got %+v", moves)
				}
				if claimed, err := in.journal.DestinationClaimed(context.Background(), moves[0].ID); err != nil || !claimed {
					t.Fatalf("the interrupted move holds no claim on its key (claimed=%v, err=%v)", claimed, err)
				}

				drop.cut = true
				report := in.resume()
				if report.Resumed != 1 || report.Completed != 1 {
					t.Fatalf("our own interrupted attempt was not resumed: %+v", report.Outcomes)
				}
				final := objectDigest(t, medium, in.key())
				if !suite.encrypted && final != sha256HexOf(content) {
					t.Errorf("the object is %s, want the artifact's %s", final, sha256HexOf(content))
				}
				if (suite.encrypted || mode.half) && final == afterTheCrash {
					t.Errorf("the resumed upload did not replace the object of the interrupted attempt (%s)", final)
				}
				if in.localHash() != "absent" {
					t.Error("the local copy is still on disk after the resumed move completed")
				}
				assertPlacement(t, in.journal, in.artifact, medium.ID, state.PlacementActive, state.VerificationContent)
			})
		}
	}
}

type writerThatArrivesFirst struct {
	placement.MediumStore
	bytes []byte
	done  bool
}

func (s *writerThatArrivesFirst) UploadFromLocal(ctx context.Context, medium transport.Medium, localPath, key string, opts transport.UploadOptions) (transport.UploadResult, error) {
	if !s.done {
		s.done = true
		tmp := filepath.Join(filepath.Dir(localPath), ".other-installation")
		if err := os.WriteFile(tmp, s.bytes, 0o600); err != nil {
			return transport.UploadResult{}, err
		}
		defer os.Remove(tmp)
		if _, err := rclone.New().UploadFromLocal(ctx, medium, tmp, key, transport.UploadOptions{}); err != nil {
			return transport.UploadResult{}, err
		}
	}
	return s.MediumStore.UploadFromLocal(ctx, medium, localPath, key, opts)
}

func TestAnObjectThatArrivesBetweenTheCheckAndTheWriteIsNotReplaced_1707(t *testing.T) {
	fixture := machines.Start(t).Medium(t)
	medium := fixture.NewBucket(t)
	theirs := []byte("another installation's upload, landing after this one looked and before it wrote")
	racer := &writerThatArrivesFirst{bytes: theirs}
	in := newInstallation(t, medium, t.TempDir(), "race.dump", []byte("this installation's artifact, which lost the race for the key"), false, func(s placement.MediumStore) placement.MediumStore {
		racer.MediumStore = s
		return racer
	})

	report := in.cycle()

	if report.Completed != 0 {
		t.Fatalf("a move completed after losing the race: %+v", report.Outcomes)
	}
	if got := objectDigest(t, medium, in.key()); got != sha256HexOf(theirs) {
		t.Fatalf("the other installation's object was replaced: sha256 %s", got)
	}
	if got := in.store.deletes.Load(); got != 0 {
		t.Errorf("%d deletes were sent while backing out", got)
	}
	moves := in.moves()
	if len(moves) != 1 || placement.Phase(moves[0].Phase) != placement.Abandoned {
		t.Fatalf("want one ABANDONED move, got %+v", moves)
	}
	if claimed, err := in.journal.DestinationClaimed(context.Background(), moves[0].ID); err != nil || claimed {
		t.Errorf("the claim on a key somebody else holds was kept (claimed=%v, err=%v)", claimed, err)
	}
}
