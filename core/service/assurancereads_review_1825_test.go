package service

import (
	"context"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

func recordLocalCopy(t *testing.T, journal *state.Journal, artifact model.ArtifactID, path string, size int64, at time.Time) {
	t.Helper()
	if _, err := journal.RecordTransition(context.Background(), state.Transition{
		Artifact: artifact, Key: "placement-" + artifact.Name, From: "COMPLETE", To: "COMPLETE", OccurredAt: at,
		Placement: &state.PlacementUpdate{
			Medium: state.MediumLocal, Location: path, Size: &size, Hash: "00", HashAlg: "sha256", Status: state.PlacementActive,
		},
	}); err != nil {
		t.Fatalf("recording the local copy: %v", err)
	}
}

func TestIssue1825_ABackupSetThatWasNeverVerifiedHasNoCoverageAgeAndNoLastFullCoverage(t *testing.T) {
	bs := retentionTestBackupSet(t, t.TempDir())
	journal := openTestJournal(t)
	ctx := context.Background()
	artifact := seedCompleteArtifact(t, ctx, journal, bs, "backup.dump", time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC), "twenty bytes!!!!!!!!")
	path := bs.LocalPath + "/backup.dump"
	recordLocalCopy(t, journal, artifact, path, 20, time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC))
	if err := journal.RecordLocalContentCheck(ctx, state.LocalContentCheck{
		Artifact: artifact, Path: path, HashAlg: "sha256", Hash: "00",
	}); err != nil {
		t.Fatal(err)
	}
	svc := New(retentionTestConfig(bs, retentionTodayOnlyChain()), journal, nil, nil)

	reads, err := svc.AssuranceReads(ctx, "")
	if err != nil {
		t.Fatal(err)
	}

	if len(reads.Sets) != 1 || reads.Sets[0].LocalBytes == 0 {
		t.Fatalf("Sets = %+v, want one set with local bytes", reads.Sets)
	}
	if reads.Sets[0].CoverageAge != nil {
		t.Errorf("CoverageAge = %v for a copy that was never verified, want nil", *reads.Sets[0].CoverageAge)
	}
	if reads.LastFullCoverageAt != nil {
		t.Errorf("LastFullCoverageAt = %v for a copy that was never verified, want nil", *reads.LastFullCoverageAt)
	}
}

func TestIssue1825_AVerifiedCopyReportsItsCoverageAge(t *testing.T) {
	bs := retentionTestBackupSet(t, t.TempDir())
	journal := openTestJournal(t)
	ctx := context.Background()
	artifact := seedCompleteArtifact(t, ctx, journal, bs, "backup.dump", time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC), "twenty bytes!!!!!!!!")
	verified := time.Now().Add(-36 * time.Hour).UTC().Truncate(time.Second)
	path := bs.LocalPath + "/backup.dump"
	recordLocalCopy(t, journal, artifact, path, 20, time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC))
	if err := journal.RecordLocalContentCheck(ctx, state.LocalContentCheck{
		Artifact: artifact, Path: path, HashAlg: "sha256", Hash: "00", ContentVerifiedAt: verified,
	}); err != nil {
		t.Fatal(err)
	}
	svc := New(retentionTestConfig(bs, retentionTodayOnlyChain()), journal, nil, nil)

	reads, err := svc.AssuranceReads(ctx, "")
	if err != nil {
		t.Fatal(err)
	}

	if reads.LastFullCoverageAt == nil || !reads.LastFullCoverageAt.Equal(verified) {
		t.Fatalf("LastFullCoverageAt = %v, want %v", reads.LastFullCoverageAt, verified)
	}
	if reads.Sets[0].CoverageAge == nil || *reads.Sets[0].CoverageAge < 35*time.Hour || *reads.Sets[0].CoverageAge > 37*time.Hour {
		t.Errorf("CoverageAge = %v, want about 36h", reads.Sets[0].CoverageAge)
	}
}
