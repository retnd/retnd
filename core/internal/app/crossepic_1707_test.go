package app

import (
	"context"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/model"
)

type bracketingWorkflow struct {
	events []string
}

func (w *bracketingWorkflow) AroundBackupSet(ctx context.Context, set config.BackupSet, backup func(context.Context) error) error {
	w.events = append(w.events, "before "+set.ID.String())
	err := backup(ctx)
	w.events = append(w.events, "after "+set.ID.String())
	return err
}

func TestTheWorkflowBracketsAnIncrementalSetsPassLikeAnArtifactSets_1707(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	svc, _, artifact, incremental := gatedService(t)
	svc.Config.IncrementalEngine = config.IncrementalEngine{}
	svc.Repositories = nil
	wf := &bracketingWorkflow{}
	svc.Workflow = wf

	rows := cycleRows(svc.RunCycle(context.Background()))

	if rows[incremental.ID].Snapshot == nil {
		t.Fatalf("the incremental set's pass never reached the snapshot pipeline, so there is nothing for the workflow to have bracketed: %+v", rows[incremental.ID])
	}
	for _, set := range []config.BackupSet{artifact, incremental} {
		before, after := -1, -1
		for i, e := range wf.events {
			switch e {
			case "before " + set.ID.String():
				before = i
			case "after " + set.ID.String():
				after = i
			}
		}
		if before < 0 || after < before {
			t.Errorf("the workflow did not bracket %s (%s engine): events %v", set.ID, set.Engine, wf.events)
		}
	}
}

func TestTheRecoveryTestClaimOfASetOnTheNewDefaultsIsReadFromItsLadder_1707(t *testing.T) {
	bs := testBackupSet(t, t.TempDir())
	bs.Engine = model.EngineKopia
	bs.UUID = "8a3e1b52-4c6d-4f0e-9b7a-2d5c8e1f3a46"
	bs.VerificationLevelConfig = "content_sample"
	bs.VerificationSamplePercentConfig = 5
	bs.VerificationFullEvery = config.Duration(168 * time.Hour)
	bs.VerificationRestoreDrillEvery = config.Duration(720 * time.Hour)
	stages := accepts()
	svc, _, _ := recoveryService(t, stages)
	svc.Config = testConfig(t, testSource("production", bs))

	res, err := svc.RecoveryTest(context.Background(), RecoveryTestRequest{Set: bs.ID})
	if err != nil {
		t.Fatalf("RecoveryTest: %v", err)
	}
	if !res.ReadOnly || len(stages.validated) != 0 {
		t.Errorf("a kopia set with the drill cadence the defaults give it ran a second drill instead of reading its ladder (readonly=%v, runs=%d)", res.ReadOnly, len(stages.validated))
	}
}
