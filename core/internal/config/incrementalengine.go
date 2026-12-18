package config

import (
	"errors"
	"fmt"
	"strings"

	"github.com/retnd/retnd/core/envcompat"
)

const IncrementalEngineEnvVar = "RETND_INCREMENTAL_ENGINE"

var incrementalEngineEnv = envcompat.Rename{Current: IncrementalEngineEnvVar}

var ErrIncrementalEngineDisabled = errors.New(
	"the incremental (kopia) backup engine is turned off in this deployment: set incremental_engine.enabled: true in config.yaml, or " +
		IncrementalEngineEnvVar + "=1 in the environment, to turn it on; existing artifact backup sets are unaffected")

type incrementalEngineOff struct{ sentence string }

func (e incrementalEngineOff) Error() string { return e.sentence }

func (e incrementalEngineOff) Is(target error) bool { return target == ErrIncrementalEngineDisabled }

func (c *Config) IncrementalEngineRefusal() error {
	enabled, from := c.IncrementalEngineResolution()
	if enabled {
		return nil
	}
	if from == IncrementalEngineFromEnvironment {
		name, raw, _ := envcompat.Which(incrementalEngineEnv)
		return incrementalEngineOff{fmt.Sprintf(
			"the incremental (kopia) backup engine is turned off in this deployment by %s=%s in the environment: unset %s, or set it to 1, to turn it back on; existing artifact backup sets are unaffected",
			name, strings.TrimSpace(raw), name)}
	}
	return incrementalEngineOff{"the incremental (kopia) backup engine is turned off in this deployment by incremental_engine.enabled: false in config.yaml: " +
		"set incremental_engine.enabled: true, or remove the line, to turn it back on; existing artifact backup sets are unaffected"}
}

type IncrementalEngine struct {
	Enabled *bool `yaml:"enabled,omitempty"`
}

type IncrementalEngineSource string

const (
	IncrementalEngineFromEnvironment IncrementalEngineSource = "environment"
	IncrementalEngineFromFile        IncrementalEngineSource = "config_file"
	IncrementalEngineFromDefault     IncrementalEngineSource = "default"
)

func (c *Config) IncrementalEngineEnabled() bool {
	enabled, _ := c.IncrementalEngineResolution()
	return enabled
}

func (c *Config) IncrementalEngineResolution() (bool, IncrementalEngineSource) {
	name, raw, _ := envcompat.Which(incrementalEngineEnv)
	if override, ok, err := parseIncrementalEngineOverride(name, raw); err == nil && ok {
		return override, IncrementalEngineFromEnvironment
	}
	if c.IncrementalEngine.Enabled != nil {
		return *c.IncrementalEngine.Enabled, IncrementalEngineFromFile
	}
	return true, IncrementalEngineFromDefault
}

var incrementalEngineOverrideSpellings = map[string]bool{
	"1": true, "true": true, "yes": true, "on": true,
	"0": false, "false": false, "no": false, "off": false,
}

func parseIncrementalEngineOverride(name, raw string) (enabled, present bool, err error) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return false, false, nil
	}

	value, ok := incrementalEngineOverrideSpellings[trimmed]
	if !ok {
		return false, false, fmt.Errorf(
			"%s=%q is not a value this gate understands: write one of 1, true, yes, on to enable the incremental engine, "+
				"or 0, false, no, off to disable it; unset the variable to let incremental_engine.enabled in config.yaml decide",
			name, raw)
	}

	return value, true, nil
}

func (v *validator) validateIncrementalEngine() {
	name, raw, _ := envcompat.Which(incrementalEngineEnv)
	if _, _, err := parseIncrementalEngineOverride(name, raw); err != nil {
		v.addf("%s", err.Error())
	}
}
