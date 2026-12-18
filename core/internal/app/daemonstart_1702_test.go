package app

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/obs"
)

func TestDaemonStart_SaysWhatTheGateResolvedToAndWhere_1702(t *testing.T) {
	for _, tc := range []struct {
		name    string
		file    *bool
		env     string
		enabled bool
		from    config.IncrementalEngineSource
	}{
		{"nothing said", nil, "", true, config.IncrementalEngineFromDefault},
		{"the file turned it off", new(false), "", false, config.IncrementalEngineFromFile},
		{"the variable turned it on over the file", new(false), "1", true, config.IncrementalEngineFromEnvironment},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(config.IncrementalEngineEnvVar, tc.env)

			var stream bytes.Buffer
			svc, _, _, _ := gatedService(t)
			svc.Config.IncrementalEngine.Enabled = tc.file
			svc.Config.PollInterval = config.Duration(time.Hour)
			svc.Logger = obs.New(&stream, obs.LevelInfo)

			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			if err := svc.Daemon(ctx); err != nil {
				t.Fatalf("Daemon: %v", err)
			}

			starts := 0
			for _, line := range strings.Split(stream.String(), "\n") {
				var event map[string]any
				if json.Unmarshal([]byte(line), &event) != nil || event["event"] != "daemon_start" {
					continue
				}
				starts++
				if event["incremental_engine_enabled"] != tc.enabled || event["incremental_engine_from"] != string(tc.from) {
					t.Errorf("daemon_start says the gate is enabled=%v from %v, want enabled=%v from %s: %s",
						event["incremental_engine_enabled"], event["incremental_engine_from"], tc.enabled, tc.from, line)
				}
			}
			if starts != 1 {
				t.Errorf("the daemon logged daemon_start %d times, want once:\n%s", starts, stream.String())
			}
		})
	}
}
