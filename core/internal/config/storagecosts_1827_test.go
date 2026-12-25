package config

import (
	"math/big"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func floatp(f float64) *float64 { return &f }

func TestStorageCostsAbsentResolvesToDefaultsAndIsNeverWritten_1827(t *testing.T) {
	c := mediumsConfig()
	mustValidate(t, &c)
	got := c.StorageCostsResolved()
	if got.Currency != "USD" || len(got.Compare) != 3 || got.PowerPricePerKWh != nil || got.PriceFile != "" {
		t.Fatalf("resolved: %+v", got)
	}
	out, err := yaml.Marshal(&c)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "storage_costs") {
		t.Fatalf("a key the operator never wrote must not reach their file, an older build refuses it:\n%s", out)
	}
}

func TestStorageCostsWritesOnlyWhatTheOperatorSet_1827(t *testing.T) {
	c := mediumsConfig()
	c.StorageCosts = &StorageCosts{PowerPricePerKWh: floatp(0.15), Compare: []string{"backblaze/b2"}}
	mustValidate(t, &c)
	out, err := yaml.Marshal(&c)
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	for _, want := range []string{"storage_costs:", "power_price_per_kwh: 0.15", "- backblaze/b2"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in:\n%s", want, text)
		}
	}
	for _, not := range []string{"host_share_per_month", "price_file", "currency:"} {
		if strings.Contains(text, not) {
			t.Fatalf("%q was never set and must not be written:\n%s", not, text)
		}
	}
	got := c.StorageCostsResolved()
	if got.PowerPricePerKWh.Cmp(big.NewRat(3, 20)) != 0 {
		t.Fatalf("0.15 must be exactly 3/20, got %s", got.PowerPricePerKWh)
	}
	if len(got.Compare) != 1 || got.Compare[0] != "backblaze/b2" {
		t.Fatalf("compare: %v", got.Compare)
	}
}

func TestStorageCostsRefusesAnUnknownKey_1827(t *testing.T) {
	var c Config
	dec := yaml.NewDecoder(strings.NewReader("storage_costs:\n  power_price: 0.1\n"))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err == nil {
		t.Fatal("an unknown key under storage_costs was accepted")
	}
}

func TestStorageCostsRefusesValuesThatCannotBeRight_1827(t *testing.T) {
	cases := map[string]StorageCosts{
		"negative power":    {PowerPricePerKWh: floatp(-0.1)},
		"negative share":    {HostSharePerMonth: floatp(-1)},
		"currency":          {Currency: "dollars"},
		"duplicate compare": {Compare: []string{"a/b", "a/b"}},
		"empty compare":     {Compare: []string{""}},
	}
	for name, block := range cases {
		c := mediumsConfig()
		block := block
		c.StorageCosts = &block
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "storage_costs") {
			t.Fatalf("%s: got %v", name, err)
		}
	}
}
