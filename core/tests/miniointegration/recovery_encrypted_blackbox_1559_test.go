package miniointegration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/copycrypt"
	"github.com/retnd/retnd/core/internal/keycustody"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/secretref"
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
	external   bool
	suiteID    string
	name       string
	artifact   model.ArtifactID
	content    []byte
	cipher     []byte
	key        string
	bucket     transport.Medium
	proxy      *recordingProxy
	dir        string
}

func newEncryptedWorld1559(t *testing.T, fixture *machines.Medium, bin, suiteID string, external bool, name string) *encryptedWorld1559 {
	t.Helper()
	ctx := context.Background()
	w := &encryptedWorld1559{dir: t.TempDir(), external: external, name: name, suiteID: suiteID}
	w.content = bytes.Repeat([]byte("the only copy of this backup is encrypted. "), 6000)
	w.artifact = model.ArtifactID{Set: model.BackupSetID{Source: bbSource, Set: bbSet}, Name: name}
	w.bucket = fixture.NewBucket(t)
	w.proxy = startRecordingProxy(t, fixture.Endpoint, w.bucket.Bucket)
	w.dbPath = filepath.Join(w.dir, "state.db")
	remoteDir, localDir := filepath.Join(w.dir, "remote"), filepath.Join(w.dir, "local")
	for _, d := range []string{remoteDir, localDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	provider := "    managed: true\n"
	suite, ok := copycrypt.Lookup(suiteID)
	if !ok {
		t.Fatalf("no suite %s", suiteID)
	}
	if external {
		keyDir := filepath.Join(w.dir, "external")
		if err := os.MkdirAll(keyDir, 0o700); err != nil {
			t.Fatal(err)
		}
		secret, _, err := suite.Generate()
		if err != nil {
			t.Fatal(err)
		}
		w.keyFile = filepath.Join(keyDir, "identity.txt")
		if err := os.WriteFile(w.keyFile, append(append([]byte(nil), secret...), '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
		provider = "    external:\n      file: " + w.keyFile + "\n"
	}
	cfg := "poll_interval: 15m\n" +
		"state:\n  database: " + w.dbPath + "\n" +
		"retained_copy_encryption:\n  mode: required\n  key_provider:\n" + provider +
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

	journal, err := state.Open(ctx, w.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	recipient := ""
	if external {
		store, err := keycustody.Open(keycustody.DirBeside(w.configPath), keycustody.NewJournalRegistry(journal), suite)
		if err != nil {
			t.Fatal(err)
		}
		rec, err := store.RegisterExternal(ctx, secretref.Ref{File: w.keyFile}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		w.keyID, recipient = rec.ID, rec.Recipient
	} else {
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
		keys, err := keycustody.NewJournalRegistry(journal).Keys(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range keys {
			if k.ID == w.keyID {
				recipient = k.Recipient
			}
		}
	}
	if recipient == "" {
		t.Fatalf("no recipient for %s", w.keyID)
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

func (w *encryptedWorld1559) addSecondBackup(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	second := model.ArtifactID{Set: w.artifact.Set, Name: "second-" + w.name}
	key, err := transport.MediumKey(w.bucket.Prefix, second)
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "second.bin")
	if err := os.WriteFile(src, w.cipher, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := rclone.New().UploadFromLocal(ctx, w.bucket, src, key, transport.UploadOptions{}); err != nil {
		t.Fatal(err)
	}
	journal, err := state.Open(ctx, w.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = journal.Close() }()
	seedArtifactOnMedium(t, journal, second, key, w.content, bbMedium, time.Now().UTC())
	suite, _ := copycrypt.Lookup(w.suiteID)
	if err := journal.RecordPlacementEncryption(ctx, second, bbMedium, state.PlacementEncryption{
		FormatID: suite.ID(), FormatVersion: suite.Version(), KeyID: w.keyID,
		StoredHash: sha256HexOf(w.cipher), StoredHashAlg: "sha256", StoredSize: int64(len(w.cipher)),
	}); err != nil {
		t.Fatal(err)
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

func shellWord1559(s string) string {
	if s != "" && strings.Trim(s, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_@%+=:,./-") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func (w *encryptedWorld1559) requireRefusal(t *testing.T, bin, what string) string {
	t.Helper()
	w.proxy.reset()
	out := "restored/" + what
	res := runRetnd(t, bin, "recover", "--config", w.configPath, w.artifact.String(), "--to", out, "--acknowledge-cost")
	text := res.Stdout + res.Stderr
	if res.Exit != exitCopyEncrypted1559 {
		t.Fatalf("%s: recover exited %d, want %d\n%s", what, res.Exit, exitCopyEncrypted1559, text)
	}
	keyFlag, absent := "--bundle", "--identity"
	if w.external {
		keyFlag, absent = "--identity", "--bundle"
	}
	for _, want := range []string{w.keyID, "does not decrypt", "encryption decrypt", keyFlag, sha256HexOf(w.content), sha256HexOf(w.cipher), "fetch the object " + shellWord1559(w.key) + " from"} {
		if !strings.Contains(text, want) {
			t.Errorf("%s: the refusal does not say %q\n%s", what, want, text)
		}
	}
	if strings.Contains(text, absent) {
		t.Errorf("%s: the refusal names %s, which this key does not use\n%s", what, absent, text)
	}
	if strings.Contains(text, "checksum recorded when this backup was ingested") {
		t.Errorf("%s: the refusal is the old mismatch sentence\n%s", what, text)
	}
	tl := w.proxy.tally()
	if len(tl.objectReads) != 0 || len(tl.mutations) != 0 || len(tl.restores) != 0 {
		t.Errorf("%s: the refusal touched the provider: %s", what, tl)
	}
	return text
}

func (w *encryptedWorld1559) printedCommand(t *testing.T, text string) string {
	t.Helper()
	start := strings.Index(text, "retnd encryption decrypt <object>")
	end := strings.Index(text, "--out <file>")
	if start < 0 || end < start {
		t.Fatalf("no decrypt command in the refusal:\n%s", text)
	}
	return text[start : end+len("--out <file>")]
}

func (w *encryptedWorld1559) runPrinted(t *testing.T, bin, text, what string) (exit int, out string, opened []byte) {
	t.Helper()
	obj := filepath.Join(w.dir, "fetched "+what+"'s")
	w.fetchObject(t, obj)
	keyArg := w.keyFile
	if !w.external {
		keyArg = filepath.Join(w.dir, "bundle-"+what+".json")
		if res := runRetnd(t, bin, "encryption", "key", "export", w.keyID, "--config", w.configPath, "--out", keyArg); res.Exit != 0 {
			t.Fatalf("key export exited %d\n%s%s", res.Exit, res.Stdout, res.Stderr)
		}
	}
	dest := filepath.Join(w.dir, "opened "+what+"'s")
	line := w.printedCommand(t, text)
	line = strings.Replace(line, "retnd", shellWord1559(bin), 1)
	line = strings.Replace(line, "<object>", shellWord1559(obj), 1)
	line = strings.Replace(line, "<bundle>", shellWord1559(keyArg), 1)
	line = strings.Replace(line, "<identity-file>", shellWord1559(keyArg), 1)
	line = strings.Replace(line, "<file>", shellWord1559(dest), 1)
	cmd := exec.Command("sh", "-c", line)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}
	combined, err := cmd.CombinedOutput()
	exit = 0
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("running the printed line %q: %v", line, err)
		}
		exit = ee.ExitCode()
	}
	body, rerr := os.ReadFile(dest)
	if exit == 0 && rerr != nil {
		t.Fatalf("%s: the printed line succeeded and left no file: %v", what, rerr)
	}
	if exit != 0 && rerr == nil {
		t.Fatalf("%s: the printed line failed and left %s behind", what, dest)
	}
	return exit, string(combined), body
}

func TestBlackBox_AnEncryptedOnlyCopyIsRefusedClearlyAndThePrintedLineOpensIt_1559(t *testing.T) {
	fixture := machines.Start(t).Medium(t)
	bin := builtRetnd(t)
	for _, suiteID := range []string{"age/v1", "age-pq/v1"} {
		for _, external := range []bool{false, true} {
			kind := "managed"
			if external {
				kind = "external"
			}
			t.Run(strings.ReplaceAll(suiteID, "/", "_")+"_"+kind, func(t *testing.T) {
				w := newEncryptedWorld1559(t, fixture, bin, suiteID, external, "2026-10-11 it's 03h.dump")

				text := w.requireRefusal(t, bin, "first")

				w.proxy.reset()
				scrub := runRetnd(t, bin, "scrub", "--config", w.configPath, "--content", "--allow-egress", "--medium", bbMedium, w.artifact.String(), "--json")
				if scrub.Exit != 0 {
					t.Fatalf("the scrub of a good encrypted copy exited %d\n%s%s", scrub.Exit, scrub.Stdout, scrub.Stderr)
				}
				if p := w.copyState(t); p.ConsecutiveFailures != 0 || p.Status != state.PlacementActive {
					t.Fatalf("the scrub left the good copy as %+v", p)
				}
				w.requireRefusal(t, bin, "after-scrub")

				w.addSecondBackup(t)
				w.proxy.reset()
				set := runRetnd(t, bin, "recover", "--config", w.configPath, "--set", bbSource+"/"+bbSet, "--to", "restored/set", "--acknowledge-cost")
				setText := set.Stdout + set.Stderr
				if set.Exit != 32 {
					t.Fatalf("recovering a set of two encrypted-only backups exited %d, want 32 (nothing was recovered)\n%s", set.Exit, setText)
				}
				for _, want := range []string{"recovered: 0", "encrypted, open by hand: 2"} {
					if !strings.Contains(setText, want) {
						t.Errorf("the set summary does not say %q\n%s", want, setText)
					}
				}
				if strings.Contains(setText, "not a restore point 2") {
					t.Errorf("the set plan still calls encrypted backups not restore points\n%s", setText)
				}
				if tl := w.proxy.tally(); len(tl.objectReads) != 0 {
					t.Errorf("the set refusal read an object: %s", tl)
				}

				exit, out, opened := w.runPrinted(t, bin, text, "good")
				if exit != 0 || !bytes.Equal(opened, w.content) || sha256HexOf(opened) != sha256HexOf(w.content) {
					t.Fatalf("the printed line, run as printed, exited %d and did not give back the backup\n%s", exit, out)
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
				if exit, out, _ := w.runPrinted(t, bin, text, "flipped"); exit == 0 {
					t.Fatalf("the printed line opened an object with a flipped byte\n%s", out)
				}
				if p := w.copyState(t); p.ConsecutiveFailures != 0 {
					t.Fatalf("the refusals marked the copy %+v", p)
				}
			})
		}
	}
}
