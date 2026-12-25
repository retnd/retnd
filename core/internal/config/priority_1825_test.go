package config

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func prioritiesOf(t *testing.T, build func(c *Config)) (global string, set string, err error) {
	t.Helper()
	c := validConfig()
	build(&c)
	err = c.Validate()
	return c.Assurance.Priority, c.Sources[0].BackupSets[0].Assurance.Priority, err
}

func TestIssue1825_PriorityDefaultsToDriveLifeWhenNothingIsWritten(t *testing.T) {
	global, set, err := prioritiesOf(t, func(c *Config) {})
	if err != nil {
		t.Fatal(err)
	}
	if global != PriorityDriveLife || set != PriorityDriveLife {
		t.Errorf("priority = %q / %q, want %q for an install that wrote nothing", global, set, PriorityDriveLife)
	}
}

func TestIssue1825_AnExistingConfigWithAnAssuranceBlockButNoPriorityStaysOnDriveLife(t *testing.T) {
	var c Config
	body := "assurance:\n  scrub:\n    cadence: 48h\n"
	if err := yaml.Unmarshal([]byte(body), &c); err != nil {
		t.Fatal(err)
	}
	if c.AssuranceBlock == nil || c.AssuranceBlock.Priority != "" {
		t.Fatalf("block = %+v, want priority unset", c.AssuranceBlock)
	}
	global, _, err := prioritiesOf(t, func(c *Config) {
		c.AssuranceBlock = &AssuranceBlock{Scrub: AssuranceScrub{Cadence: Duration(48 * 3600e9)}}
	})
	if err != nil || global != PriorityDriveLife {
		t.Errorf("global = %q (%v), want drive_life", global, err)
	}
}

func TestIssue1825_TheGlobalChoiceReachesASetThatInherits(t *testing.T) {
	global, set, err := prioritiesOf(t, func(c *Config) {
		c.AssuranceBlock = &AssuranceBlock{Priority: PriorityIntegrity}
	})
	if err != nil {
		t.Fatal(err)
	}
	if global != PriorityIntegrity || set != PriorityIntegrity {
		t.Errorf("priority = %q / %q, want integrity for both", global, set)
	}
}

func TestIssue1825_ASetsOwnChoiceBeatsTheGlobalOneInBothDirections(t *testing.T) {
	_, set, err := prioritiesOf(t, func(c *Config) {
		c.AssuranceBlock = &AssuranceBlock{Priority: PriorityDriveLife}
		c.Sources[0].BackupSets[0].AssuranceConfig = &AssuranceOverride{Priority: PriorityIntegrity}
	})
	if err != nil || set != PriorityIntegrity {
		t.Errorf("set = %q (%v), want its own integrity over the global drive_life", set, err)
	}
	global, set, err := prioritiesOf(t, func(c *Config) {
		c.AssuranceBlock = &AssuranceBlock{Priority: PriorityIntegrity}
		c.Sources[0].BackupSets[0].AssuranceConfig = &AssuranceOverride{Priority: PriorityDriveLife}
	})
	if err != nil || global != PriorityIntegrity || set != PriorityDriveLife {
		t.Errorf("global = %q set = %q (%v), want integrity / drive_life", global, set, err)
	}
}

func TestIssue1825_AChangeCountsOnTheNextResolveWithoutReloadingTheFile(t *testing.T) {
	c := validConfig()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := c.Sources[0].BackupSets[0].Assurance.Priority; got != PriorityDriveLife {
		t.Fatalf("before = %q", got)
	}
	c.AssuranceBlock = &AssuranceBlock{Priority: PriorityIntegrity}
	if err := c.ResolveAssurance(); err != nil {
		t.Fatal(err)
	}
	if got := c.Sources[0].BackupSets[0].Assurance.Priority; got != PriorityIntegrity {
		t.Errorf("after the global changed the set resolves %q, want integrity", got)
	}
}

func TestIssue1825_AnUnknownPriorityIsRefusedNamingTheKeyAndTheChoices(t *testing.T) {
	_, _, err := prioritiesOf(t, func(c *Config) { c.AssuranceBlock = &AssuranceBlock{Priority: "paranoid"} })
	if err == nil || !strings.Contains(err.Error(), "assurance.priority") || !strings.Contains(err.Error(), PriorityIntegrity) || !strings.Contains(err.Error(), PriorityDriveLife) {
		t.Errorf("global err = %v", err)
	}
	_, _, err = prioritiesOf(t, func(c *Config) {
		c.Sources[0].BackupSets[0].AssuranceConfig = &AssuranceOverride{Priority: "paranoid"}
	})
	if err == nil || !strings.Contains(err.Error(), ".assurance.priority") {
		t.Errorf("set err = %v", err)
	}
}

func TestIssue1825_APriorityAloneIsAValidSetOverrideAndIsOnlyWrittenWhenSet(t *testing.T) {
	_, set, err := prioritiesOf(t, func(c *Config) {
		c.Sources[0].BackupSets[0].AssuranceConfig = &AssuranceOverride{Priority: PriorityIntegrity}
	})
	if err != nil || set != PriorityIntegrity {
		t.Fatalf("set = %q (%v)", set, err)
	}
	c := validConfig()
	c.AssuranceBlock = &AssuranceBlock{Scrub: AssuranceScrub{Strategy: ScrubStrategyContent}}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	out, err := yaml.Marshal(&c)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "priority") {
		t.Errorf("an operator who never chose a priority has the key written for them:\n%s", out)
	}
}
