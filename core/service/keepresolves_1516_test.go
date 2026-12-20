package service

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/internal/secretref"
)

func TestKeepPreviousAnswersWithTheKeyTheKeptReferenceYields_1516(t *testing.T) {
	f, k1, refA, refB := externalWorld1514(t)
	restartCustody1513(f)
	got := pointAt1514(t, f, refB, true)
	if len(got.PreviousExternalKeys) != 1 || got.PreviousExternalKeys[0].Source != refA.String() {
		t.Fatalf("kept list = %+v, want only %s", got.PreviousExternalKeys, refA)
	}
	if got.PreviousExternalKeys[0].LastKeyID != k1 {
		t.Fatalf("the patch answers with last_key_id %q for the reference it kept, want %q, so Supersede for the key left behind waits for a cycle", got.PreviousExternalKeys[0].LastKeyID, k1)
	}
	view, err := f.b.EncryptionPolicy(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(view.PreviousExternalKeys) != 1 || view.PreviousExternalKeys[0].LastKeyID != k1 {
		t.Fatalf("GET /encryption/policy after the keep = %+v, want last_key_id %s", view.PreviousExternalKeys, k1)
	}
}

func TestKeepPreviousSavesWhenTheKeptReferenceDoesNotResolve_1516(t *testing.T) {
	f, _, refA, refB := externalWorld1514(t)
	restartCustody1513(f)
	if err := os.Remove(refA.File); err != nil {
		t.Fatal(err)
	}
	got, err := f.b.PatchEncryptionPolicy(context.Background(), apicontract.EncryptionPolicyPatch{KeyProvider: fileProvider1514(refB), KeepPrevious: true})
	if err != nil {
		t.Fatalf("keeping a reference that no longer resolves refused the save: %v", err)
	}
	if got.KeyProvider.Source != refB.String() {
		t.Fatalf("the provider reads %q, want %q", got.KeyProvider.Source, refB)
	}
	if len(got.PreviousExternalKeys) != 1 || got.PreviousExternalKeys[0].Source != refA.String() || got.PreviousExternalKeys[0].LastKeyID != "" {
		t.Fatalf("kept list = %+v, want %s with no last_key_id", got.PreviousExternalKeys, refA)
	}
	body, err := os.ReadFile(f.b.configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), refA.File) {
		t.Fatalf("the config file does not keep the reference that did not resolve:\n%s", body)
	}
}

func TestASetKeepingItsReferenceRecordsTheKeyItYields_1516(t *testing.T) {
	f, k1, refA, refB := externalWorld1514(t)
	refC, _ := externalRefFile(t)
	ctx := context.Background()
	if _, err := f.b.SetBackupSetEncryption(ctx, "production/postgres", apicontractOverride1516(refA, false)); err != nil {
		t.Fatalf("giving the set its own reference: %v", err)
	}
	pointAt1514(t, f, refB, false)
	restartCustody1513(f)
	if _, err := f.b.SetBackupSetEncryption(ctx, "production/postgres", apicontractOverride1516(refC, true)); err != nil {
		t.Fatalf("replacing the set's reference with keep_previous: %v", err)
	}
	view, err := f.b.EncryptionPolicy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range view.PreviousExternalKeys {
		if k.Source == refA.String() {
			if k.LastKeyID != k1 {
				t.Fatalf("the set's kept reference reads last_key_id %q, want %q", k.LastKeyID, k1)
			}
			return
		}
	}
	t.Fatalf("kept list = %+v, want %s in it", view.PreviousExternalKeys, refA)
}

func apicontractOverride1516(ref secretref.Ref, keep bool) apicontract.EncryptionOverride {
	return apicontract.EncryptionOverride{Mode: "required", KeyProvider: fileProvider1514(ref), KeepPrevious: keep}
}
