package config

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func int64p(n int64) *int64 { return &n }

func TestScrub_ReadBudgetIsIntegerBytesAndAbsentIsNotZero(t *testing.T) {
	var s AssuranceScrub
	if err := yaml.Unmarshal([]byte("read_budget_per_day: 107374182400\n"), &s); err != nil || s.ReadBudgetPerDay == nil || *s.ReadBudgetPerDay != 100<<30 {
		t.Errorf("parsed %v, %v", s.ReadBudgetPerDay, err)
	}
	var zero AssuranceScrub
	if err := yaml.Unmarshal([]byte("read_budget_per_day: 0\n"), &zero); err != nil || zero.ReadBudgetPerDay == nil || *zero.ReadBudgetPerDay != 0 {
		t.Errorf("an explicit 0 parsed as %v, %v", zero.ReadBudgetPerDay, err)
	}
	var absent AssuranceScrub
	if err := yaml.Unmarshal([]byte("cadence: 168h\n"), &absent); err != nil || absent.ReadBudgetPerDay != nil {
		t.Errorf("an absent key parsed as %v, %v; want nil so the default applies", absent.ReadBudgetPerDay, err)
	}
	var text AssuranceScrub
	if err := yaml.Unmarshal([]byte("read_budget_per_day: 40MB\n"), &text); err == nil {
		t.Error("a size string was accepted; sizes are integer bytes")
	}
}

func TestScrub_ReadBudgetResolvesGloballyAndIsRefusedPerSet(t *testing.T) {
	c := validConfig()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if c.Assurance.ReadBudgetPerDayWritten {
		t.Error("a config that wrote nothing resolves as if it had written a budget")
	}

	c = validConfig()
	c.AssuranceBlock = &AssuranceBlock{Scrub: AssuranceScrub{ReadBudgetPerDay: int64p(5 << 30)}}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if !c.Assurance.ReadBudgetPerDayWritten || c.Assurance.ReadBudgetPerDay != 5<<30 {
		t.Errorf("resolved = %d written=%v", c.Assurance.ReadBudgetPerDay, c.Assurance.ReadBudgetPerDayWritten)
	}

	c = validConfig()
	c.AssuranceBlock = &AssuranceBlock{Scrub: AssuranceScrub{ReadBudgetPerDay: int64p(0)}}
	if err := c.Validate(); err != nil || !c.Assurance.ReadBudgetPerDayWritten || c.Assurance.ReadBudgetPerDay != 0 {
		t.Errorf("an explicit 0 must resolve as written and zero: %v %+v", err, c.Assurance)
	}

	c = validConfig()
	c.AssuranceBlock = &AssuranceBlock{Scrub: AssuranceScrub{ReadBudgetPerDay: int64p(-1)}}
	if err := c.Validate(); err == nil {
		t.Error("a negative budget was accepted")
	}

	c = validConfig()
	c.Sources[0].BackupSets[0].AssuranceConfig = &AssuranceOverride{Scrub: AssuranceScrub{ReadBudgetPerDay: int64p(1 << 30)}}
	err := c.Validate()
	if err == nil || !strings.Contains(err.Error(), "read_budget_per_day") {
		t.Errorf("a per-set budget was accepted: %v; the budget is shared by every set", err)
	}
}
