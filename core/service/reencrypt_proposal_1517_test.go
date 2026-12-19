package service

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

func reencryptWithLocalFirst1517(t *testing.T, declared ...string) (*recoveryFixture, model.ArtifactID, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "root")
	f := newRecoveryFixture(t, fixtureOpts{cfg: func(c *config.Config) {
		requireEncryption(c)
		byID := map[string]config.StorageMedium{}
		for _, m := range c.StorageMediums {
			byID[m.ID] = m
		}
		mediums := []config.StorageMedium{{ID: config.MediumLocal, Type: config.StorageMediumTypeLocalVolume, Path: root}}
		for _, id := range declared {
			m, ok := byID[id]
			if !ok {
				t.Fatalf("control: the fixture declares no medium %q", id)
			}
			mediums = append(mediums, m)
		}
		c.StorageMediums = mediums
	}})
	fileBacked(t, f)
	ctx := context.Background()
	if _, err := f.b.CreateEncryptionKey(ctx, ""); err != nil {
		t.Fatalf("CreateEncryptionKey: %v", err)
	}
	a := seedComplete(t, f, "old.dump", "warm")
	keys, err := f.b.ListEncryptionKeys(ctx)
	if err != nil || len(keys.Keys) != 1 {
		t.Fatalf("control: want one key before the rotation, got %+v (err=%v)", keys, err)
	}
	oldKey := keys.Keys[0].ID
	if _, err := f.b.RotateEncryptionKey(ctx, ""); err != nil {
		t.Fatalf("RotateEncryptionKey: %v", err)
	}
	if err := f.b.journal.RecordPlacementEncryption(ctx, a, "warm", state.PlacementEncryption{
		FormatID: fixtureSuite, FormatVersion: 1, KeyID: oldKey,
		StoredHash: strings.Repeat("e", 64), StoredHashAlg: "sha256", StoredSize: int64(len(f.data)) + 200,
	}); err != nil {
		t.Fatalf("seeding the encrypted copy: %v", err)
	}
	if got := f.b.state.Load().inner.Config.StorageMediums[0].ID; got != config.MediumLocal {
		t.Fatalf("control: the first configured medium is %q, want local, the way a first run seeds it", got)
	}
	return f, a, oldKey
}

func onlyCandidate1517(t *testing.T, plan apicontract.ReencryptPlan) apicontract.ReencryptCandidate {
	t.Helper()
	if len(plan.Groups) != 1 || len(plan.Groups[0].Candidates) != 1 {
		t.Fatalf("plan %+v, want exactly one copy", plan)
	}
	return plan.Groups[0].Candidates[0]
}

func TestTheDryRunNeverProposesLocalDisk_1517(t *testing.T) {
	f, a, oldKey := reencryptWithLocalFirst1517(t, "warm", "other")
	ctx := context.Background()
	plan, err := f.b.PlanReencrypt(ctx, apicontract.StartReencryptRequest{KeyID: oldKey})
	if err != nil {
		t.Fatalf("PlanReencrypt: %v", err)
	}
	c := onlyCandidate1517(t, plan)
	if c.DestinationMedium == state.MediumLocal {
		t.Fatalf("the dry run proposed local disk for %s: %+v", a, c)
	}
	if c.ArtifactID != a.String() || c.DestinationMedium != "other" || c.Verdict != "would_reencrypt" || c.Refusal != "" {
		t.Fatalf("candidate %+v, want %s proposed onto other and offered", c, a)
	}
	if plan.WouldReencrypt != 1 || plan.Refused != 0 {
		t.Fatalf("totals %d/%d, want 1 would_reencrypt and 0 refused", plan.WouldReencrypt, plan.Refused)
	}
	scoped, err := f.b.PlanReencrypt(ctx, apicontract.StartReencryptRequest{KeyID: oldKey, DestinationMedium: c.DestinationMedium})
	if err != nil {
		t.Fatalf("PlanReencrypt onto the proposal: %v", err)
	}
	if s := onlyCandidate1517(t, scoped); s.Verdict != "would_reencrypt" {
		t.Fatalf("the dry run scoped to its own proposal says %+v, want would_reencrypt", s)
	}
}

func TestTheProposalIsTheFirstMediumThatCanTakeTheCopy_1517(t *testing.T) {
	f, _, oldKey := reencryptWithLocalFirst1517(t, "cold", "warm", "other")
	ctx := context.Background()
	control, err := f.b.PlanReencrypt(ctx, apicontract.StartReencryptRequest{KeyID: oldKey, DestinationMedium: "cold"})
	if err != nil {
		t.Fatalf("PlanReencrypt onto cold: %v", err)
	}
	if c := onlyCandidate1517(t, control); c.Verdict != "refused" {
		t.Fatalf("control: cold takes the copy (%+v), so it cannot show the proposal skipping a medium that refuses it", c)
	}
	plan, err := f.b.PlanReencrypt(ctx, apicontract.StartReencryptRequest{KeyID: oldKey})
	if err != nil {
		t.Fatalf("PlanReencrypt: %v", err)
	}
	if c := onlyCandidate1517(t, plan); c.DestinationMedium != "other" || c.Verdict != "would_reencrypt" {
		t.Fatalf("candidate %+v, want the proposal to pass over local and cold and land on other, the first medium that can take it", c)
	}
}

func TestWithNoSecondMediumTheDryRunAsksForOneInsteadOfBlamingLocal_1517(t *testing.T) {
	f, a, oldKey := reencryptWithLocalFirst1517(t, "warm")
	plan, err := f.b.PlanReencrypt(context.Background(), apicontract.StartReencryptRequest{KeyID: oldKey})
	if err != nil {
		t.Fatalf("PlanReencrypt: %v", err)
	}
	c := onlyCandidate1517(t, plan)
	if c.ArtifactID != a.String() || c.Verdict != "refused" || c.Refusal != "no_destination" || c.DestinationMedium != "" {
		t.Fatalf("candidate %+v, want it refused as no_destination with no destination named", c)
	}
	if !strings.Contains(c.Reason, "second storage medium") || strings.Contains(c.Reason, "plaintext") {
		t.Fatalf("reason %q, want it to ask for a second storage medium and not blame local disk", c.Reason)
	}
}
