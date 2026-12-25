package config

import (
	"math/big"
	"regexp"
	"strconv"
)

type StorageCosts struct {
	PowerPricePerKWh  *float64 `yaml:"power_price_per_kwh,omitempty"`
	Currency          string   `yaml:"currency,omitempty"`
	HostSharePerMonth *float64 `yaml:"host_share_per_month,omitempty"`
	Compare           []string `yaml:"compare,omitempty"`
	PriceFile         string   `yaml:"price_file,omitempty"`
}

type ResolvedStorageCosts struct {
	PowerPricePerKWh  *big.Rat
	Currency          string
	HostSharePerMonth *big.Rat
	Compare           []string
	PriceFile         string
}

var defaultStorageCostsCompare = []string{"aws/standard/us-east-1", "backblaze/b2", "cloudflare/r2"}

var currencyCode = regexp.MustCompile(`^[A-Z]{3}$`)

func decimalOf(f *float64) *big.Rat {
	if f == nil {
		return nil
	}
	r, _ := new(big.Rat).SetString(strconv.FormatFloat(*f, 'f', -1, 64))
	return r
}

func (c *Config) StorageCostsResolved() ResolvedStorageCosts {
	out := ResolvedStorageCosts{Currency: "USD", Compare: defaultStorageCostsCompare}
	if c.StorageCosts == nil {
		return out
	}
	s := c.StorageCosts
	out.PowerPricePerKWh = decimalOf(s.PowerPricePerKWh)
	out.HostSharePerMonth = decimalOf(s.HostSharePerMonth)
	out.PriceFile = s.PriceFile
	if s.Currency != "" {
		out.Currency = s.Currency
	}
	if len(s.Compare) > 0 {
		out.Compare = s.Compare
	}
	return out
}

func (v *validator) validateStorageCosts(s *StorageCosts) {
	if s == nil {
		return
	}
	if s.PowerPricePerKWh != nil && *s.PowerPricePerKWh < 0 {
		v.addf("storage_costs.power_price_per_kwh: %v is negative", *s.PowerPricePerKWh)
	}
	if s.HostSharePerMonth != nil && *s.HostSharePerMonth < 0 {
		v.addf("storage_costs.host_share_per_month: %v is negative", *s.HostSharePerMonth)
	}
	if s.Currency != "" && !currencyCode.MatchString(s.Currency) {
		v.addf("storage_costs.currency: %q is not a three letter code such as USD or EUR", s.Currency)
	}
	seen := map[string]bool{}
	for i, id := range s.Compare {
		if id == "" {
			v.addf("storage_costs.compare[%d]: is empty", i)
		}
		if seen[id] {
			v.addf("storage_costs.compare[%d]: %q is listed twice", i, id)
		}
		seen[id] = true
	}
}
