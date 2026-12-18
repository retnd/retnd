package app

import (
	"context"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/internal/config"
)

func TestTheRefusalNamesOnlyTheSettingThatTurnedTheEngineOff_1702(t *testing.T) {
	for _, tc := range []struct {
		name    string
		file    *bool
		env     string
		names   string
		notName string
	}{
		{"the file", new(false), "", "incremental_engine.enabled: false", config.IncrementalEngineEnvVar + "=0"},
		{"the variable", nil, "0", config.IncrementalEngineEnvVar + "=0", "incremental_engine.enabled: false"},
		{"the variable over a file that turned it on", new(true), "off", config.IncrementalEngineEnvVar + "=off", "incremental_engine.enabled: false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(config.IncrementalEngineEnvVar, tc.env)
			svc, _, _, incremental := gatedService(t)
			svc.Config.IncrementalEngine.Enabled = tc.file

			rows := cycleRows(svc.RunCycle(context.Background()))
			err := rows[incremental.ID].Err
			if err == nil {
				t.Fatal("the incremental set was not refused")
			}
			if !strings.Contains(err.Error(), tc.names) {
				t.Errorf("the refusal does not name %q, the setting that turned the engine off: %v", tc.names, err)
			}
			if strings.Contains(err.Error(), tc.notName) {
				t.Errorf("the refusal names %q, which did not turn the engine off here: %v", tc.notName, err)
			}
		})
	}
}
