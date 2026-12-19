package service

import (
	"context"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

func tierHeldReencryptFixture(t *testing.T, tierMedium string) (f *recoveryFixture, old model.ArtifactID, oldKey string) {
	t.Helper()
	f = newRecoveryFixture(t, fixtureOpts{cfg: func(c *config.Config) {
		requireEncryption(c)
		c.Retention.Tiers = []config.RetentionTier{{Name: "daily", Granularity: "day", Keep: 7, Medium: tierMedium}}
		resolveTestRetention(c)
	}})
	fileBacked(t, f)
	ctx := context.Background()
	created, err := f.b.CreateEncryptionKey(ctx, "")
	if err != nil {
		t.Fatalf("CreateEncryptionKey: %v", err)
	}
	oldKey = created.ID
	old = seedComplete(t, f, "old.dump", "warm")
	if _, err := f.b.RotateEncryptionKey(ctx, ""); err != nil {
		t.Fatalf("RotateEncryptionKey: %v", err)
	}
	if err := f.b.journal.RecordPlacementEncryption(ctx, old, "warm", state.PlacementEncryption{
		FormatID: fixtureSuite, FormatVersion: 1, KeyID: oldKey,
		StoredHash: strings.Repeat("e", 64), StoredHashAlg: "sha256", StoredSize: int64(len(f.data)) + 200,
	}); err != nil {
		t.Fatalf("seeding the encrypted copy: %v", err)
	}
	return f, old, oldKey
}

func copiesRecording(t *testing.T, f *recoveryFixture, keyID string) int {
	t.Helper()
	keys, err := f.b.ListEncryptionKeys(context.Background())
	if err != nil {
		t.Fatalf("ListEncryptionKeys: %v", err)
	}
	for _, k := range keys.Keys {
		if k.ID == keyID {
			return k.CopiesRecording
		}
	}
	t.Fatalf("key %s is not listed", keyID)
	return 0
}

func TestTheReencryptDryRunRefusesACopyATierStillSelects_1517(t *testing.T) {
	f, old, oldKey := tierHeldReencryptFixture(t, "warm")
	plan, err := f.b.PlanReencrypt(context.Background(), apicontract.StartReencryptRequest{KeyID: oldKey, DestinationMedium: "other"})
	if err != nil {
		t.Fatalf("PlanReencrypt: %v", err)
	}
	if plan.WouldReencrypt != 0 || plan.Refused != 1 || len(plan.Groups) != 1 || len(plan.Groups[0].Candidates) != 1 {
		t.Fatalf("plan %+v, want the one copy refused", plan)
	}
	c := plan.Groups[0].Candidates[0]
	if c.ArtifactID != old.String() || c.Verdict != "refused" || c.Refusal != "tier_still_selects" {
		t.Fatalf("candidate %+v, want it refused as tier_still_selects", c)
	}
	for _, want := range []string{"daily", "warm", "other", "retnd settings patch --tier-medium"} {
		if !strings.Contains(c.Reason, want) {
			t.Errorf("the reason does not name %q:\n%s", want, c.Reason)
		}
	}
}

func TestTheReencryptRunRefusesACopyATierStillSelectsBeforeWritingAnything_1517(t *testing.T) {
	f, old, oldKey := tierHeldReencryptFixture(t, "warm")
	ctx := context.Background()
	f.store.mu.Lock()
	objectsBefore := len(f.store.objects)
	f.store.mu.Unlock()

	got, err := f.b.RunReencrypt(ctx, apicontract.StartReencryptRequest{KeyID: oldKey, DestinationMedium: "other"})
	if err != nil {
		t.Fatalf("RunReencrypt: %v", err)
	}
	if got.Planned != 0 || got.Refused != 1 || got.Completed != 0 {
		t.Fatalf("result %+v, want nothing planned and the copy refused", got)
	}
	if len(got.Outcomes) != 1 || got.Outcomes[0].ArtifactID != old.String() || got.Outcomes[0].Refusal != "tier_still_selects" ||
		!strings.Contains(got.Outcomes[0].Reason, "retnd settings patch --tier-medium") {
		t.Fatalf("outcomes %+v, want the copy refused as tier_still_selects naming the command", got.Outcomes)
	}
	if moves, err := f.b.journal.ListMoves(ctx); err != nil || len(moves) != 0 {
		t.Fatalf("%d move(s) after the refusal (err=%v)", len(moves), err)
	}
	f.store.mu.Lock()
	objectsAfter := len(f.store.objects)
	f.store.mu.Unlock()
	if objectsAfter != objectsBefore {
		t.Fatalf("%d object(s) on the media after the refusal, want %d", objectsAfter, objectsBefore)
	}
	if n := copiesRecording(t, f, oldKey); n != 1 {
		t.Fatalf("key %s counts %d ACTIVE copies after the refused run, want 1: the copy the tier selects is still under it", oldKey, n)
	}
}

func TestTheBackgroundReencryptPlansNothingForACopyATierStillSelects_1517(t *testing.T) {
	f, _, oldKey := tierHeldReencryptFixture(t, "warm")
	ctx := context.Background()
	if _, err := f.b.StartReencrypt(ctx, apicontract.StartReencryptRequest{KeyID: oldKey, DestinationMedium: "other"}); err != nil {
		t.Fatalf("StartReencrypt: %v", err)
	}
	idle(t, f)
	if moves, err := f.b.journal.ListMoves(ctx); err != nil || len(moves) != 0 {
		t.Fatalf("%d move(s) after the background run (err=%v)", len(moves), err)
	}
	if n := copiesRecording(t, f, oldKey); n != 1 {
		t.Fatalf("key %s counts %d ACTIVE copies after the background run, want 1", oldKey, n)
	}
}

func TestATierOnTheDestinationDoesNotHoldTheReencrypt_1517(t *testing.T) {
	f, _, oldKey := tierHeldReencryptFixture(t, "other")
	plan, err := f.b.PlanReencrypt(context.Background(), apicontract.StartReencryptRequest{KeyID: oldKey, DestinationMedium: "other"})
	if err != nil {
		t.Fatalf("PlanReencrypt: %v", err)
	}
	if plan.WouldReencrypt != 1 || plan.Refused != 0 {
		t.Fatalf("plan %+v, want the copy offered once its tier points at the destination", plan)
	}
}
