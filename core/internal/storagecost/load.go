package storagecost

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
)

//go:embed prices.json
var shipped []byte

type File struct {
	Schema      int     `json:"schema"`
	CollectedOn string  `json:"collected_on"`
	Entries     []Price `json:"entries"`
}

func Parse(r io.Reader) (File, error) {
	var f File
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return File{}, fmt.Errorf("storagecost: reading the price file: %w", err)
	}
	if f.Schema != 1 {
		return File{}, fmt.Errorf("storagecost: price file schema %d is not one this build reads (it reads 1)", f.Schema)
	}
	if f.CollectedOn == "" {
		return File{}, fmt.Errorf("storagecost: the price file has no collected_on date")
	}
	seen := map[string]bool{}
	for i := range f.Entries {
		p := &f.Entries[i]
		if p.ID == "" || p.Currency == "" {
			return File{}, fmt.Errorf("storagecost: price file entry %d has no id or no currency", i)
		}
		if p.GBDefinition != "GB" && p.GBDefinition != "GiB" {
			return File{}, fmt.Errorf("storagecost: %s: gb_definition must be GB or GiB, not %q", p.ID, p.GBDefinition)
		}
		if err := checkTiers(p.ID, "storage_per_gb_month", p.Storage); err != nil {
			return File{}, err
		}
		if err := checkTiers(p.ID, "egress_per_gb", p.Egress); err != nil {
			return File{}, err
		}
		if p.MonthlyMinimum != nil && p.MonthlyMinimumKind != "floor" && p.MonthlyMinimumKind != "base" {
			return File{}, fmt.Errorf("storagecost: %s: a monthly_minimum needs monthly_minimum_kind floor or base", p.ID)
		}
		key := p.ID + "@" + p.ValidFrom
		if seen[key] {
			return File{}, fmt.Errorf("storagecost: %s appears twice with the same valid_from", p.ID)
		}
		seen[key] = true
		p.CollectedOn = f.CollectedOn
	}
	return f, nil
}

func checkTiers(id, name string, tiers []Tier) error {
	var last int64
	for i, t := range tiers {
		if t.UpToGB == nil {
			if i != len(tiers)-1 {
				return fmt.Errorf("storagecost: %s: %s has an open tier before the last one", id, name)
			}
			continue
		}
		if *t.UpToGB <= last {
			return fmt.Errorf("storagecost: %s: %s tiers must rise", id, name)
		}
		last = *t.UpToGB
	}
	return nil
}

func Shipped() (File, error) { return Parse(bytes.NewReader(shipped)) }

func Open(path string) (File, error) {
	if path == "" {
		return Shipped()
	}
	f, err := os.Open(path)
	if err != nil {
		return File{}, fmt.Errorf("storagecost: opening the price file: %w", err)
	}
	defer f.Close()
	return Parse(f)
}
