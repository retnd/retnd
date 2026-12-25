package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/state"
)

func TestScrub_TheDailyNeedLeavesOutSetsOnIntegrity_1835(t *testing.T) {
	ctx := context.Background()
	bs := testBackupSet(t, t.TempDir())
	bs.AssuranceConfig = &config.AssuranceOverride{Priority: config.PriorityIntegrity}
	svc, journal := scrubService(t, scrubReval, bs)
	seedMovableArtifact(t, ctx, journal, bs, "one.dump", retentionTestNow.Add(-48*time.Hour))
	need, err := svc.scrubDailyNeed(journal)(ctx)
	if err != nil || need != 0 {
		t.Errorf("need = %d, %v; a set read outside the budget owes the budget nothing", need, err)
	}
}

func TestScrub_TheDailyNeedFollowsAChangedCadenceAtOnce_1833(t *testing.T) {
	ctx := context.Background()
	bs := testBackupSet(t, t.TempDir())
	svc, journal := scrubService(t, scrubReval, bs)
	seedMovableArtifact(t, ctx, journal, bs, "one.dump", retentionTestNow.Add(-48*time.Hour))
	need := svc.scrubDailyNeed(journal)
	before, err := need(ctx)
	if err != nil || before == 0 {
		t.Fatalf("need = %d, %v", before, err)
	}
	weekly := scrubReval
	weekly.Interval = config.Duration(7 * 24 * time.Hour)
	svc.Config.Sources[0].BackupSets[0].Revalidation = weekly
	after, err := need(ctx)
	if err != nil || after >= before {
		t.Errorf("need was %d at a daily cadence and is %d at a weekly one, want less", before, after)
	}
}

func TestScrub_AStarvedSetRaisesTheShortfallWarningOnce_1833(t *testing.T) {
	ctx := context.Background()
	svc, _, logs := budgetedScrubService(t, 1<<30)
	svc.Now = fixedNow(retentionTestNow.Add(10 * 24 * time.Hour))
	journal := svc.Journal.(scrubJournal)
	b := svc.scrubBudget(journal)
	svc.observeScrubBudget(ctx, b)
	svc.observeScrubBudget(ctx, b)
	if got := strings.Count(logs.String(), "scrub_budget_short"); got != 1 {
		t.Errorf("%d scrub_budget_short lines for a set nothing completed in for 10 days, want one:\n%s", got, logs.String())
	}
}

func TestScrub_TheShortfallWarningNamesTheCopyThatWaited_1833(t *testing.T) {
	ctx := context.Background()
	svc, _, logs := budgetedScrubService(t, 1<<30)
	svc.Now = fixedNow(retentionTestNow.Add(10 * 24 * time.Hour))
	svc.observeScrubBudget(ctx, svc.scrubBudget(svc.Journal.(scrubJournal)))
	line := logs.String()
	if !strings.Contains(line, "starved_copy") || !strings.Contains(line, ".dump") {
		t.Errorf("the warning does not name the copy that waited:\n%s", line)
	}
}

func TestScrub_AWellServedSetRaisesNoShortfallWarning_1833(t *testing.T) {
	ctx := context.Background()
	svc, _, logs := budgetedScrubService(t, 1<<30)
	if _, err := svc.Scrub(ctx, ScrubRequest{Trigger: state.ScrubBySchedule}); err != nil {
		t.Fatal(err)
	}
	svc.Now = fixedNow(retentionTestNow.Add(2 * time.Hour))
	svc.observeScrubBudget(ctx, svc.scrubBudget(svc.Journal.(scrubJournal)))
	if strings.Contains(logs.String(), "scrub_budget_short") {
		t.Errorf("a set whose copies were just read raised the warning:\n%s", logs.String())
	}
}

func TestScrub_SetsTakeTurnsByTheirOldestDueCopy_1833(t *testing.T) {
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
	seedMovableArtifact(t, ctx, journal, second, "b.dump", retentionTestNow.Add(-90*24*time.Hour))
	if _, err := svc.Scrub(ctx, ScrubRequest{Trigger: state.ScrubBySchedule}); err != nil {
		t.Fatal(err)
	}
	svc.Now = fixedNow(retentionTestNow.Add(40 * time.Hour))
	sets := svc.setsByOldestDue(ctx, []config.BackupSet{first, second})
	if len(sets) != 2 || sets[0].ID != second.ID {
		t.Errorf("order = %s then %s, want the set that was not read yesterday first", sets[0].ID, sets[1].ID)
	}
}
