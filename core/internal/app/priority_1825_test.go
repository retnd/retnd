package app

import (
	"context"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/state"
)

func TestIssue1825_AnIntegritySetIsScrubbedOutsideTheDailyBudgetAndADriveLifeSetIsNot(t *testing.T) {
	ctx := context.Background()
	driveLife := testBackupSet(t, t.TempDir())
	driveLife.Name, driveLife.ID = "drive-life-set", mustSetID(t, "production", "drive-life-set")
	integrity := testBackupSet(t, t.TempDir())
	integrity.Name, integrity.ID = "integrity-set", mustSetID(t, "production", "integrity-set")
	integrity.AssuranceConfig = &config.AssuranceOverride{Priority: config.PriorityIntegrity}

	svc, journal := scrubService(t, config.Revalidation{}, driveLife, integrity)
	oneByte := int64(1)
	svc.Config.AssuranceBlock = &config.AssuranceBlock{Scrub: config.AssuranceScrub{ReadBudgetPerDay: &oneByte}}
	if err := svc.Config.ResolveAssurance(); err != nil {
		t.Fatal(err)
	}
	old := retentionTestNow.Add(-90 * 24 * time.Hour)
	spared := seedMovableArtifact(t, ctx, journal, driveLife, "one.dump", old)
	read := seedMovableArtifact(t, ctx, journal, integrity, "two.dump", old)

	if _, err := svc.Scrub(ctx, ScrubRequest{Trigger: state.ScrubBySchedule}); err != nil {
		t.Fatalf("Scrub: %v", err)
	}
	if p := localCopyOf(t, journal, read); p.ContentVerifiedAt == nil {
		t.Errorf("the integrity set's copy was held back by a one byte budget: state=%s", p.AssuranceState)
	}
	if p := localCopyOf(t, journal, spared); p.ContentVerifiedAt != nil {
		t.Errorf("the drive_life set's copy was read in full under a one byte budget")
	}
}

func TestIssue1825_ChangingASetsPriorityCountsFromTheNextScrubWithoutARestart(t *testing.T) {
	ctx := context.Background()
	bs := testBackupSet(t, t.TempDir())
	svc, journal := scrubService(t, config.Revalidation{}, bs)
	oneByte := int64(1)
	svc.Config.AssuranceBlock = &config.AssuranceBlock{Scrub: config.AssuranceScrub{ReadBudgetPerDay: &oneByte}}
	if err := svc.Config.ResolveAssurance(); err != nil {
		t.Fatal(err)
	}
	a := seedMovableArtifact(t, ctx, journal, bs, "one.dump", retentionTestNow.Add(-90*24*time.Hour))

	if _, err := svc.Scrub(ctx, ScrubRequest{Trigger: state.ScrubBySchedule}); err != nil {
		t.Fatal(err)
	}
	if p := localCopyOf(t, journal, a); p.ContentVerifiedAt != nil {
		t.Fatalf("under drive_life and a one byte budget the copy was read in full")
	}

	svc.Config.AssuranceBlock.Priority = config.PriorityIntegrity
	if err := svc.Config.ResolveAssurance(); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Scrub(ctx, ScrubRequest{Trigger: state.ScrubBySchedule}); err != nil {
		t.Fatal(err)
	}
	if p := localCopyOf(t, journal, a); p.ContentVerifiedAt == nil {
		t.Errorf("after the switch to integrity the copy was still held back")
	}
}
