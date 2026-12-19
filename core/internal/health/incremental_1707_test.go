package health

import (
	"strings"
	"testing"
	"time"
)

func incrementalInputs(snapshot *SnapshotHealth) BackupSetInputs {
	return BackupSetInputs{Incremental: true, Snapshot: snapshot}
}

func TestAnIncrementalSetWithAVerifiedRestorePointIsHealthyAndNamesIt_1707(t *testing.T) {
	now := time.Now().UTC()
	good := now.Add(-time.Hour)
	started := now.Add(-time.Hour - time.Minute)
	got := ComputeBackupSetHealth(testSet, nil, nil, PlacementEvidence{}, day, incrementalInputs(&SnapshotHealth{
		RunID:              "run-1",
		SnapshotID:         "snap-1",
		Phase:              "SUCCESS",
		VerificationStatus: "passed",
		LastKnownGoodAt:    &good,
		StartedAt:          started,
		CompletedAt:        &good,
	}), now)

	if got.State != Healthy {
		t.Errorf("State = %s (%s), want HEALTHY: a verified restore point inside the threshold is a backup", got.State, got.Reason)
	}
	if strings.Contains(strings.ToLower(got.Reason), "artifact") {
		t.Errorf("Reason = %q, an incremental set has restore points and no artifacts", got.Reason)
	}
	if got.NewestGoodBackupAt == nil || !got.NewestGoodBackupAt.Equal(good) {
		t.Errorf("NewestGoodBackupAt = %v, want the last known good restore point %v", got.NewestGoodBackupAt, good)
	}
	if got.LastCompletedBackupAt == nil || !got.LastCompletedBackupAt.Equal(good) {
		t.Errorf("LastCompletedBackupAt = %v, want when the newest run came to rest, %v", got.LastCompletedBackupAt, good)
	}
}

func TestAnIncrementalSetThatHasNeverTakenARestorePointSaysSoInItsOwnWords_1707(t *testing.T) {
	now := time.Now().UTC()
	got := ComputeBackupSetHealth(testSet, nil, nil, PlacementEvidence{}, day, incrementalInputs(nil), now)

	if got.State != Degraded {
		t.Errorf("State = %s (%s), want DEGRADED: nothing has been taken yet", got.State, got.Reason)
	}
	if strings.Contains(strings.ToLower(got.Reason), "artifact") {
		t.Errorf("Reason = %q, an incremental set has restore points and no artifacts", got.Reason)
	}
	if !strings.Contains(got.Reason, "restore point") {
		t.Errorf("Reason = %q, want it to say no restore point has been taken", got.Reason)
	}
}

func TestAnIncrementalSetWhoseNewestRestorePointIsPastTheThresholdIsStale_1707(t *testing.T) {
	now := time.Now().UTC()
	good := now.Add(-5 * day)
	got := ComputeBackupSetHealth(testSet, nil, nil, PlacementEvidence{}, day, incrementalInputs(&SnapshotHealth{
		RunID:           "run-1",
		SnapshotID:      "snap-1",
		Phase:           "SUCCESS",
		LastKnownGoodAt: &good,
		StartedAt:       good.Add(-time.Minute),
		CompletedAt:     &good,
	}), now)

	if got.State != Stale {
		t.Errorf("State = %s (%s), want STALE: the freshness guarantee broke and nothing recent says otherwise", got.State, got.Reason)
	}
	if strings.Contains(strings.ToLower(got.Reason), "artifact") || !strings.Contains(got.Reason, "restore point") {
		t.Errorf("Reason = %q, want it in restore points", got.Reason)
	}
}

func TestAnIncrementalSetWithARecentRunButNoKnownGoodPointIsDegradedInRestorePointWords_1707(t *testing.T) {
	now := time.Now().UTC()
	started := now.Add(-time.Minute)
	got := ComputeBackupSetHealth(testSet, nil, nil, PlacementEvidence{}, day, incrementalInputs(&SnapshotHealth{
		RunID:     "run-1",
		Phase:     "SNAPSHOT_WRITE",
		StartedAt: started,
	}), now)

	if got.State != Degraded {
		t.Errorf("State = %s (%s), want DEGRADED", got.State, got.Reason)
	}
	if strings.Contains(strings.ToLower(got.Reason), "artifact") || !strings.Contains(got.Reason, "restore point") {
		t.Errorf("Reason = %q, want it in restore points", got.Reason)
	}
}

func TestAnArtifactSetKeepsItsArtifactWordsAndIgnoresSnapshotInputs_1707(t *testing.T) {
	now := time.Now().UTC()
	got := ComputeBackupSetHealth(testSet, nil, nil, PlacementEvidence{}, day, BackupSetInputs{}, now)

	if got.State != Degraded || !strings.Contains(got.Reason, "no artifact has ever been discovered") {
		t.Errorf("an artifact set with no history reads %s (%s), want the artifact sentence unchanged", got.State, got.Reason)
	}
}

func TestAnIncrementalSetWhoseNewestRunFailedIsNotHealthyBesideAnOlderKnownGoodPoint_1707(t *testing.T) {
	now := time.Now().UTC()
	good := now.Add(-2 * time.Hour)
	failedAt := now.Add(-time.Hour)
	for name, newest := range map[string]*SnapshotHealth{
		"the newest run failed": {
			RunID:           "run-2",
			Phase:           "FAILED",
			LastKnownGoodAt: &good,
			StartedAt:       failedAt.Add(-time.Minute),
			CompletedAt:     &failedAt,
		},
		"the newest point failed its verification": {
			RunID:              "run-2",
			SnapshotID:         "snap-2",
			Phase:              "FAILED",
			VerificationStatus: "failed",
			VerificationFailed: true,
			LastKnownGoodAt:    &good,
			StartedAt:          failedAt.Add(-time.Minute),
			CompletedAt:        &failedAt,
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := ComputeBackupSetHealth(testSet, nil, nil, PlacementEvidence{}, day, incrementalInputs(newest), now)

			if got.State != Degraded {
				t.Errorf("State = %s (%s), want DEGRADED: an older restore point is fine, but the newest run did not become one", got.State, got.Reason)
			}
			if strings.Contains(got.Reason, "nothing needs attention") || !strings.Contains(got.Reason, "restore point") {
				t.Errorf("Reason = %q, want it to say the newest run failed, in restore points", got.Reason)
			}
			if got.NewestGoodBackupAt == nil || !got.NewestGoodBackupAt.Equal(good) {
				t.Errorf("NewestGoodBackupAt = %v, want the older known-good point %v", got.NewestGoodBackupAt, good)
			}
		})
	}
}
