package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/app"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/copycrypt"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/recovery/export"
	"github.com/retnd/retnd/core/internal/state"
	"github.com/retnd/retnd/core/internal/transport"
)

const codeEncrypted1559 = "RECOVERY_COPY_ENCRYPTED"

type encCell1559 struct {
	f         *recoveryFixture
	keyID     string
	recipient string
	suite     copycrypt.Suite
	external  bool
	keyFile   string
	artifact  model.ArtifactID
	object    string
	cipher    []byte
}

func sealFor1559(t *testing.T, suite copycrypt.Suite, recipient string, plain []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	w, err := suite.Seal(&out, recipient)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(plain); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func encryptedFixture1559(t *testing.T, suite copycrypt.Suite, external bool, opts fixtureOpts) *encCell1559 {
	t.Helper()
	ctx := context.Background()
	c := &encCell1559{suite: suite, external: external}
	inner := opts.cfg
	if external {
		ck := newCommandKey1513(t, "ok", suite)
		c.keyFile = ck.ref.Command[3]
		opts.cfg = func(cfg *config.Config) {
			cfg.Sources[0].BackupSets[0].RetainedCopyEncryption = config.RetainedCopyEncryption{
				Mode:        config.RetainedCopyEncryptionRequired,
				KeyProvider: config.RetainedCopyKeyProvider{External: ck.source()},
			}
			requireRecoveryTest(cfg)
			if inner != nil {
				inner(cfg)
			}
		}
		c.f = newRecoveryFixture(t, opts)
		fileBacked(t, c.f)
		rec, err := c.f.b.keys.RegisterExternal(ctx, ck.ref, time.Now())
		if err != nil {
			t.Fatalf("RegisterExternal: %v", err)
		}
		c.keyID, c.recipient = rec.ID, rec.Recipient
	} else {
		opts.cfg = func(cfg *config.Config) {
			requireEncryption(cfg)
			requireRecoveryTest(cfg)
			if inner != nil {
				inner(cfg)
			}
		}
		c.f = newRecoveryFixture(t, opts)
		fileBacked(t, c.f)
		st, err := c.f.b.CreateEncryptionKey(ctx, suite.ID())
		if err != nil {
			t.Fatalf("CreateEncryptionKey: %v", err)
		}
		c.keyID = st.ID
		keys, err := c.f.b.keys.Keys(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range keys {
			if k.ID == c.keyID {
				c.recipient = k.Recipient
			}
		}
		dir, err := c.f.b.keys.dir()
		if err != nil {
			t.Fatal(err)
		}
		c.keyFile = filepath.Join(dir, c.keyID+".key")
	}
	c.artifact = seedComplete(t, c.f, "enc.dump", "warm")
	c.object = "prefix/enc.dump"
	c.cipher = sealFor1559(t, suite, c.recipient, c.f.data)
	c.f.store.mu.Lock()
	c.f.store.objects[c.object] = c.cipher
	c.f.store.mu.Unlock()
	c.record(t, c.keyID, c.cipher)
	c.f.artifact = c.artifact.String()
	return c
}

func (c *encCell1559) record(t *testing.T, keyID string, cipher []byte) {
	t.Helper()
	if err := c.f.b.journal.RecordPlacementEncryption(context.Background(), c.artifact, "warm", state.PlacementEncryption{
		FormatID: c.suite.ID(), FormatVersion: c.suite.Version(), KeyID: keyID,
		StoredHash: sha(cipher), StoredHashAlg: "sha256", StoredSize: int64(len(cipher)),
	}); err != nil {
		t.Fatalf("recording the encrypted copy: %v", err)
	}
}

func (c *encCell1559) loseTheKey(t *testing.T) {
	t.Helper()
	if err := os.Rename(c.keyFile, c.keyFile+".gone"); err != nil {
		t.Fatal(err)
	}
}

func eachCell1559(t *testing.T, opts fixtureOpts, run func(t *testing.T, c *encCell1559)) {
	t.Helper()
	for _, suite := range copycrypt.Suites() {
		for _, external := range []bool{false, true} {
			kind := "managed"
			if external {
				kind = "external"
			}
			t.Run(strings.ReplaceAll(suite.ID(), "/", "_")+"_"+kind, func(t *testing.T) {
				run(t, encryptedFixture1559(t, suite, external, opts))
			})
		}
	}
}

func recoverNow1559(t *testing.T, c *encCell1559, target RecoveryTarget, out io.Writer) (RecoveryResult, error) {
	t.Helper()
	res, _, err := c.f.b.RecoverNow(context.Background(), c.f.session(), RecoveryRequest{ArtifactID: c.f.artifact, Target: target, AcknowledgeCost: true}, out)
	return res, err
}

func noLeftovers1559(t *testing.T, c *encCell1559) {
	t.Helper()
	if e := c.f.stagingEntries(t); len(e) != 0 {
		t.Fatalf("staging holds %v", e)
	}
}

func requireRefusal1559(t *testing.T, c *encCell1559, what string, err error) *RecoveryError {
	t.Helper()
	re, ok := AsRecoveryError(err)
	if !ok || re.Code != codeEncrypted1559 {
		t.Fatalf("%s = %v, want %s", what, err, codeEncrypted1559)
	}
	keyWords, absent := []string{"--bundle <bundle>", "encryption key import --bundle"}, "--identity"
	if c.external {
		keyWords, absent = []string{"--identity <identity-file>", "no bundle"}, "--bundle"
	}
	for _, want := range append(keyWords, c.keyID, c.suite.ID(), "does not decrypt", "encryption decrypt", "docs/recovery.md", sha(c.f.data), sha(c.cipher), c.object, "nothing was read") {
		if !strings.Contains(re.Message, want) {
			t.Errorf("%s: the refusal does not say %q: %s", what, want, re.Message)
		}
	}
	if strings.Contains(re.Message, absent) {
		t.Errorf("%s: the refusal names %s, which key %s does not use: %s", what, absent, c.keyID, re.Message)
	}
	if want := "--digest " + sha(c.f.data) + " --stored-digest " + sha(c.cipher); !strings.Contains(re.Message, want) {
		t.Errorf("%s: the command does not carry %q in that order: %s", what, want, re.Message)
	}
	for _, bad := range []string{"checksum recorded when this backup was ingested", "size mismatch"} {
		if strings.Contains(re.Message, bad) {
			t.Errorf("%s: the refusal is the old mismatch sentence: %s", what, re.Message)
		}
	}
	return re
}

func nothingHappened1559(t *testing.T, c *encCell1559) {
	t.Helper()
	noReads1559(t, c)
	noLeftovers1559(t, c)
}

func noReads1559(t *testing.T, c *encCell1559) {
	t.Helper()
	if n := c.f.store.opens.Load() + c.f.store.rangeOpens.Load(); n != 0 {
		t.Fatalf("the copy was opened %d times for a refusal", n)
	}
	if c.f.store.statuses.Load() != 0 || c.f.store.restores.Load() != 0 {
		t.Fatal("the provider was asked something for a refusal")
	}
	claim := claimOf(t, c.f, c.artifact, "warm")
	if claim.ConsecutiveFailures != 0 || claim.Status != state.PlacementActive {
		t.Fatalf("the refusal changed the copy: %+v", claim)
	}
	scrubs, err := c.f.b.journal.Get(context.Background(), c.artifact)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range scrubs.Placements {
		if p.RecoveryState == state.RecoveryFailed {
			t.Fatalf("the copy on %s was recorded as failing a recovery", p.Medium)
		}
	}
}

func TestEveryServerSideTargetRefusesAnEncryptedOnlyCopyBeforeReadingIt_1559(t *testing.T) {
	targets := map[string]RecoveryTarget{
		"staging": stagingTo("out/enc.dump"),
		"storage": {Kind: "storage", Medium: "other", Key: "rec/enc.dump"},
	}
	eachCell1559(t, fixtureOpts{}, func(t *testing.T, c *encCell1559) {
		for name, target := range targets {
			_, err := recoverNow1559(t, c, target, nil)
			_ = requireRefusal1559(t, c, name, err)
		}
		nothingHappened1559(t, c)
	})
}

func TestTheSourceHostTargetRefusesBeforeProbingOrWritingAnything_1559(t *testing.T) {
	var host *sourceHost
	opts := fixtureOpts{
		cfg: sftpSet(false),
		wrap: func(s *recoveryStore) transport.Transport {
			host = &sourceHost{recoveryStore: s, files: map[string][]byte{}, folders: map[string]bool{}}
			return host
		},
	}
	eachCell1559(t, opts, func(t *testing.T, c *encCell1559) {
		_, err := recoverNow1559(t, c, ackedSource(t, c.f, ""), nil)
		_ = requireRefusal1559(t, c, "source host", err)
		if host.probes.Load() != 0 || len(host.files) != 0 || len(host.folders) != 0 {
			t.Fatalf("the source host was touched: %d probes, %d files, %d folders", host.probes.Load(), len(host.files), len(host.folders))
		}
		nothingHappened1559(t, c)
	})
}

func TestADownloadRefusesAnEncryptedOnlyCopyAtTheMintAndAtTheRedeem_1559(t *testing.T) {
	smallChunks(t)
	eachCell1559(t, fixtureOpts{}, func(t *testing.T, c *encCell1559) {
		var out bytes.Buffer
		_, err := recoverNow1559(t, c, RecoveryTarget{Kind: "download"}, &out)
		_ = requireRefusal1559(t, c, "download", err)
		if out.Len() != 0 {
			t.Fatalf("%d bytes were sent", out.Len())
		}
		nothingHappened1559(t, c)
	})
}

func TestARefusalIsTheSameWhetherOrNotTheKeyResolvesHere_1559(t *testing.T) {
	eachCell1559(t, fixtureOpts{}, func(t *testing.T, c *encCell1559) {
		c.loseTheKey(t)
		restartCustody1513(c.f)
		_, err := recoverNow1559(t, c, stagingTo("out/enc.dump"), nil)
		_ = requireRefusal1559(t, c, "key gone", err)
		nothingHappened1559(t, c)
	})
}

func TestTheRefusalNeverCarriesKeyMaterial_1559(t *testing.T) {
	eachCell1559(t, fixtureOpts{}, func(t *testing.T, c *encCell1559) {
		material := materialFor1559(t, c)
		_, err := recoverNow1559(t, c, stagingTo("out/enc.dump"), nil)
		re := requireRefusal1559(t, c, "refusal", err)
		if strings.Contains(re.Message, material) || strings.Contains(c.f.log.String(), material) {
			t.Fatal("key material reached the refusal or the log")
		}
		if strings.Contains(re.Message, c.recipient) {
			t.Fatal("the recipient reached the refusal")
		}
	})
}

func TestTheBulkPlanSaysEncryptedBeforeAnythingIsReadAndNeverUnrecoverable_1559(t *testing.T) {
	eachCell1559(t, fixtureOpts{}, func(t *testing.T, c *encCell1559) {
		plan, err := c.f.b.PlanRecoverMany(context.Background(), RecoverManyRequest{Artifacts: []string{c.f.artifact}, Target: stagingTo("bulk"), AcknowledgeCost: true})
		if err != nil {
			t.Fatal(err)
		}
		it := plan.Items[0]
		if it.Status == RecoverManyReady || it.Status == RecoverManyUnrecoverable || it.Code != codeEncrypted1559 || !strings.Contains(it.Message, c.keyID) {
			t.Fatalf("plan item = %+v, want it not ready, not unrecoverable, with %s naming %s", it, codeEncrypted1559, c.keyID)
		}
		res, err := c.f.b.RecoverMany(context.Background(), c.f.session(), RecoverManyRequest{Artifacts: []string{c.f.artifact}, Target: stagingTo("bulk"), AcknowledgeCost: true}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if res.Totals.Recovered != 0 || res.Totals.Failed != 0 {
			t.Fatalf("a refusal counted as %+v", res.Totals)
		}
		noReads1559(t, c)
	})
}

func TestARecoveryTestOfAnEncryptedOnlyCopyCouldNotCompleteAndNeverFails_1559(t *testing.T) {
	eachCell1559(t, fixtureOpts{}, func(t *testing.T, c *encCell1559) {
		stages := &stubStages{script: "pg-check.local.sh"}
		withStages(c.f, stages)
		res, err := c.f.b.RunRecoveryTest(context.Background(), setID(t), RecoveryTestOptions{ArtifactID: c.f.artifact, AcknowledgeCost: true})
		if err != nil {
			t.Fatal(err)
		}
		if res.State != state.RecoveryCouldNotComplete || (res.DigestMatched != nil && !*res.DigestMatched) {
			t.Fatalf("recovery test = %q / %v (%s), want could_not_complete and no digest verdict", res.State, res.DigestMatched, res.Reason)
		}
		for _, want := range []string{c.keyID, "does not decrypt", "docs/recovery.md"} {
			if !strings.Contains(res.Reason, want) {
				t.Fatalf("the reason does not say %q: %s", want, res.Reason)
			}
		}
		if len(res.Reason) > 240 {
			t.Fatalf("the reason is %d characters, more than the 240 that are kept: %s", len(res.Reason), res.Reason)
		}
		if stages.ran() != 0 {
			t.Fatal("a validator ran")
		}
		nothingHappened1559(t, c)
	})
}

func plainCopyBeside1559(t *testing.T, suite copycrypt.Suite) *encCell1559 {
	t.Helper()
	c := encryptedFixture1559(t, suite, false, fixtureOpts{})
	a := seedComplete(t, c.f, "both.dump", "local", "warm")
	c.f.store.mu.Lock()
	c.f.store.objects["prefix/both.dump"] = sealFor1559(t, suite, c.recipient, c.f.data)
	cipher := c.f.store.objects["prefix/both.dump"]
	c.f.store.mu.Unlock()
	if err := c.f.b.journal.RecordPlacementEncryption(context.Background(), a, "warm", state.PlacementEncryption{
		FormatID: suite.ID(), FormatVersion: suite.Version(), KeyID: c.keyID,
		StoredHash: sha(cipher), StoredHashAlg: "sha256", StoredSize: int64(len(cipher)),
	}); err != nil {
		t.Fatal(err)
	}
	c.artifact, c.f.artifact, c.cipher, c.object = a, a.String(), cipher, "prefix/both.dump"
	return c
}

func TestAPlaintextCopyBesideAnEncryptedOneIsUsedAsBefore_1559(t *testing.T) {
	for _, suite := range copycrypt.Suites() {
		t.Run(suite.ID(), func(t *testing.T) {
			c := plainCopyBeside1559(t, suite)
			res, err := recoverNow1559(t, c, stagingTo("out/both.dump"), nil)
			if err != nil {
				t.Fatalf("recover: %v", err)
			}
			got, rerr := os.ReadFile(res.Path)
			if rerr != nil || !bytes.Equal(got, c.f.data) || res.Copy != "local" {
				t.Fatalf("recovered from %q, %v", res.Copy, rerr)
			}
			if c.f.store.opens.Load() != 0 {
				t.Fatal("the encrypted copy was read")
			}
			if _, err := recoverNow1559(t, c, stagingTo("out/named.dump"), nil); err != nil {
				t.Fatalf("best-available with both: %v", err)
			}
		})
	}
}

func TestNamingTheEncryptedCopyIsRefusedEvenWhenAPlaintextOneExists_1559(t *testing.T) {
	c := plainCopyBeside1559(t, copycrypt.Default())
	_, _, err := c.f.b.RecoverNow(context.Background(), c.f.session(), RecoveryRequest{ArtifactID: c.f.artifact, Copy: "warm", Target: stagingTo("x"), AcknowledgeCost: true}, nil)
	_ = requireRefusal1559(t, c, "named copy", err)
	if c.f.store.opens.Load() != 0 {
		t.Fatal("the named encrypted copy was read")
	}
}

func providerProbePlan1559(t *testing.T, c *encCell1559) (*configState, recoveryPlan) {
	t.Helper()
	rec, err := c.f.b.journal.Get(context.Background(), c.artifact)
	if err != nil {
		t.Fatal(err)
	}
	st := c.f.b.state.Load()
	m, _, err := app.MediumFor(st.inner.Config, "warm")
	if err != nil {
		t.Fatal(err)
	}
	return st, recoveryPlan{rec: rec, resolved: export.Resolution{Copy: export.Copy{Medium: "warm"}}, medium: m}
}

func TestTheProviderChecksumProbeComparesTheCiphertextWithTheStoredDigest_1559(t *testing.T) {
	eachCell1559(t, fixtureOpts{}, func(t *testing.T, c *encCell1559) {
		sum := sha256.Sum256(c.cipher)
		c.f.store.attest = func() (transport.ChecksumAttestation, error) {
			return transport.ChecksumAttestation{Algorithm: transport.SHA256, Value: hex.EncodeToString(sum[:])}, nil
		}
		st, plan := providerProbePlan1559(t, c)
		if err := c.f.b.checkProviderChecksum(context.Background(), st, plan); err != nil {
			t.Fatalf("a destination attesting the ciphertext's own SHA-256 was refused: %v", err)
		}
		if claim := claimOf(t, c.f, c.artifact, "warm"); claim.ConsecutiveFailures != 0 {
			t.Fatalf("the copy was recorded as failing a check %d times", claim.ConsecutiveFailures)
		}
	})
}

func TestTheProviderChecksumProbeStillCatchesAnEncryptedCopyThatChanged_1559(t *testing.T) {
	c := encryptedFixture1559(t, copycrypt.Default(), false, fixtureOpts{})
	other := sha256.Sum256([]byte("another object"))
	c.f.store.attest = func() (transport.ChecksumAttestation, error) {
		return transport.ChecksumAttestation{Algorithm: transport.SHA256, Value: hex.EncodeToString(other[:])}, nil
	}
	st, plan := providerProbePlan1559(t, c)
	err := c.f.b.checkProviderChecksum(context.Background(), st, plan)
	if re, ok := AsRecoveryError(err); !ok || re.Code != RecoveryRemoteCopyCorrupt {
		t.Fatalf("a different object at the key = %v, want %s", err, RecoveryRemoteCopyCorrupt)
	}
}

func TestAPlaintextCopyStillRecoversWithNoKeyCustody_1559(t *testing.T) {
	f := newRecoveryFixture(t, fixtureOpts{remoteClass: "warm"})
	if _, _, err := f.b.RecoverNow(context.Background(), f.session(), RecoveryRequest{ArtifactID: f.artifact, Target: stagingTo("p"), AcknowledgeCost: true}, nil); err != nil {
		t.Fatalf("a plaintext copy: %v", err)
	}
}

func materialFor1559(t *testing.T, c *encCell1559) string {
	t.Helper()
	raw, err := os.ReadFile(c.keyFile)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(raw))
}

func TestABadOrMissingPlaintextCopySaysAnEncryptedOneExistsAndHowToOpenIt_1559(t *testing.T) {
	for _, suite := range copycrypt.Suites() {
		for _, how := range []string{"flipped", "missing"} {
			t.Run(strings.ReplaceAll(suite.ID(), "/", "_")+"_"+how, func(t *testing.T) {
				c := plainCopyBeside1559(t, suite)
				local := filepath.Join(c.f.localDir, "both.dump")
				if how == "missing" {
					if err := os.Remove(local); err != nil {
						t.Fatal(err)
					}
				} else {
					data, err := os.ReadFile(local)
					if err != nil {
						t.Fatal(err)
					}
					data[len(data)/2] ^= 1
					if err := os.WriteFile(local, data, 0o600); err != nil {
						t.Fatal(err)
					}
				}
				_, err := recoverNow1559(t, c, stagingTo("out/both.dump"), nil)
				re, ok := AsRecoveryError(err)
				if !ok {
					t.Fatalf("recover = %v, want a coded refusal", err)
				}
				if how == "flipped" && re.Code != RecoveryLocalCopyCorrupt {
					t.Fatalf("code = %s, want %s", re.Code, RecoveryLocalCopyCorrupt)
				}
				for _, want := range []string{"also has an encrypted copy on warm", c.keyID, "does not decrypt", "encryption decrypt", "--digest " + sha(c.f.data), "--stored-digest " + sha(c.cipher), "prefix/both.dump"} {
					if !strings.Contains(re.Message, want) {
						t.Errorf("the message does not say %q: %s", want, re.Message)
					}
				}
				noLeftovers1559(t, c)
			})
		}
	}
}

func TestAJournalThatCannotSayWhetherACopyIsEncryptedFailsClosedWithItsOwnMessage_1559(t *testing.T) {
	c := encryptedFixture1559(t, copycrypt.Default(), false, fixtureOpts{})
	id, err := app.ParseArtifactID(c.f.artifact)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := c.f.b.journal.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.f.b.journal.Close(); err != nil {
		t.Fatal(err)
	}
	copies, err := c.f.b.recoveryCopies(context.Background(), c.f.b.state.Load(), rec)
	if len(copies) != 0 {
		t.Fatalf("copies were handed on as plaintext: %+v", copies)
	}
	re, ok := AsRecoveryError(err)
	if !ok || re.Code != RecoveryFailed || !strings.Contains(re.Message, "could not say whether the copy on warm is encrypted") {
		t.Fatalf("err = %v, want RECOVERY_FAILED with its own sentence", err)
	}
	if strings.Contains(re.Message, "closed") {
		t.Fatalf("the cause leaked into the message: %s", re.Message)
	}
}

func TestTheNamesInThePrintedCommandSurviveAShell_1559(t *testing.T) {
	for _, name := range []string{"plain/name.dump", "with space.dump", "it's.dump", "semi;rm -rf x", "dollar$HOME", "tab\there", ""} {
		out, err := exec.Command("sh", "-c", "printf %s "+shellQuote(name)).Output()
		if err != nil || string(out) != name {
			t.Errorf("shellQuote(%q) = %q came back as %q (%v)", name, shellQuote(name), out, err)
		}
	}
}
