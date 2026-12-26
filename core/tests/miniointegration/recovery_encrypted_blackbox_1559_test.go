package miniointegration_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/copycrypt"
	"github.com/retnd/retnd/core/internal/keycustody"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
	"github.com/retnd/retnd/core/internal/transport"
	"github.com/retnd/retnd/core/internal/transport/rclone"
	"github.com/retnd/retnd/core/tests/machines"
)

const exitCopyEncrypted1559 = 44

type encryptedWorld1559 struct {
	configPath string
	dbPath     string
	keyID      string
	keyFile    string
	artifact   model.ArtifactID
	content    []byte
	cipher     []byte
	key        string
	bucket     transport.Medium
	proxy      *recordingProxy
	dir        string
}

func newEncryptedWorld1559(t *testing.T, fixture *machines.Medium, bin, suiteID string) *encryptedWorld1559 {
	t.Helper()
	ctx := context.Background()
	w := &encryptedWorld1559{dir: t.TempDir()}
	w.content = bytes.Repeat([]byte("the only copy of this backup is encrypted. "), 6000)
	w.artifact = model.ArtifactID{Set: model.BackupSetID{Source: bbSource, Set: bbSet}, Name: bbArtName}
	w.bucket = fixture.NewBucket(t)
	w.proxy = startRecordingProxy(t, fixture.Endpoint, w.bucket.Bucket)
	w.dbPath = filepath.Join(w.dir, "state.db")
	remoteDir, localDir := filepath.Join(w.dir, "remote"), filepath.Join(w.dir, "local")
	for _, d := range []string{remoteDir, localDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cfg := "poll_interval: 15m\n" +
		"state:\n  database: " + w.dbPath + "\n" +
		"retained_copy_encryption:\n  mode: required\n  key_provider:\n    managed: true\n" +
		"sources:\n" +
		"  - id: " + bbSource + "\n" +
		"    backup_sets:\n" +
		"      - id: " + bbSet + "\n" +
		"        remote:\n          type: local\n" +
		"        remote_path: " + remoteDir + "\n" +
		"        local_path: " + localDir + "\n" +
		"        completion:\n          strategy: stable\n          stable_for: 10m\n" +
		"        stale_after: 30h\n" +
		"storage_mediums:\n" +
		"  - id: " + bbMedium + "\n" +
		"    type: s3\n" +
		"    region: " + fixture.Region + "\n" +
		"    endpoint: " + w.proxy.URL + "\n" +
		"    bucket: " + w.bucket.Bucket + "\n" +
		"    credentials:\n      file: " + fixture.CredentialsFile + "\n" +
		"retention:\n  timezone: UTC\n  week_starts_on: monday\n"
	w.configPath = filepath.Join(w.dir, "config.yaml")
	if err := os.WriteFile(w.configPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	res := runRetnd(t, bin, "encryption", "key", "create", "--config", w.configPath, "--suite", suiteID, "--json")
	if res.Exit != 0 {
		t.Fatalf("key create exited %d\nstdout: %s\nstderr: %s", res.Exit, res.Stdout, res.Stderr)
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(res.Stdout), &created); err != nil || created.ID == "" {
		t.Fatalf("key create printed %q (%v)", res.Stdout, err)
	}
	w.keyID = created.ID
	w.keyFile = filepath.Join(keycustody.DirBeside(w.configPath), w.keyID+".key")

	journal, err := state.Open(ctx, w.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := keycustody.NewJournalRegistry(journal).Keys(ctx)
	if err != nil {
		t.Fatal(err)
	}
	recipient := ""
	for _, k := range keys {
		if k.ID == w.keyID {
			recipient = k.Recipient
		}
	}
	suite, ok := copycrypt.Lookup(suiteID)
	if !ok || recipient == "" {
		t.Fatalf("no suite %s or no recipient for %s", suiteID, w.keyID)
	}
	var sealed bytes.Buffer
	aw, err := suite.Seal(&sealed, recipient)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := aw.Write(w.content); err != nil {
		t.Fatal(err)
	}
	if err := aw.Close(); err != nil {
		t.Fatal(err)
	}
	w.cipher = sealed.Bytes()

	w.key, err = transport.MediumKey(w.bucket.Prefix, w.artifact)
	if err != nil {
		t.Fatal(err)
	}
	w.putObject(t, w.cipher)
	w.proxy.reset()

	seedArtifactOnMedium(t, journal, w.artifact, w.key, w.content, bbMedium, time.Now().UTC())
	if err := journal.RecordPlacementEncryption(ctx, w.artifact, bbMedium, state.PlacementEncryption{
		FormatID: suite.ID(), FormatVersion: suite.Version(), KeyID: w.keyID,
		StoredHash: sha256HexOf(w.cipher), StoredHashAlg: "sha256", StoredSize: int64(len(w.cipher)),
	}); err != nil {
		t.Fatal(err)
	}
	if err := journal.Close(); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *encryptedWorld1559) putObject(t *testing.T, body []byte) {
	t.Helper()
	src := filepath.Join(t.TempDir(), "object.bin")
	if err := os.WriteFile(src, body, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := rclone.New().UploadFromLocal(context.Background(), w.bucket, src, w.key, transport.UploadOptions{}); err != nil {
		t.Fatalf("putting the object in the bucket: %v", err)
	}
}

func (w *encryptedWorld1559) fetchObject(t *testing.T, to string) {
	t.Helper()
	rc, err := rclone.New().OpenObject(context.Background(), w.bucket, w.key)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	body, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, body, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (w *encryptedWorld1559) copyState(t *testing.T) state.Placement {
	t.Helper()
	journal, err := state.Open(context.Background(), w.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = journal.Close() }()
	rec, err := journal.Get(context.Background(), w.artifact)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range rec.Placements {
		if p.Medium == bbMedium {
			return p
		}
	}
	t.Fatal("no copy on the medium")
	return state.Placement{}
}

func (w *encryptedWorld1559) requireRefusal(t *testing.T, bin, what string) {
	t.Helper()
	w.proxy.reset()
	out := "restored/" + what
	res := runRetnd(t, bin, "recover", "--config", w.configPath, w.artifact.String(), "--to", out, "--acknowledge-cost")
	text := res.Stdout + res.Stderr
	if res.Exit != exitCopyEncrypted1559 {
		t.Fatalf("%s: recover exited %d, want %d\n%s", what, res.Exit, exitCopyEncrypted1559, text)
	}
	for _, want := range []string{w.keyID, "does not decrypt", "encryption decrypt", sha256HexOf(w.content), sha256HexOf(w.cipher), w.key} {
		if !strings.Contains(text, want) {
			t.Errorf("%s: the refusal does not say %q\n%s", what, want, text)
		}
	}
	if strings.Contains(text, "checksum recorded when this backup was ingested") {
		t.Errorf("%s: the refusal is the old mismatch sentence\n%s", what, text)
	}
	tl := w.proxy.tally()
	if len(tl.objectReads) != 0 || len(tl.mutations) != 0 || len(tl.restores) != 0 {
		t.Errorf("%s: the refusal touched the provider: %s", what, tl)
	}
	t.Logf("%s: exit %d: %s", what, res.Exit, strings.TrimSpace(text))
}

func (w *encryptedWorld1559) manualRecover(t *testing.T, bin, what string) runResult {
	t.Helper()
	obj := filepath.Join(w.dir, "fetched-"+what)
	w.fetchObject(t, obj)
	bundle := filepath.Join(w.dir, "bundle-"+what+".json")
	if res := runRetnd(t, bin, "encryption", "key", "export", w.keyID, "--config", w.configPath, "--out", bundle); res.Exit != 0 {
		t.Fatalf("key export exited %d\n%s%s", res.Exit, res.Stdout, res.Stderr)
	}
	out := filepath.Join(w.dir, "opened-"+what)
	res := runRetnd(t, bin, "encryption", "decrypt", obj, "--bundle", bundle, "--digest", sha256HexOf(w.content), "--stored-digest", sha256HexOf(w.cipher), "--out", out)
	t.Logf("%s: decrypt exit %d: %s%s", what, res.Exit, strings.TrimSpace(res.Stdout), strings.TrimSpace(res.Stderr))
	opened, err := os.ReadFile(out)
	if res.Exit == 0 {
		if err != nil || !bytes.Equal(opened, w.content) {
			t.Fatalf("%s: the opened file is not the artifact (%v)", what, err)
		}
		sum := sha256.Sum256(opened)
		if hex.EncodeToString(sum[:]) != sha256HexOf(w.content) {
			t.Fatalf("%s: the opened file does not hash to the recorded digest", what)
		}
	} else if err == nil {
		t.Fatalf("%s: a failed decrypt left %s behind", what, out)
	}
	return res
}

func TestBlackBox_AnEncryptedOnlyCopyIsRefusedClearlyAndOpensByHand_1559(t *testing.T) {
	fixture := machines.Start(t).Medium(t)
	bin := builtRetnd(t)
	for _, suiteID := range []string{"age/v1", "age-pq/v1"} {
		t.Run(strings.ReplaceAll(suiteID, "/", "_"), func(t *testing.T) {
			w := newEncryptedWorld1559(t, fixture, bin, suiteID)

			w.requireRefusal(t, bin, "first")

			w.proxy.reset()
			scrub := runRetnd(t, bin, "scrub", "--config", w.configPath, "--content", "--allow-egress", "--medium", bbMedium, w.artifact.String(), "--json")
			t.Logf("scrub --content: exit %d: %s%s", scrub.Exit, strings.TrimSpace(scrub.Stdout), strings.TrimSpace(scrub.Stderr))
			if scrub.Exit != 0 {
				t.Fatalf("the scrub of a good encrypted copy exited %d", scrub.Exit)
			}
			if p := w.copyState(t); p.ConsecutiveFailures != 0 || p.Status != state.PlacementActive {
				t.Fatalf("the scrub left the good copy as %+v", p)
			}
			w.requireRefusal(t, bin, "after-scrub")

			if res := w.manualRecover(t, bin, "good"); res.Exit != 0 {
				t.Fatalf("the documented manual way failed with exit %d", res.Exit)
			}

			if err := os.Rename(w.keyFile, w.keyFile+".gone"); err != nil {
				t.Fatal(err)
			}
			w.requireRefusal(t, bin, "key-gone")
			if err := os.Rename(w.keyFile+".gone", w.keyFile); err != nil {
				t.Fatal(err)
			}

			flipped := append([]byte(nil), w.cipher...)
			flipped[len(flipped)/2] ^= 1
			w.putObject(t, flipped)
			w.requireRefusal(t, bin, "flipped")
			if res := w.manualRecover(t, bin, "flipped"); res.Exit == 0 {
				t.Fatal("the manual way opened an object with a flipped byte")
			}
			if p := w.copyState(t); p.ConsecutiveFailures != 0 {
				t.Fatalf("the refusals marked the copy %+v", p)
			}
		})
	}
}
