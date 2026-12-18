package app

import (
	"context"
	"errors"
	"testing"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/model"
)

func cycleRows(report CycleReport) map[model.BackupSetID]BackupSetCycleResult {
	rows := map[model.BackupSetID]BackupSetCycleResult{}
	for _, set := range report.Sets {
		rows[set.Set] = set
	}
	return rows
}

func TestRunCycle_WithNoGateInTheFileTheIncrementalSetRuns_1702(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")

	svc, _, artifact, incremental := gatedService(t)
	svc.Config.IncrementalEngine = config.IncrementalEngine{}
	svc.Repositories = nil

	rows := cycleRows(svc.RunCycle(context.Background()))

	gated, ok := rows[incremental.ID]
	if !ok {
		t.Fatalf("the incremental set has no row in the cycle report: %+v", rows)
	}
	if errors.Is(gated.Err, config.ErrIncrementalEngineDisabled) {
		t.Fatalf("a configuration that never mentions incremental_engine still gates the incremental set: %v", gated.Err)
	}
	if gated.Snapshot == nil {
		t.Fatal("the incremental set was neither gated nor dispatched to the incremental pipeline")
	}
	if ran := rows[artifact.ID]; ran.Err != nil {
		t.Errorf("the artifact set beside it failed: %v", ran.Err)
	}
}

func TestRunCycle_TheVariableTurnsTheEngineOffWithNoGateInTheFile_1702(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "0")

	svc, _, artifact, incremental := gatedService(t)
	svc.Config.IncrementalEngine = config.IncrementalEngine{}

	rows := cycleRows(svc.RunCycle(context.Background()))

	if gated := rows[incremental.ID]; !errors.Is(gated.Err, config.ErrIncrementalEngineDisabled) {
		t.Errorf("%s=0 with no gate in the file did not refuse the incremental set: %v", config.IncrementalEngineEnvVar, gated.Err)
	}
	if ran := rows[artifact.ID]; ran.Err != nil {
		t.Errorf("the artifact set beside a gated one failed: %v", ran.Err)
	}
}
