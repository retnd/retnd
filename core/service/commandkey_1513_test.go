package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/copycrypt"
	"github.com/retnd/retnd/core/internal/keycustody"
	"github.com/retnd/retnd/core/internal/lifecycle"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/secretref"
	"github.com/retnd/retnd/core/internal/state"
)

const stderrCanary1513 = "RETND-STDERR-CANARY-1513"

type commandKey1513 struct {
	ref      secretref.Ref
	counter  string
	material []byte
}

func (c commandKey1513) runs(t *testing.T) int {
	t.Helper()
	b, err := os.ReadFile(c.counter)
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Count(b, []byte("\n"))
}

func (c commandKey1513) source() *config.SecretSource {
	return &config.SecretSource{Command: append([]string(nil), c.ref.Command...)}
}

func newCommandKey1513(t *testing.T, mode string, suite copycrypt.Suite) commandKey1513 {
	t.Helper()
	stub, err := filepath.Abs(filepath.Join("..", "internal", "keycustody", "testdata", "resolver.sh"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	material, _, err := suite.Generate()
	if err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(dir, "identity.txt")
	if err := os.WriteFile(key, append(append([]byte(nil), material...), '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	counter := filepath.Join(dir, "runs")
	return commandKey1513{ref: secretref.Ref{Command: []string{stub, mode, counter, key}}, counter: counter, material: bytes.TrimSpace(material)}
}

func commandKeyFixture1513(t *testing.T, copies int) (f *recoveryFixture, rec keycustody.KeyRecord, first, second commandKey1513) {
	t.Helper()
	first = newCommandKey1513(t, "ok", copycrypt.Default())
	second = newCommandKey1513(t, "ok", copycrypt.Default())
	f = newRecoveryFixture(t, fixtureOpts{cfg: func(cfg *config.Config) {
		cfg.RetainedCopyEncryption.KeyProvider = config.RetainedCopyKeyProvider{External: first.source()}
		cfg.Sources[0].BackupSets[0].RetainedCopyEncryption = config.RetainedCopyEncryption{
			Mode:        config.RetainedCopyEncryptionRequired,
			KeyProvider: config.RetainedCopyKeyProvider{External: second.source()},
		}
	}})
	fileBacked(t, f)
	ctx := context.Background()
	rec, err := f.b.keys.RegisterExternal(ctx, second.ref, time.Now())
	if err != nil {
		t.Fatalf("RegisterExternal: %v", err)
	}
	for i := 0; i < copies; i++ {
		a := seedComplete(t, f, fmt.Sprintf("copy-%d.dump", i), "warm")
		if err := f.b.journal.RecordPlacementEncryption(ctx, a, "warm", state.PlacementEncryption{
			FormatID: rec.SuiteID, FormatVersion: 1, KeyID: rec.ID,
			StoredHash: strings.Repeat("e", 64), StoredHashAlg: "sha256", StoredSize: int64(len(f.data)) + 200,
		}); err != nil {
			t.Fatalf("seeding the encrypted copy %d: %v", i, err)
		}
	}
	return f, rec, first, second
}

func TestACommandKeySourceRunsOncePerOperation_1513(t *testing.T) {
	f, rec, first, second := commandKeyFixture1513(t, 5)
	ctx := context.Background()

	for op := 1; op <= 2; op++ {
		beforeFirst, beforeSecond := first.runs(t), second.runs(t)
		plan, err := f.b.PlanReencrypt(ctx, apicontract.StartReencryptRequest{KeyID: rec.ID, DestinationMedium: "other"})
		if err != nil {
			t.Fatalf("PlanReencrypt %d: %v", op, err)
		}
		n := 0
		for _, g := range plan.Groups {
			n += len(g.Candidates)
		}
		if n != 5 {
			t.Fatalf("dry run %d answered %d copies, want the five under %s: %+v", op, n, rec.ID, plan)
		}
		if got := second.runs(t) - beforeSecond; got != 1 {
			t.Errorf("dry run %d over five copies ran the set's command %d times, want 1", op, got)
		}
		if got := first.runs(t) - beforeFirst; got > 1 {
			t.Errorf("dry run %d over five copies ran the deployment's command %d times, want at most 1", op, got)
		}
	}
}

func TestReadingOneBackupsCopiesRunsEachCommandOnce_1513(t *testing.T) {
	f, rec, first, second := commandKeyFixture1513(t, 0)
	ctx := context.Background()
	a := seedComplete(t, f, "read.dump", "warm")
	if err := f.b.journal.RecordPlacementEncryption(ctx, a, "warm", state.PlacementEncryption{
		FormatID: rec.SuiteID, FormatVersion: 1, KeyID: rec.ID,
		StoredHash: strings.Repeat("e", 64), StoredHashAlg: "sha256", StoredSize: int64(len(f.data)) + 200,
	}); err != nil {
		t.Fatalf("seeding the encrypted copy: %v", err)
	}

	for op := 1; op <= 2; op++ {
		beforeFirst, beforeSecond := first.runs(t), second.runs(t)
		got, err := f.b.EncryptionCopies(ctx, a.String())
		if err != nil {
			t.Fatalf("EncryptionCopies %d: %v", op, err)
		}
		if len(got.Copies) != 1 || !got.Copies[0].Encrypted || got.Copies[0].KeyResolvable == nil || !*got.Copies[0].KeyResolvable {
			t.Fatalf("read %d answered %+v, want the one encrypted copy with a key that resolves", op, got.Copies)
		}
		if n := second.runs(t) - beforeSecond; n != 1 {
			t.Errorf("read %d of one backup's copies ran the set's command %d times, want 1", op, n)
		}
		if n := first.runs(t) - beforeFirst; n > 1 {
			t.Errorf("read %d of one backup's copies ran the deployment's command %d times, want at most 1", op, n)
		}
	}
}

func TestTheKeyListRunsNoCommand_1513(t *testing.T) {
	f, rec, first, second := commandKeyFixture1513(t, 1)
	ctx := context.Background()

	row := func() (apicontract.EncryptionKeyStatus, map[string]any) {
		t.Helper()
		beforeFirst, beforeSecond := first.runs(t), second.runs(t)
		list, err := f.b.ListEncryptionKeys(ctx)
		if err != nil {
			t.Fatalf("ListEncryptionKeys: %v", err)
		}
		if first.runs(t) != beforeFirst || second.runs(t) != beforeSecond {
			t.Fatalf("listing the keys ran a command (%d and %d runs)", first.runs(t)-beforeFirst, second.runs(t)-beforeSecond)
		}
		for _, k := range list.Keys {
			if k.ID == rec.ID {
				raw, err := json.Marshal(k)
				if err != nil {
					t.Fatal(err)
				}
				var m map[string]any
				if err := json.Unmarshal(raw, &m); err != nil {
					t.Fatal(err)
				}
				return k, m
			}
		}
		t.Fatalf("the key list has no row for %s: %+v", rec.ID, list)
		return apicontract.EncryptionKeyStatus{}, nil
	}

	k, m := row()
	if k.Resolvability != "not_checked" || k.Resolvable {
		t.Fatalf("before any alert pass the external key reads %q (resolvable %v), want not_checked", k.Resolvability, k.Resolvable)
	}
	if k.Reason != "not checked yet; the next alert pass checks it, or run retnd encryption provider test" {
		t.Errorf("the not_checked reason is %q, want the fixed sentence", k.Reason)
	}
	if _, ok := m["checked_at"]; ok {
		t.Errorf("a key nobody checked carries checked_at: %v", m["checked_at"])
	}

	if _, err := f.b.keys.ExternalKeysAtRisk(ctx); err != nil {
		t.Fatalf("the alert pass's probe: %v", err)
	}
	k, m = row()
	if k.Resolvability != "resolves" || !k.Resolvable {
		t.Fatalf("after the alert pass the external key reads %q (resolvable %v), want resolves", k.Resolvability, k.Resolvable)
	}
	at, ok := m["checked_at"].(string)
	if !ok {
		t.Fatalf("after the alert pass the row has no checked_at: %v", m)
	}
	if _, err := time.Parse(time.RFC3339, at); err != nil {
		t.Errorf("checked_at %q is not RFC 3339: %v", at, err)
	}
}

func TestProviderTestShowsStderrAndWithholdsAKey_1513(t *testing.T) {
	for _, suite := range copycrypt.Suites() {
		t.Run(suite.ID(), func(t *testing.T) {
			f := newRecoveryFixture(t, fixtureOpts{})
			fileBacked(t, f)
			key := newCommandKey1513(t, "keyonstderr", suite)
			probe, err := f.b.TestEncryptionProvider(context.Background(), apicontract.EncryptionProviderTestRequest{
				External: &apicontract.EncryptionKeyReference{Command: key.ref.Command},
			})
			if err != nil {
				t.Fatalf("TestEncryptionProvider: %v", err)
			}
			if probe.State != "unreachable" {
				t.Fatalf("a command that exits 1 tested as %q", probe.State)
			}
			if !strings.Contains(probe.Reason, stderrCanary1513) {
				t.Fatalf("positive control: provider test does not show the command's stderr: %q", probe.Reason)
			}
			if strings.Contains(probe.Reason, string(key.material)) {
				t.Fatalf("provider test shows a %s identity the command printed on stderr", suite.ID())
			}
			if !strings.Contains(probe.Reason, "[a key was here and is withheld]") {
				t.Errorf("provider test does not say a key was withheld: %q", probe.Reason)
			}
		})
	}
}

func TestReencryptByKeyLeavesARepositorySetsCopiesAlone_1513(t *testing.T) {
	f, old, _, oldKey, _ := reencryptFixture(t)
	ctx := context.Background()
	kopia, err := model.NewBackupSetID("production", "warehouse")
	if err != nil {
		t.Fatal(err)
	}
	cfg := f.b.state.Load().inner.Config
	cfg.Sources[0].BackupSets = append(cfg.Sources[0].BackupSets, config.BackupSet{
		ID: kopia, Name: "warehouse", Engine: model.EngineKopia, LocalPath: filepath.Join(f.dir, "warehouse"),
		RetainedCopyEncryption: config.RetainedCopyEncryption{Mode: config.RetainedCopyEncryptionRequired, KeyProvider: config.RetainedCopyKeyProvider{Managed: true}},
	})
	a, err := model.NewArtifactID(kopia, "snapshot.dump")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Add(-time.Hour)
	size := int64(len(f.data))
	if _, err := f.b.journal.RecordTransition(ctx, state.Transition{
		Artifact: a, Key: "d-kopia", To: string(lifecycle.Discovered), OccurredAt: at, RemotePath: "/r/snapshot.dump",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.b.journal.RecordTransition(ctx, state.Transition{
		Artifact: a, Key: "c-kopia", From: string(lifecycle.Discovered), To: string(lifecycle.Complete), OccurredAt: at,
		Hashes:    &state.HashUpdate{Hash: sha(f.data), Alg: "sha256"},
		Transfer:  &state.TransferResult{BytesTransferred: size, Checksummed: true},
		Placement: &state.PlacementUpdate{Medium: "warm", Location: "prefix/snapshot.dump", Size: &size, Hash: sha(f.data), HashAlg: "sha256", VerificationClass: state.VerificationContent, VerifiedAt: &at, Status: state.PlacementActive},
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.b.journal.RecordPlacementEncryption(ctx, a, "warm", state.PlacementEncryption{
		FormatID: fixtureSuite, FormatVersion: 1, KeyID: oldKey,
		StoredHash: strings.Repeat("e", 64), StoredHashAlg: "sha256", StoredSize: size + 200,
	}); err != nil {
		t.Fatal(err)
	}

	plan, err := f.b.PlanReencrypt(ctx, apicontract.StartReencryptRequest{KeyID: oldKey, DestinationMedium: "other"})
	if err != nil {
		t.Fatalf("PlanReencrypt: %v", err)
	}
	var ids []string
	for _, g := range plan.Groups {
		for _, c := range g.Candidates {
			ids = append(ids, c.ArtifactID)
		}
	}
	if len(ids) != 1 || ids[0] != old.String() {
		t.Fatalf("the selector over %s answered %v, want only %s: a kopia set's copies are its repository's and never this verb's", oldKey, ids, old)
	}
}
