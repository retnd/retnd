package service

import (
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/storagecost"
)

func TestMicroTextIsExactAndKeepsTwoDecimals_1827(t *testing.T) {
	for micro, want := range map[int64]string{21_510_419: "21.510419", 7_990_000: "7.99", 0: "0.00", 500: "0.0005", 1_000_000: "1.00", 6_880_500: "6.8805"} {
		if got := microText(micro); got != want {
			t.Fatalf("%d micro: got %s, want %s", micro, got, want)
		}
	}
}

func TestStorageCostsResponseCarriesTheWorkedExampleAndKeepsNullsNull_1827(t *testing.T) {
	file, err := storagecost.Shipped()
	if err != nil {
		t.Fatal(err)
	}
	resolved := config.ResolvedStorageCosts{
		Currency: "USD",
		Compare:  []string{"aws/standard/us-east-1", "backblaze/b2", "cloudflare/r2", "scaleway/standard-multi-az/fr-par", "nobody/none"},
	}
	usage := storagecost.Usage{StoredBytes: 1_000_000_000_000, PutOps: 10_000, GetOps: 100_000, EgressBytes: 100_000_000_000, RestoreBytes: 1_000_000_000_000, RestoreObjects: 1_000_000}
	got := storageCostsResponse("src/set", resolved, file, "", usage, nil, time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC))

	if got.Set == nil || *got.Set != "src/set" || got.PriceFile.CollectedOn != "2026-12-24" || got.PriceFile.Source != "shipped" || got.PriceFile.Problem != nil {
		t.Fatalf("header: %+v", got)
	}
	if len(got.Columns) != 5 {
		t.Fatalf("columns: %d", len(got.Columns))
	}
	monthly := func(i int) (string, string) {
		c := got.Columns[i].Cells.MonthlyForSet
		v, r := "<null>", ""
		if c.Value != nil {
			v = *c.Value
		}
		if c.Reason != nil {
			r = *c.Reason
		}
		return v, r
	}
	if v, _ := monthly(0); v != "21.510419" {
		t.Fatalf("aws: %s", v)
	}
	if v, _ := monthly(1); v != "6.8805" {
		t.Fatalf("b2: %s", v)
	}
	if v, _ := monthly(2); v != "14.85" {
		t.Fatalf("r2: %s", v)
	}
	if v, r := monthly(3); v != "<null>" || r == "" {
		t.Fatalf("scaleway has no storage price in the file, so it is null with a reason: %s %q", v, r)
	}
	if got.Columns[3].Cells.MonthlyForSet.AtLeast == nil {
		t.Fatalf("a total with missing parts says what it is at least")
	}
	if v, r := monthly(4); v != "<null>" || r == "" {
		t.Fatalf("an id with no price: %s %q", v, r)
	}
	for _, c := range got.Columns {
		if c.Currency == "" && c.Kind == "provider" && c.Label != c.ID {
			t.Fatalf("every column keeps its currency: %+v", c)
		}
	}
	if got.Columns[0].Cells.FullRestore.Value == nil {
		t.Fatalf("aws restore: %+v", got.Columns[0].Cells.FullRestore)
	}
}

func TestStorageCostsFallsBackToTheShippedFileAndSaysWhy_1827(t *testing.T) {
	file, problem := openPriceFile("/nonexistent/prices.json")
	if problem == "" || len(file.Entries) == 0 {
		t.Fatalf("want the shipped file and a problem, got %d entries and %q", len(file.Entries), problem)
	}
	got := storageCostsResponse("", config.ResolvedStorageCosts{Currency: "USD", PriceFile: "/nonexistent/prices.json"}, file, problem, storagecost.Usage{}, nil, time.Now())
	if got.PriceFile.Source != "shipped" || got.PriceFile.Problem == nil || got.Set != nil {
		t.Fatalf("%+v", got)
	}
}

func TestArtifactUsageCountsWhatIsStoredAndWhatArrivedThisMonth_1827(t *testing.T) {
	now := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	got := artifactUsage([]Artifact{
		{SizeBytes: 100, State: "COMPLETE", DiscoveredAt: now.AddDate(0, 0, -2)},
		{SizeBytes: 300, State: "COMPLETE", DiscoveredAt: now.AddDate(0, 0, -45)},
		{SizeBytes: 900, State: "RETIRED", DiscoveredAt: now.AddDate(0, 0, -1)},
		{SizeBytes: 0, State: "COMPLETE", DiscoveredAt: now},
	}, now)
	if got.StoredBytes != 400 || got.Objects != 2 || got.WrittenBytes != 100 || got.PutOps != 1 || got.RestoreBytes != 400 || got.RestoreObjects != 2 {
		t.Fatalf("%+v", got)
	}
}

func TestRedundancyOfASaysNotStatedForTheProviderAndNothingGuessedForTheDrive_1827(t *testing.T) {
	yes := true
	provider := redundancyOf(storagecost.Row{Kind: "provider", Redundancy: &storagecost.Redundancy{Scheme: "three zones", PlacesAtLeast: &yes, PlacesKind: "zone", SourceURL: "https://example.org"}})
	if provider.CopiesReason == nil || *provider.CopiesReason != "not stated by the provider" || provider.PlacesAtLeast == nil || !*provider.PlacesAtLeast || provider.DesignedDurability != nil {
		t.Fatalf("provider: %+v", provider)
	}
	two := 2
	drive := redundancyOf(storagecost.Row{Kind: "drive", Copies: &two})
	if drive.CopiesReason != nil || drive.Scheme == nil {
		t.Fatalf("drive: %+v", drive)
	}
}
