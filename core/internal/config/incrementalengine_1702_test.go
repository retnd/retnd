package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func gateFixture(t *testing.T, block string) string {
	t.Helper()
	base, err := os.ReadFile("testdata/engine-kopia.yaml")
	if err != nil {
		t.Fatalf("reading the incremental fixture: %v", err)
	}
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, append(base, []byte("\n"+block)...), 0o600); err != nil {
		t.Fatalf("writing the fixture: %v", err)
	}
	return path
}

func TestTheGateResolvesOnWhenTheFileSaysNothing_1702(t *testing.T) {
	off := "incremental_engine:\n  enabled: false\n"
	on := "incremental_engine:\n  enabled: true\n"
	for _, tc := range []struct {
		name  string
		block string
		env   string
		want  bool
	}{
		{"no block", "", "", true},
		{"an empty block", "incremental_engine: {}\n", "", true},
		{"enabled: true", on, "", true},
		{"enabled: false", off, "", false},
		{"no block and the variable off", "", "0", false},
		{"no block and the variable on", "", "1", true},
		{"enabled: false and the variable on", off, "1", true},
		{"enabled: true and the variable off", on, "off", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(IncrementalEngineEnvVar, tc.env)
			cfg, err := LoadAndValidate(gateFixture(t, tc.block))
			if err != nil {
				t.Fatalf("LoadAndValidate: %v", err)
			}
			if got := cfg.IncrementalEngineEnabled(); got != tc.want {
				t.Errorf("block %q with %s=%q resolved to enabled=%v, want %v", tc.block, IncrementalEngineEnvVar, tc.env, got, tc.want)
			}
		})
	}
}

func TestAnExplicitOffSurvivesARewriteOfTheFile_1702(t *testing.T) {
	t.Setenv(IncrementalEngineEnvVar, "")
	cfg, err := LoadAndValidate(gateFixture(t, "incremental_engine:\n  enabled: false\n"))
	if err != nil {
		t.Fatalf("LoadAndValidate: %v", err)
	}
	out, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if !strings.Contains(string(out), "enabled: false") {
		t.Errorf("re-marshalling a file that turned the engine off dropped the line, so the next settings save turns the engine back on:\n%s", out)
	}
}

func TestTheRefusalNamesTheSettingThatTurnedTheEngineOff_1702(t *testing.T) {
	for _, tc := range []struct {
		name  string
		block string
		env   string
		want  string
		not   string
	}{
		{"the file", "incremental_engine:\n  enabled: false\n", "", "incremental_engine.enabled: false", IncrementalEngineEnvVar + "="},
		{"the variable", "", "no", IncrementalEngineEnvVar + "=no", "enabled: false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(IncrementalEngineEnvVar, tc.env)
			cfg, err := LoadAndValidate(gateFixture(t, tc.block))
			if err != nil {
				t.Fatalf("LoadAndValidate: %v", err)
			}
			refusal := cfg.IncrementalEngineRefusal()
			if !errors.Is(refusal, ErrIncrementalEngineDisabled) {
				t.Fatalf("the refusal %v is not the gate's sentinel, so no surface can map it", refusal)
			}
			if msg := refusal.Error(); !strings.Contains(msg, tc.want) || strings.Contains(msg, tc.not) || !strings.Contains(msg, "artifact") {
				t.Errorf("the refusal %q should name %q, not %q, and spare artifact sets", msg, tc.want, tc.not)
			}
		})
	}
	t.Setenv(IncrementalEngineEnvVar, "")
	on, err := LoadAndValidate(gateFixture(t, ""))
	if err != nil {
		t.Fatalf("LoadAndValidate: %v", err)
	}
	if err := on.IncrementalEngineRefusal(); err != nil {
		t.Errorf("an open gate refused: %v", err)
	}
}
