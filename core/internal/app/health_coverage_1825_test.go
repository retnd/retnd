package app

import (
	"context"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/state"
)

func TestIssue1825_HealthReportCarriesTheScrubCoverageAgeAndTheLastFullCoverage(t *testing.T) {
	localDir := t.TempDir()
	bs := testBackupSet(t, localDir)
	tr := newFakeTransport()
	tr.put("backup.dump", "health payload", epoch.Unix())
	journal := openJournal(t)
	svc := New(testConfig(t, testSource("production", bs)), journal, tr, nil)
	svc.Now = fixedNow(epoch)
	ctx := context.Background()
	svc.RunCycle(ctx)

	records, err := journal.ListByBackupSet(ctx, bs.ID)
	if err != nil || len(records) != 1 {
		t.Fatalf("ListByBackupSet = %v, %v, want one record", records, err)
	}
	local, ok := records[0].LocalPlacement()
	if !ok {
		t.Fatal("the cycle left no local copy")
	}
	verified := epoch.Add(-30 * time.Hour)
	if err := journal.RecordLocalContentCheck(ctx, state.LocalContentCheck{
		Artifact: records[0].Artifact, Path: local.Location, HashAlg: "sha256", Hash: "00", ContentVerifiedAt: verified,
	}); err != nil {
		t.Fatal(err)
	}

	report, err := svc.BuildHealthReport(ctx, VersionInfo{})
	if err != nil {
		t.Fatal(err)
	}

	age := report.BackupSets[0].ScrubCoverageAge
	if age == nil || *age != 30*time.Hour {
		t.Errorf("ScrubCoverageAge = %v, want 30h", age)
	}
	if report.Reads.LastFullCoverage == nil || !report.Reads.LastFullCoverage.Equal(verified) {
		t.Errorf("LastFullCoverage = %v, want %v", report.Reads.LastFullCoverage, verified)
	}
}

func TestIssue1825_HealthReportSaysNothingAboutCoverageForACopyThatWasNeverVerified(t *testing.T) {
	localDir := t.TempDir()
	bs := testBackupSet(t, localDir)
	tr := newFakeTransport()
	tr.put("backup.dump", "health payload", epoch.Unix())
	journal := openJournal(t)
	svc := New(testConfig(t, testSource("production", bs)), journal, tr, nil)
	svc.Now = fixedNow(epoch)
	ctx := context.Background()
	svc.RunCycle(ctx)

	records, err := journal.ListByBackupSet(ctx, bs.ID)
	if err != nil || len(records) != 1 {
		t.Fatalf("ListByBackupSet = %v, %v, want one record", records, err)
	}
	local, _ := records[0].LocalPlacement()
	if err := journal.RecordLocalContentCheck(ctx, state.LocalContentCheck{
		Artifact: records[0].Artifact, Path: local.Location, HashAlg: "sha256", Hash: "00",
	}); err != nil {
		t.Fatal(err)
	}

	report, err := svc.BuildHealthReport(ctx, VersionInfo{})
	if err != nil {
		t.Fatal(err)
	}

	if age := report.BackupSets[0].ScrubCoverageAge; age != nil {
		t.Errorf("ScrubCoverageAge = %v for a copy nobody verified, want nil", *age)
	}
	if report.Reads.LastFullCoverage != nil {
		t.Errorf("LastFullCoverage = %v for a copy nobody verified, want nil", *report.Reads.LastFullCoverage)
	}
}
