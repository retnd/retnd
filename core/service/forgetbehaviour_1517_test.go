package service

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/apicontract"
)

func TestForgettingAfterSupersedeIsStillRefusedWhileTheKeyFileIsAway_1517(t *testing.T) {
	f, k1, refA := keptWorld1517(t)
	ctx := context.Background()
	if err := os.Remove(strings.TrimPrefix(refA, "file ")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.b.SupersedeEncryptionKey(ctx, k1); err != nil {
		t.Fatalf("superseding %s: %v", k1, err)
	}
	_, err := f.b.PatchEncryptionPolicy(ctx, apicontract.EncryptionPolicyPatch{ForgetPrevious: &apicontract.EncryptionForgetPrevious{Index: 0, Source: refA}})
	if !errors.Is(err, ErrEncryptionKeyInUse) || !strings.Contains(err.Error(), k1) {
		t.Fatalf("forgetting after the documented supersede, with the file away and an ACTIVE copy under %s = %v, want ErrEncryptionKeyInUse naming the key", k1, err)
	}
	if got := keptList1517(t, f); len(got) != 1 || got[0] != refA {
		t.Fatalf("a refused forget changed the kept list: %v", got)
	}
}

func TestTheDryRunNamesACopyOfASetRemovedFromTheConfig_1517(t *testing.T) {
	f, a, oldKey := reencryptWithLocalFirst1517(t, "warm", "other")
	f.b.state.Load().inner.Config.Sources[0].BackupSets = nil
	c := dryRunCopy1517(t, f, oldKey)
	if c.ArtifactID != a.String() || c.Verdict != "refused" || c.Refusal != "set_not_configured" || !strings.Contains(c.Reason, "production/postgres") {
		t.Fatalf("candidate %+v, want %s named as refused with set_not_configured and the set in the reason", c, a)
	}
}
