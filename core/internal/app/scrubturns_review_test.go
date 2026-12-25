package app

import (
	"context"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/state"
)

func TestScheduledScrubGivesEverySetATurnUnderADailyBudgetThatFitsOneCopy(t *testing.T) {
	ctx := context.Background()
	first := testBackupSet(t, t.TempDir())
	first.Name, first.ID = "first", mustSetID(t, "production", "first")
	second := testBackupSet(t, t.TempDir())
	second.Name, second.ID = "second", mustSetID(t, "production", "second")
	svc, journal := scrubService(t, scrubReval, first, second)
	budget := int64(len("the bytes of a.dump"))
	svc.Config.AssuranceBlock = &config.AssuranceBlock{Scrub: config.AssuranceScrub{ReadBudgetPerDay: &budget, Cadence: config.Duration(24 * time.Hour)}}
	if err := svc.Config.ResolveAssurance(); err != nil {
		t.Fatal(err)
	}
	seedMovableArtifact(t, ctx, journal, first, "a.dump", retentionTestNow.Add(-90*24*time.Hour))
	b := seedMovableArtifact(t, ctx, journal, second, "b.dump", retentionTestNow.Add(-90*24*time.Hour))

	for pass := 0; pass < 20; pass++ {
		svc.Now = fixedNow(retentionTestNow.Add(time.Duration(pass) * 40 * time.Hour))
		if _, err := svc.Scrub(ctx, ScrubRequest{Trigger: state.ScrubBySchedule}); err != nil {
			t.Fatal(err)
		}
	}

	if p := localCopyOf(t, journal, b); p.ContentVerifiedAt == nil {
		t.Errorf("the second set was never read in 20 scheduled passes: the first set takes the whole budget every time")
	}
}
