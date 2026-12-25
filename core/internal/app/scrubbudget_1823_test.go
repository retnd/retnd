package app

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/obs"
	"github.com/retnd/retnd/core/internal/revalidate"
	"github.com/retnd/retnd/core/internal/state"
)

func budgetedScrubService(t *testing.T, budget int64) (*Service, *state.Journal, *bytes.Buffer) {
	t.Helper()
	bs := testBackupSet(t, t.TempDir())
	svc, journal := scrubService(t, scrubReval, bs)
	var logs bytes.Buffer
	svc.Logger = obs.New(&logs, obs.LevelInfo)
	svc.Config.AssuranceBlock = &config.AssuranceBlock{Scrub: config.AssuranceScrub{ReadBudgetPerDay: &budget}}
	if err := svc.Config.ResolveAssurance(); err != nil {
		t.Fatalf("ResolveAssurance: %v", err)
	}
	for _, name := range []string{"one.dump", "two.dump"} {
		seedMovableArtifact(t, context.Background(), journal, bs, name, retentionTestNow.Add(-48*time.Hour))
	}
	return svc, journal, &logs
}

func TestScrub_WarnsOnceWhenTheBudgetCannotCoverTheCadenceAndSaysSoInTheGauge(t *testing.T) {
	ctx := context.Background()
	svc, _, logs := budgetedScrubService(t, 5)

	if _, err := svc.Scrub(ctx, ScrubRequest{Trigger: state.ScrubBySchedule}); err != nil {
		t.Fatalf("Scrub: %v", err)
	}
	if _, err := svc.Scrub(ctx, ScrubRequest{Trigger: state.ScrubBySchedule}); err != nil {
		t.Fatalf("second Scrub: %v", err)
	}
	if got := strings.Count(logs.String(), "scrub_budget_short"); got != 1 {
		t.Errorf("%d scrub_budget_short lines in two passes, want exactly one:\n%s", got, logs.String())
	}
	reading, ok := svc.ScrubBudgetReading(ctx)
	if !ok || !reading.Short || reading.LimitBytesPerDay != 5 || reading.NeedBytesPerDay <= 5 {
		t.Errorf("reading = %+v, %v; want a budget of 5 reported short", reading, ok)
	}
	if reading.RemainingBytes != 0 {
		t.Errorf("remaining = %d, want 0 after the pass spent it", reading.RemainingBytes)
	}
}

func TestScrub_AnAbsentBudgetIsOneAndAHalfTimesWhatTheSetsOweADay(t *testing.T) {
	ctx := context.Background()
	bs := testBackupSet(t, t.TempDir())
	svc, journal := scrubService(t, scrubReval, bs)
	for _, name := range []string{"one.dump", "two.dump"} {
		seedMovableArtifact(t, ctx, journal, bs, name, retentionTestNow.Add(-48*time.Hour))
	}
	reading, ok := svc.ScrubBudgetReading(ctx)
	if !ok {
		t.Fatal("a default install has no budget reading")
	}
	if reading.LimitBytesPerDay != revalidate.MinDefaultBudget || reading.NeedBytesPerDay == 0 {
		t.Errorf("limit = %d for a need of %d, want the floor %d", reading.LimitBytesPerDay, reading.NeedBytesPerDay, revalidate.MinDefaultBudget)
	}
	if reading.Short {
		t.Error("the default budget reads as short")
	}
}

func TestScrub_AWrittenZeroIsNoBudgetAndNoReading(t *testing.T) {
	ctx := context.Background()
	svc, _, _ := budgetedScrubService(t, 0)
	if _, ok := svc.ScrubBudgetReading(ctx); ok {
		t.Error("a budget of 0 produced a reading")
	}
	sum, err := svc.Scrub(ctx, ScrubRequest{Trigger: state.ScrubBySchedule})
	if err != nil || sum.Passed != 2 {
		t.Errorf("summary = %+v, %v; want both copies passed", sum, err)
	}
}
