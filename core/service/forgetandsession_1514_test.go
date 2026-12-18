package service

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/internal/copycrypt"
	"github.com/retnd/retnd/core/internal/keycustody"
)

func TestForgettingIsRefusedWhenCustodyCannotCountTheCopies_1514(t *testing.T) {
	f, k1, refA, refB := externalWorld1514(t)
	ctx := context.Background()
	copyUnder1514(t, f, "under-k1.dump", k1)
	pointAt1514(t, f, refB, true)
	if err := os.Chmod(keycustody.DirBeside(f.b.configPath), 0o750); err != nil {
		t.Fatal(err)
	}
	f.b.keys.mu.Lock()
	f.b.keys.store = nil
	f.b.keys.mu.Unlock()

	_, err := f.b.PatchEncryptionPolicy(ctx, apicontract.EncryptionPolicyPatch{ForgetPrevious: &apicontract.EncryptionForgetPrevious{Index: 0, Source: refA.String()}})
	if err == nil {
		t.Fatalf("the reference that opens %s's copy was forgotten while custody could not be opened to count the copies", k1)
	}
	view, _ := f.b.EncryptionPolicy(ctx)
	if len(view.PreviousExternalKeys) != 1 || view.PreviousExternalKeys[0].Source != refA.String() {
		t.Fatalf("a refused forget changed the kept list: %+v", view.PreviousExternalKeys)
	}
}

func TestSupersedeRunsAWritersCommandOncePerOperation_1514(t *testing.T) {
	f := newRecoveryFixture(t, fixtureOpts{})
	fileBackedWithTheSet1514(t, f)
	ctx := context.Background()
	writer := newCommandKey1513(t, "ok", copycrypt.Default())
	byCommand := &apicontract.EncryptionKeyProvider{External: &apicontract.EncryptionKeyReference{Command: writer.ref.Command}}
	if _, err := f.b.PatchEncryptionPolicy(ctx, apicontract.EncryptionPolicyPatch{KeyProvider: byCommand}); err != nil {
		t.Fatalf("pointing the deployment at the command: %v", err)
	}
	if _, err := f.b.SetBackupSetEncryption(ctx, "production/postgres", apicontract.EncryptionOverride{Mode: "required", KeyProvider: byCommand}); err != nil {
		t.Fatalf("pointing the set at the same command: %v", err)
	}
	old, _ := externalRefFile(t)
	rec, err := f.b.keys.RegisterExternal(ctx, old, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	before := writer.runs(t)
	st, err := f.b.SupersedeEncryptionKey(ctx, rec.ID)
	if err != nil || st.Status != "superseded" {
		t.Fatalf("supersede = %+v, %v, want the key superseded", st, err)
	}
	if got := writer.runs(t) - before; got != 1 {
		t.Fatalf("one supersede ran the command both writers name %d times, want 1", got)
	}
}
