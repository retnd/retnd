package service

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/apicontract"
)

func TestGivingUpTheCopiesOfAKeyByName_1517(t *testing.T) {
	f, k1, refA := keptWorld1517(t)
	ctx := context.Background()
	if err := os.Remove(strings.TrimPrefix(refA, "file ")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.b.SupersedeEncryptionKey(ctx, k1); err != nil {
		t.Fatal(err)
	}
	_, err := f.b.PatchEncryptionPolicy(ctx, apicontract.EncryptionPolicyPatch{ForgetPrevious: &apicontract.EncryptionForgetPrevious{Index: 0, Source: refA, GiveUpKeys: []string{"xnotthiskey000000"}}})
	if !errors.Is(err, ErrEncryptionKeyInUse) {
		t.Fatalf("forgetting while giving up some other key = %v, want it refused", err)
	}
	if !strings.Contains(err.Error(), "under-k1.dump") || !strings.Contains(err.Error(), "--give-up-copies-of "+k1) {
		t.Fatalf("the refusal %q does not name the copy and the confirmation that gives it up", err)
	}
	got, err := f.b.PatchEncryptionPolicy(ctx, apicontract.EncryptionPolicyPatch{ForgetPrevious: &apicontract.EncryptionForgetPrevious{Index: 0, Source: refA, GiveUpKeys: []string{k1}}})
	if err != nil || len(got.PreviousExternalKeys) != 0 {
		t.Fatalf("forgetting while giving up %s = %+v, %v, want the reference gone", k1, got.PreviousExternalKeys, err)
	}
}

func TestResettingThePolicyIsRefusedWhileTheCurrentExternalProviderOpensACTIVECopies_1517(t *testing.T) {
	f, k1, _, _ := externalWorld1514(t)
	copyUnder1514(t, f, "under-current.dump", k1)
	ctx := context.Background()
	_, err := f.b.ResetEncryptionPolicy(ctx, apicontract.EncryptionPolicyReset{})
	if !errors.Is(err, ErrEncryptionKeyInUse) || !strings.Contains(err.Error(), k1) || !strings.Contains(err.Error(), "under-current.dump") {
		t.Fatalf("reset while the current provider opens %s's copy = %v, want ErrEncryptionKeyInUse naming the key and the copy", k1, err)
	}
	view, _ := f.b.EncryptionPolicy(ctx)
	if view.KeyProvider.Source == "" || view.KeyProvider.Kind == "none" {
		t.Fatalf("a refused reset removed the provider: %+v", view.KeyProvider)
	}
	if _, err := f.b.ResetEncryptionPolicy(ctx, apicontract.EncryptionPolicyReset{GiveUpKeys: []string{k1}}); err != nil {
		t.Fatalf("reset while giving up %s: %v", k1, err)
	}
}

func TestForgettingAndResettingWaitForARunningCycle_1517(t *testing.T) {
	f, _, refA := keptWorld1517(t)
	ctx := context.Background()
	f.b.runOnce.Lock()
	defer f.b.runOnce.Unlock()
	_, err := f.b.PatchEncryptionPolicy(ctx, apicontract.EncryptionPolicyPatch{ForgetPrevious: &apicontract.EncryptionForgetPrevious{Index: 0, Source: refA}})
	if !errors.Is(err, ErrOperationAlreadyRunning) {
		t.Fatalf("forgetting while a cycle holds the run lock = %v, want ErrOperationAlreadyRunning", err)
	}
	if _, err := f.b.ResetEncryptionPolicy(ctx, apicontract.EncryptionPolicyReset{}); !errors.Is(err, ErrOperationAlreadyRunning) {
		t.Fatalf("resetting while a cycle holds the run lock = %v, want ErrOperationAlreadyRunning", err)
	}
}
