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
	"github.com/retnd/retnd/core/internal/keycustody"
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

func TestForgettingAndResettingAreRefusedWhileAnotherProcessWritesCopies_1517(t *testing.T) {
	f, _, refA := keptWorld1517(t)
	ctx := context.Background()
	if err := os.MkdirAll(filepath.Dir(f.b.state.Load().inner.Config.State.Database), 0o700); err != nil {
		t.Fatal(err)
	}
	release, err := HoldCopyWriting(f.b.configPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.b.PatchEncryptionPolicy(ctx, apicontract.EncryptionPolicyPatch{ForgetPrevious: &apicontract.EncryptionForgetPrevious{Index: 0, Source: refA}})
	if !errors.Is(err, ErrOperationAlreadyRunning) {
		t.Fatalf("forgetting while another process writes copies = %v, want ErrOperationAlreadyRunning", err)
	}
	if _, err := f.b.ResetEncryptionPolicy(ctx, apicontract.EncryptionPolicyReset{}); !errors.Is(err, ErrOperationAlreadyRunning) {
		t.Fatalf("resetting while another process writes copies = %v, want ErrOperationAlreadyRunning", err)
	}
	if got := keptList1517(t, f); len(got) != 1 || got[0] != refA {
		t.Fatalf("a refused forget or reset changed the kept list: %v", got)
	}
	release()
	if _, err := f.b.ResetEncryptionPolicy(ctx, apicontract.EncryptionPolicyReset{GiveUpKeys: nil}); errors.Is(err, ErrOperationAlreadyRunning) {
		t.Fatalf("resetting after the other process finished = %v, want it to get past the lock", err)
	}
}

func TestAProcessStartingToWriteCopiesIsHeldOffWhileAResetWrites_1517(t *testing.T) {
	f, _, _ := keptWorld1517(t)
	if err := os.MkdirAll(filepath.Dir(f.b.state.Load().inner.Config.State.Database), 0o700); err != nil {
		t.Fatal(err)
	}
	release, err := f.b.holdCopyingStill()
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	lock, err := acquireCopiesLock(f.b.state.Load().inner.Config.State.Database+copiesLockSuffix, false)
	if err == nil {
		lock.release()
		t.Fatal("a process took the copy-writing lock while a forget or reset holds it")
	}
	if !errors.Is(err, ErrCopiesLockBusy) {
		t.Fatalf("held off with %v, want ErrCopiesLockBusy", err)
	}
}

func TestAKeyFileThatGoesAwayShowsAsUnreachableWithoutAnyCycle_1517(t *testing.T) {
	f, k1, refA := keptWorld1517(t)
	ctx := context.Background()
	if err := os.Remove(strings.TrimPrefix(refA, "file ")); err != nil {
		t.Fatal(err)
	}
	f.b.keys.localCheckAt = time.Time{}
	keys, err := f.b.ListEncryptionKeys(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var seen bool
	for _, k := range keys.Keys {
		if k.ID == k1 {
			seen = true
			if k.Resolvability != "unreachable" || k.Resolvable {
				t.Fatalf("key %s after its file went away reads %q (resolvable %v), want unreachable at once", k1, k.Resolvability, k.Resolvable)
			}
		}
	}
	if !seen {
		t.Fatalf("key %s is not in the list", k1)
	}
}

func TestAKeyThatIsBackWhenTheGiveUpArrivesIsNotGivenUpAtOnce_1517(t *testing.T) {
	f, k1, refA := keptWorld1517(t)
	ctx := context.Background()
	path := strings.TrimPrefix(refA, "file ")
	material, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	f.b.keys.localCheckAt = time.Time{}
	if _, err := f.b.ListEncryptionKeys(ctx); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, material, 0o600); err != nil {
		t.Fatal(err)
	}
	patch := apicontract.EncryptionPolicyPatch{ForgetPrevious: &apicontract.EncryptionForgetPrevious{Index: 0, Source: refA, GiveUpKeys: []string{k1}}}
	if _, err := f.b.PatchEncryptionPolicy(ctx, patch); !errors.Is(err, ErrEncryptionKeyInUse) || !strings.Contains(err.Error(), "opens it again") {
		t.Fatalf("giving up %s whose file came back = %v, want it refused saying the reference opens it again", k1, err)
	}
	if _, err := f.b.PatchEncryptionPolicy(ctx, patch); err != nil {
		t.Fatalf("asking again: %v", err)
	}
}

func TestAFileThatNowHoldsAnotherKeyDoesNotLeaveTheOldKeyResolving_1517(t *testing.T) {
	f, k1, refA := keptWorld1517(t)
	ctx := context.Background()
	other, _, err := keycustody.AgeFormat{}.Generate()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(strings.TrimPrefix(refA, "file "), append(other, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	f.b.keys.localCheckAt = time.Time{}
	keys, err := f.b.ListEncryptionKeys(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys.Keys {
		if k.ID == k1 && k.Resolvability == "resolves" {
			t.Fatalf("key %s reads resolves although its file now holds another key", k1)
		}
	}
}

func TestTheCopiesLockIsMadeOnAMissingStateDirectoryAndSurvivesAnUnreadableFile_1517(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state", "deeper")
	lockPath := filepath.Join(dir, "state.db"+copiesLockSuffix)
	held, err := acquireCopiesLock(lockPath, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(lockPath); err != nil {
		t.Fatalf("no lock file after taking the lock on a missing state directory: %v", err)
	}
	if _, err := acquireCopiesLock(lockPath, true); !errors.Is(err, ErrCopiesLockBusy) {
		t.Fatalf("exclusive beside a shared holder on a fresh directory = %v, want busy", err)
	}
	held.release()
	if os.Geteuid() == 0 {
		return
	}
	if err := os.Chmod(lockPath, 0); err != nil {
		t.Fatal(err)
	}
	again, err := acquireCopiesLock(lockPath, true)
	if err != nil {
		t.Fatalf("a lock file this user cannot open must be replaced, got %v", err)
	}
	again.release()
}
