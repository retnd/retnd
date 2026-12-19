package service

import (
	"context"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/model"
)

func tierHeldRetroFixture(t *testing.T, tierMedium string) (*recoveryFixture, model.ArtifactID) {
	t.Helper()
	f := newRecoveryFixture(t, fixtureOpts{cfg: func(c *config.Config) {
		requireEncryption(c)
		c.Retention.Tiers = []config.RetentionTier{{Name: "daily", Granularity: "day", Keep: 7, Medium: tierMedium}}
		resolveTestRetention(c)
	}})
	fileBacked(t, f)
	if _, err := f.b.CreateEncryptionKey(context.Background(), ""); err != nil {
		t.Fatalf("CreateEncryptionKey: %v", err)
	}
	return f, seedComplete(t, f, "plain.dump", "warm")
}

func TestTheEncryptExistingDryRunRefusesAPlaintextCopyATierStillSelects_1517(t *testing.T) {
	f, a := tierHeldRetroFixture(t, "warm")
	plan, err := f.b.PlanEncryptExisting(context.Background(), a.Set.String(), "", "other")
	if err != nil {
		t.Fatalf("PlanEncryptExisting: %v", err)
	}
	if plan.WouldEncrypt != 0 || plan.Refused != 1 || len(plan.Candidates) != 1 {
		t.Fatalf("plan %+v, want the one plaintext copy refused", plan)
	}
	c := plan.Candidates[0]
	if c.ArtifactID != a.String() || c.Verdict != "refused" || c.Refusal != "tier_still_selects" {
		t.Fatalf("candidate %+v, want it refused as tier_still_selects", c)
	}
	for _, want := range []string{"daily", "warm", "other", "retnd settings patch --tier-medium"} {
		if !strings.Contains(c.Reason, want) {
			t.Errorf("the reason does not name %q:\n%s", want, c.Reason)
		}
	}
}

func TestTheEncryptExistingRunAgreesWithItsDryRunForAPlaintextCopyATierStillSelects_1517(t *testing.T) {
	f, a := tierHeldRetroFixture(t, "warm")
	ctx := context.Background()
	f.store.mu.Lock()
	objectsBefore := len(f.store.objects)
	f.store.mu.Unlock()

	got, err := f.b.RunEncryptExisting(ctx, retroReq(a))
	if err != nil {
		t.Fatalf("RunEncryptExisting: %v", err)
	}
	if got.Planned != 0 || got.Refused != 1 || got.Completed != 0 {
		t.Fatalf("result %+v, want nothing planned and the plaintext copy refused, as the dry run says", got)
	}
	if len(got.Outcomes) != 1 || got.Outcomes[0].Refusal != "tier_still_selects" {
		t.Fatalf("outcomes %+v, want the copy refused as tier_still_selects", got.Outcomes)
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
}

func TestATierOnTheDestinationDoesNotHoldEncryptExisting_1517(t *testing.T) {
	f, a := tierHeldRetroFixture(t, "other")
	plan, err := f.b.PlanEncryptExisting(context.Background(), a.Set.String(), "", "other")
	if err != nil {
		t.Fatalf("PlanEncryptExisting: %v", err)
	}
	if plan.WouldEncrypt != 1 || plan.Refused != 0 {
		t.Fatalf("plan %+v, want the plaintext copy offered once its tier points at the destination", plan)
	}
}
