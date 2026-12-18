package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/internal/secretref"
	"github.com/retnd/retnd/core/internal/state"
)

func fileProvider1514(ref secretref.Ref) *apicontract.EncryptionKeyProvider {
	return &apicontract.EncryptionKeyProvider{External: &apicontract.EncryptionKeyReference{File: ref.File}}
}

func pointAt1514(t *testing.T, f *recoveryFixture, ref secretref.Ref, keep bool) apicontract.EncryptionPolicy {
	t.Helper()
	got, err := f.b.PatchEncryptionPolicy(context.Background(), apicontract.EncryptionPolicyPatch{KeyProvider: fileProvider1514(ref), KeepPrevious: keep})
	if err != nil {
		t.Fatalf("pointing the provider at %s (keep_previous %v): %v", ref, keep, err)
	}
	return got
}

func fileBackedWithTheSet1514(t *testing.T, f *recoveryFixture) {
	t.Helper()
	body := "poll_interval: 15m\nstate:\n  database: " + f.b.state.Load().inner.Config.State.Database + "\n" +
		"sources:\n  - id: production\n    backup_sets:\n      - id: postgres\n        remote:\n          type: local\n" +
		"        remote_path: /srv/exports/postgres\n        local_path: " + f.localDir + "\n" +
		"        completion:\n          strategy: stable\n          stable_for: 10m\n        stale_after: 30h\n"
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	f.b.configPath = path
}

func externalWorld1514(t *testing.T) (f *recoveryFixture, k1 string, refA, refB secretref.Ref) {
	t.Helper()
	f = newRecoveryFixture(t, fixtureOpts{})
	fileBackedWithTheSet1514(t, f)
	refA, _ = externalRefFile(t)
	refB, _ = externalRefFile(t)
	pointAt1514(t, f, refA, false)
	rec, err := f.b.keys.RegisterExternal(context.Background(), refA, time.Now())
	if err != nil {
		t.Fatalf("registering the key %s yields: %v", refA, err)
	}
	return f, rec.ID, refA, refB
}

func supersededEvents1514(f *recoveryFixture) []string {
	var out []string
	for _, line := range strings.Split(f.log.String(), "\n") {
		if strings.Contains(line, `"event":"key_superseded"`) {
			out = append(out, line)
		}
	}
	return out
}

func copyUnder1514(t *testing.T, f *recoveryFixture, name, keyID string) {
	t.Helper()
	a := seedComplete(t, f, name, "warm")
	if err := f.b.journal.RecordPlacementEncryption(context.Background(), a, "warm", state.PlacementEncryption{
		FormatID: "age/v1", FormatVersion: 1, KeyID: keyID,
		StoredHash: strings.Repeat("e", 64), StoredHashAlg: "sha256", StoredSize: int64(len(f.data)) + 200,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestTheOldExternalKeyCanBeRetiredOnceItsReferenceMoved_1514(t *testing.T) {
	f, k1, _, refB := externalWorld1514(t)
	ctx := context.Background()
	pointAt1514(t, f, refB, true)

	_, err := f.b.RetireEncryptionKey(ctx, k1)
	if err == nil {
		t.Fatal("an external key that is still active was retired without being superseded")
	}
	if !strings.Contains(err.Error(), "retnd encryption key supersede "+k1) || strings.Contains(err.Error(), "rotate to a new key") {
		t.Fatalf("the retire refusal %q does not name supersede, the verb that helps an external key", err)
	}
	st, err := f.b.SupersedeEncryptionKey(ctx, k1)
	if err != nil || st.Status != "superseded" {
		t.Fatalf("supersede = %+v, %v, want the key superseded", st, err)
	}
	st, err = f.b.RetireEncryptionKey(ctx, k1)
	if err != nil || st.Status != "retired" {
		t.Fatalf("retire after supersede = %+v, %v, want the key retired", st, err)
	}
}

func TestKeepPreviousMovesTheReplacedReferenceIntoTheList_1514(t *testing.T) {
	f, k1, refA, refB := externalWorld1514(t)
	got := pointAt1514(t, f, refB, true)
	if got.KeyProvider.Source != refB.String() {
		t.Fatalf("the provider reads %q, want %q", got.KeyProvider.Source, refB)
	}
	if len(got.PreviousExternalKeys) != 1 || got.PreviousExternalKeys[0].Index != 0 || got.PreviousExternalKeys[0].Source != refA.String() || got.PreviousExternalKeys[0].LastKeyID != k1 {
		t.Fatalf("kept list = %+v, want [0 %s %s]", got.PreviousExternalKeys, refA, k1)
	}
	body, err := os.ReadFile(f.b.configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "previous_external_keys:") || !strings.Contains(string(body), refA.File) {
		t.Fatalf("the config file does not keep the replaced reference:\n%s", body)
	}
	again := pointAt1514(t, f, refB, true)
	if len(again.PreviousExternalKeys) != 1 {
		t.Fatalf("the same patch repeated grew the kept list to %+v", again.PreviousExternalKeys)
	}
	view, err := f.b.EncryptionPolicy(context.Background())
	if err != nil || len(view.PreviousExternalKeys) != 1 || view.PreviousExternalKeys[0].Source != refA.String() {
		t.Fatalf("GET /encryption/policy kept list = %+v (err %v)", view.PreviousExternalKeys, err)
	}
}

func TestAPatchWithoutKeepPreviousKeepsNothing_1514(t *testing.T) {
	f, _, _, refB := externalWorld1514(t)
	got := pointAt1514(t, f, refB, false)
	if len(got.PreviousExternalKeys) != 0 {
		t.Fatalf("a patch without keep_previous kept %+v", got.PreviousExternalKeys)
	}
	body, err := os.ReadFile(f.b.configPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "previous_external_keys") {
		t.Fatalf("a patch without keep_previous wrote the key:\n%s", body)
	}
}

func TestKeepPreviousIsRefusedWhenTheReplacedProviderIsNotExternal_1514(t *testing.T) {
	f := newRecoveryFixture(t, fixtureOpts{})
	fileBacked(t, f)
	ctx := context.Background()
	if _, err := f.b.PatchEncryptionPolicy(ctx, apicontract.EncryptionPolicyPatch{KeyProvider: &apicontract.EncryptionKeyProvider{Managed: true}}); err != nil {
		t.Fatal(err)
	}
	refB, _ := externalRefFile(t)
	if _, err := f.b.PatchEncryptionPolicy(ctx, apicontract.EncryptionPolicyPatch{KeyProvider: fileProvider1514(refB), KeepPrevious: true}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("keep_previous over a managed provider = %v, want ErrInvalidRequest", err)
	}
}

func TestACopyUnderASupersededExternalKeyOpensThroughAKeptReference_1514(t *testing.T) {
	f := newRecoveryFixture(t, fixtureOpts{})
	fileBacked(t, f)
	ctx := context.Background()
	unrelated, _ := externalRefFile(t)
	refA, materialA := externalRefFile(t)
	refB, _ := externalRefFile(t)
	pointAt1514(t, f, unrelated, false)
	pointAt1514(t, f, refA, true)
	rec, err := f.b.keys.RegisterExternal(ctx, refA, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	copyUnder1514(t, f, "under-k1.dump", rec.ID)
	kept := pointAt1514(t, f, refB, true)
	if len(kept.PreviousExternalKeys) != 2 || kept.PreviousExternalKeys[0].Source != unrelated.String() {
		t.Fatalf("control: kept list = %+v, want the unrelated reference first and %s second", kept.PreviousExternalKeys, refA)
	}
	if _, err := f.b.SupersedeEncryptionKey(ctx, rec.ID); err != nil {
		t.Fatalf("supersede: %v", err)
	}

	var got string
	if err := f.b.keys.WithKey(ctx, rec.ID, func(k []byte) error { got = string(k); return nil }); err != nil {
		t.Fatalf("the superseded key's copy cannot be opened: %v", err)
	}
	if got != strings.TrimSpace(materialA) {
		t.Fatal("the superseded key opened through a reference that does not yield it")
	}
	if risk, err := f.b.keys.ExternalKeysAtRisk(ctx); err != nil || len(risk) != 0 {
		t.Fatalf("the copy under the superseded key is at risk: %+v (err %v)", risk, err)
	}
}

func TestSupersedeIsRefusedWhileAProviderStillYieldsTheKey_1514(t *testing.T) {
	f, k1, refA, refB := externalWorld1514(t)
	ctx := context.Background()

	if _, err := f.b.SupersedeEncryptionKey(ctx, k1); !errors.Is(err, ErrEncryptionKeyInUse) || !strings.Contains(err.Error(), "deployment") {
		t.Fatalf("supersede while the deployment's provider yields the key = %v, want ErrEncryptionKeyInUse naming the deployment", err)
	}
	pointAt1514(t, f, refB, false)
	if _, err := f.b.SetBackupSetEncryption(ctx, "production/postgres", apicontract.EncryptionOverride{Mode: "required", KeyProvider: fileProvider1514(refA)}); err != nil {
		t.Fatalf("giving the set an override on the old reference: %v", err)
	}
	_, err := f.b.SupersedeEncryptionKey(ctx, k1)
	if !errors.Is(err, ErrEncryptionKeyInUse) || !strings.Contains(err.Error(), "production/postgres") {
		t.Fatalf("supersede while a set's override yields the key = %v, want ErrEncryptionKeyInUse naming production/postgres", err)
	}
	if !strings.Contains(err.Error(), "--keep-previous") {
		t.Errorf("the refusal %q does not say how to move the writer on", err)
	}
	if k, _ := f.b.journal.EncryptionKey(ctx, k1); k.Status != "active" {
		t.Fatalf("a refused supersede left the key %s", k.Status)
	}

	if _, err := f.b.ClearBackupSetEncryption(ctx, "production/postgres"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		st, err := f.b.SupersedeEncryptionKey(ctx, k1)
		if err != nil || st.Status != "superseded" {
			t.Fatalf("supersede %d = %+v, %v", i, st, err)
		}
	}
	events := supersededEvents1514(f)
	var ok, refused int
	for _, e := range events {
		switch {
		case strings.Contains(e, `"result":"success"`):
			ok++
		case strings.Contains(e, `"result":"error"`):
			refused++
		}
	}
	if ok != 1 || refused != 2 {
		t.Fatalf("key_superseded events: %d success and %d refusal, want 1 and 2 (superseding twice writes once): %q", ok, refused, events)
	}
}

func TestSupersedingAStrandedKeySucceeds_1514(t *testing.T) {
	f, k1, _, refB := externalWorld1514(t)
	pointAt1514(t, f, refB, false)
	st, err := f.b.SupersedeEncryptionKey(context.Background(), k1)
	if err != nil || st.Status != "superseded" {
		t.Fatalf("superseding a key no reference yields = %+v, %v, want it superseded", st, err)
	}
}

func TestSupersedeRefusesAManagedKeyAndNamesRotate_1514(t *testing.T) {
	f := newRecoveryFixture(t, fixtureOpts{})
	fileBacked(t, f)
	ctx := context.Background()
	rec, err := f.b.CreateEncryptionKey(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.b.SupersedeEncryptionKey(ctx, rec.ID)
	if !errors.Is(err, ErrEncryptionKeyState) || !strings.Contains(err.Error(), "retnd encryption key rotate") {
		t.Fatalf("supersede of a managed key = %v, want ErrEncryptionKeyState naming key rotate", err)
	}
	if _, err := f.b.SupersedeEncryptionKey(ctx, "xdoesnotexist0000"); !errors.Is(err, ErrEncryptionKeyNotFound) {
		t.Fatalf("supersede of an unknown key = %v, want ErrEncryptionKeyNotFound", err)
	}
}

func TestForgettingAReferenceThatStillOpensCopiesIsRefused_1514(t *testing.T) {
	f, k1, refA, refB := externalWorld1514(t)
	ctx := context.Background()
	copyUnder1514(t, f, "under-k1.dump", k1)
	pointAt1514(t, f, refB, true)

	_, err := f.b.PatchEncryptionPolicy(ctx, apicontract.EncryptionPolicyPatch{ForgetPrevious: &apicontract.EncryptionForgetPrevious{Index: 0, Source: refA.String()}})
	if !errors.Is(err, ErrEncryptionKeyInUse) || !strings.Contains(err.Error(), k1) || !strings.Contains(err.Error(), "reencrypt --key "+k1) {
		t.Fatalf("forgetting the reference that opens %s's copy = %v, want ErrEncryptionKeyInUse naming the key and the dry run", k1, err)
	}
	view, _ := f.b.EncryptionPolicy(ctx)
	if len(view.PreviousExternalKeys) != 1 {
		t.Fatalf("a refused forget changed the kept list: %+v", view.PreviousExternalKeys)
	}
	if _, err := f.b.PatchEncryptionPolicy(ctx, apicontract.EncryptionPolicyPatch{ForgetPrevious: &apicontract.EncryptionForgetPrevious{Index: 0, Source: "file /somewhere/else"}}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("forgetting with a description that does not match = %v, want ErrInvalidRequest", err)
	}
}

func TestForgettingABrokenReferenceIsAllowed_1514(t *testing.T) {
	f, k1, refA, refB := externalWorld1514(t)
	ctx := context.Background()
	copyUnder1514(t, f, "under-k1.dump", k1)
	pointAt1514(t, f, refB, true)
	if err := os.Remove(refA.File); err != nil {
		t.Fatal(err)
	}
	got, err := f.b.PatchEncryptionPolicy(ctx, apicontract.EncryptionPolicyPatch{ForgetPrevious: &apicontract.EncryptionForgetPrevious{Index: 0, Source: refA.String()}})
	if err != nil || len(got.PreviousExternalKeys) != 0 {
		t.Fatalf("forgetting a reference that no longer resolves = %+v, %v, want it gone", got.PreviousExternalKeys, err)
	}
}

func TestTheKeyStatusSaysWhichProvider_1514(t *testing.T) {
	f, k1, _, _ := externalWorld1514(t)
	ctx := context.Background()
	managed, err := f.b.CreateEncryptionKey(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	list, err := f.b.ListEncryptionKeys(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{k1: "external", managed.ID: "managed"}
	for _, k := range list.Keys {
		if w, ok := want[k.ID]; ok && k.Provider != w {
			t.Errorf("key %s reads provider %q, want %q", k.ID, k.Provider, w)
		}
		delete(want, k.ID)
	}
	if len(want) != 0 {
		t.Fatalf("the list is missing %v", want)
	}
}
