package service

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/internal/lifecycle"
	"github.com/retnd/retnd/core/internal/state"
)

func keptWorld1517(t *testing.T) (*recoveryFixture, string, string) {
	t.Helper()
	f, k1, a, b := externalWorld1514(t)
	copyUnder1514(t, f, "under-k1.dump", k1)
	pointAt1514(t, f, b, true)
	return f, k1, a.String()
}

func keptList1517(t *testing.T, f *recoveryFixture) []string {
	t.Helper()
	view, err := f.b.EncryptionPolicy(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, k := range view.PreviousExternalKeys {
		out = append(out, k.Source)
	}
	return out
}

func TestForgettingAReferenceThatDoesNotResolveIsRefusedWhileItsKeyOpensACTIVECopies_1517(t *testing.T) {
	f, k1, refA := keptWorld1517(t)
	ctx := context.Background()
	if err := os.Remove(strings.TrimPrefix(refA, "file ")); err != nil {
		t.Fatal(err)
	}
	_, err := f.b.PatchEncryptionPolicy(ctx, apicontract.EncryptionPolicyPatch{ForgetPrevious: &apicontract.EncryptionForgetPrevious{Index: 0, Source: refA}})
	if !errors.Is(err, ErrEncryptionKeyInUse) || !strings.Contains(err.Error(), k1) {
		t.Fatalf("forgetting a reference that no longer resolves while %s still has an ACTIVE copy = %v, want ErrEncryptionKeyInUse naming the key", k1, err)
	}
	if got := keptList1517(t, f); len(got) != 1 || got[0] != refA {
		t.Fatalf("a refused forget changed the kept list: %v", got)
	}
}

func TestAReferenceThatDoesNotResolveCanBeForgottenOnceItsKeyIsSuperseded_1517(t *testing.T) {
	f, k1, refA := keptWorld1517(t)
	ctx := context.Background()
	if err := os.Remove(strings.TrimPrefix(refA, "file ")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.b.SupersedeEncryptionKey(ctx, k1); err != nil {
		t.Fatalf("superseding %s: %v", k1, err)
	}
	got, err := f.b.PatchEncryptionPolicy(ctx, apicontract.EncryptionPolicyPatch{ForgetPrevious: &apicontract.EncryptionForgetPrevious{Index: 0, Source: refA}})
	if err != nil || len(got.PreviousExternalKeys) != 0 {
		t.Fatalf("forgetting the reference of a superseded key = %+v, %v, want it gone", got.PreviousExternalKeys, err)
	}
}

func TestAReferenceThatDoesNotResolveAndOpensNothingCanBeForgotten_1517(t *testing.T) {
	f, k1, refA, refB := externalWorld1514(t)
	ctx := context.Background()
	pointAt1514(t, f, refB, true)
	if err := os.Remove(refA.File); err != nil {
		t.Fatal(err)
	}
	got, err := f.b.PatchEncryptionPolicy(ctx, apicontract.EncryptionPolicyPatch{ForgetPrevious: &apicontract.EncryptionForgetPrevious{Index: 0, Source: refA.String()}})
	if err != nil || len(got.PreviousExternalKeys) != 0 {
		t.Fatalf("forgetting a dead reference whose key %s has no ACTIVE copy = %+v, %v, want it gone", k1, got.PreviousExternalKeys, err)
	}
}

func TestResettingThePolicyIsRefusedWhileAKeptReferenceOpensACTIVECopies_1517(t *testing.T) {
	f, k1, refA := keptWorld1517(t)
	ctx := context.Background()
	_, err := f.b.ResetEncryptionPolicy(ctx)
	if !errors.Is(err, ErrEncryptionKeyInUse) || !strings.Contains(err.Error(), k1) || !strings.Contains(err.Error(), "reencrypt --key "+k1) {
		t.Fatalf("reset while the kept reference opens %s's copy = %v, want the refusal --forget-previous gives", k1, err)
	}
	if got := keptList1517(t, f); len(got) != 1 || got[0] != refA {
		t.Fatalf("a refused reset changed the kept list: %v", got)
	}
}

func TestResettingThePolicyIsRefusedWhileAKeptReferenceThatDoesNotResolveOpensACTIVECopies_1517(t *testing.T) {
	f, k1, refA := keptWorld1517(t)
	ctx := context.Background()
	if err := os.Remove(strings.TrimPrefix(refA, "file ")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.b.ResetEncryptionPolicy(ctx); !errors.Is(err, ErrEncryptionKeyInUse) || !strings.Contains(err.Error(), k1) {
		t.Fatalf("reset with a dead kept reference whose key %s has an ACTIVE copy = %v, want ErrEncryptionKeyInUse", k1, err)
	}
}

func TestResettingThePolicyWorksWhenNoKeptReferenceOpensACopy_1517(t *testing.T) {
	f, _, _, refB := externalWorld1514(t)
	ctx := context.Background()
	pointAt1514(t, f, refB, true)
	got, err := f.b.ResetEncryptionPolicy(ctx)
	if err != nil || len(got.PreviousExternalKeys) != 0 || got.Mode != "off" {
		t.Fatalf("reset with a kept reference that opens no copy = %+v, %v, want the policy off and nothing kept", got, err)
	}
}

func dryRunCopy1517(t *testing.T, f *recoveryFixture, oldKey string) apicontract.ReencryptCandidate {
	t.Helper()
	plan, err := f.b.PlanReencrypt(context.Background(), apicontract.StartReencryptRequest{KeyID: oldKey})
	if err != nil {
		t.Fatalf("PlanReencrypt: %v", err)
	}
	if plan.Refused != 1 || plan.WouldReencrypt != 0 {
		t.Fatalf("plan %+v, want the one copy counted as refused", plan)
	}
	return onlyCandidate1517(t, plan)
}

func TestTheDryRunNamesACopyInADisabledSetAndSaysWhyItIsNotMoved_1517(t *testing.T) {
	f, a, oldKey := reencryptWithLocalFirst1517(t, "warm", "other")
	f.b.state.Load().inner.Config.Sources[0].BackupSets[0].Disabled = true
	c := dryRunCopy1517(t, f, oldKey)
	if c.ArtifactID != a.String() || c.Verdict != "refused" || c.Refusal != "set_disabled" || !strings.Contains(c.Reason, "disabled") {
		t.Fatalf("candidate %+v, want %s named as refused with set_disabled and a reason that says the set is disabled", c, a)
	}
}

func TestTheDryRunNamesACopyOfABackupThatIsNotCompleteAndSaysWhyItIsNotMoved_1517(t *testing.T) {
	f, a, oldKey := reencryptWithLocalFirst1517(t, "warm", "other")
	if _, err := f.b.journal.RecordTransition(context.Background(), state.Transition{
		Artifact: a, Key: "q-1517", From: string(lifecycle.Complete), To: string(lifecycle.Quarantined), OccurredAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("control: quarantining the backup: %v", err)
	}
	c := dryRunCopy1517(t, f, oldKey)
	if c.ArtifactID != a.String() || c.Verdict != "refused" || c.Refusal != "backup_not_complete" || !strings.Contains(c.Reason, string(lifecycle.Quarantined)) {
		t.Fatalf("candidate %+v, want %s named as refused with backup_not_complete and a reason naming its state", c, a)
	}
}

func TestARunNeverPlansACopyTheDryRunSaysIsNotMoved_1517(t *testing.T) {
	f, _, oldKey := reencryptWithLocalFirst1517(t, "warm", "other")
	f.b.state.Load().inner.Config.Sources[0].BackupSets[0].Disabled = true
	res, err := f.b.RunReencrypt(context.Background(), apicontract.StartReencryptRequest{KeyID: oldKey, DestinationMedium: "other"})
	if err != nil {
		t.Fatalf("RunReencrypt: %v", err)
	}
	if res.Planned != 0 || len(res.Outcomes) != 0 {
		t.Fatalf("a run over a disabled set planned %+v, want nothing moved", res)
	}
}
