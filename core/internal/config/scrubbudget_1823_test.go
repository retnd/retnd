package config

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func byteSize(n int64) *ByteSize {
	b := ByteSize(n)
	return &b
}

func TestScrub_ReadBudgetParsesSizesAndKeepsAbsentApartFromZero(t *testing.T) {
	cases := map[string]int64{"100GB": 100_000_000_000, "1.5GiB": 3 << 29, "64MiB": 64 << 20, "2048": 2048, "0": 0}
	for text, want := range cases {
		var s AssuranceScrub
		if err := yaml.Unmarshal([]byte("read_budget_per_day: "+text+"\n"), &s); err != nil {
			t.Errorf("%s: %v", text, err)
			continue
		}
		if s.ReadBudgetPerDay == nil || s.ReadBudgetPerDay.Bytes() != want {
			t.Errorf("%s parsed as %v, want %d", text, s.ReadBudgetPerDay, want)
		}
	}
	var absent AssuranceScrub
	if err := yaml.Unmarshal([]byte("cadence: 168h\n"), &absent); err != nil || absent.ReadBudgetPerDay != nil {
		t.Errorf("an absent key parsed as %v, %v; want nil so the default applies", absent.ReadBudgetPerDay, err)
	}
	for _, bad := range []string{"-1GB", "lots", "12XB", "1e3"} {
		var s AssuranceScrub
		if err := yaml.Unmarshal([]byte("read_budget_per_day: "+bad+"\n"), &s); err == nil {
			t.Errorf("%q was accepted", bad)
		}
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
	c.AssuranceBlock = &AssuranceBlock{Scrub: AssuranceScrub{ReadBudgetPerDay: byteSize(5 << 30)}}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if !c.Assurance.ReadBudgetPerDayWritten || c.Assurance.ReadBudgetPerDay != 5<<30 {
		t.Errorf("resolved = %d written=%v", c.Assurance.ReadBudgetPerDay, c.Assurance.ReadBudgetPerDayWritten)
	}

	c = validConfig()
	c.AssuranceBlock = &AssuranceBlock{Scrub: AssuranceScrub{ReadBudgetPerDay: byteSize(0)}}
	if err := c.Validate(); err != nil || !c.Assurance.ReadBudgetPerDayWritten || c.Assurance.ReadBudgetPerDay != 0 {
		t.Errorf("an explicit 0 must resolve as written and zero: %v %+v", err, c.Assurance)
	}

	c = validConfig()
	c.Sources[0].BackupSets[0].AssuranceConfig = &AssuranceOverride{Scrub: AssuranceScrub{ReadBudgetPerDay: byteSize(1 << 30)}}
	err := c.Validate()
	if err == nil || !strings.Contains(err.Error(), "read_budget_per_day") {
		t.Errorf("a per-set budget was accepted: %v; the budget is shared by every set", err)
	}
}
