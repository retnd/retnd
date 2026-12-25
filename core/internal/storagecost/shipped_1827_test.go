package storagecost

import (
	"strings"
	"testing"
	"time"
)

func TestShippedFileMatchesTheCollectedWorkedExample_1827(t *testing.T) {
	file, err := Shipped()
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Entries) != 94 || file.CollectedOn != "2026-12-24" {
		t.Fatalf("got %d entries collected on %s", len(file.Entries), file.CollectedOn)
	}
	usage := Usage{StoredBytes: 1_000_000_000_000, PutOps: 10_000, GetOps: 100_000, EgressBytes: 100_000_000_000}
	today := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		id    string
		cents int64
	}{
		{"aws/standard/us-east-1", 2151},
		{"azure/hot-lrs/eastus", 1946},
		{"google/standard/us-central1", 1857},
		{"backblaze/b2", 688},
		{"cloudflare/r2", 1485},
		{"wasabi/pay-as-you-go/north-america", 799},
	}
	for _, c := range cases {
		p, ok := Select(file.Entries, c.id, today)
		if !ok {
			t.Fatalf("%s is not in the shipped file", c.id)
		}
		row := Provider(p, usage)
		if row.Month.Amount == nil || row.Month.Amount.Cents != c.cents {
			t.Fatalf("%s: got %+v, want %d cents", c.id, row.Month, c.cents)
		}
	}
}

func TestShippedCloudflareChangesOnTheFirstOfJanuary2027_1827(t *testing.T) {
	file, err := Shipped()
	if err != nil {
		t.Fatal(err)
	}
	usage := Usage{StoredBytes: 1_000_000_000_000, PutOps: 10_000, GetOps: 100_000, EgressBytes: 100_000_000_000}
	for date, cents := range map[time.Time]int64{
		time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC): 1485,
		time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC):   1832,
	} {
		p, ok := Select(file.Entries, "cloudflare/r2", date)
		if !ok {
			t.Fatalf("no cloudflare/r2 on %s", date)
		}
		if got := Provider(p, usage).Month; got.Amount == nil || got.Amount.Cents != cents {
			t.Fatalf("%s: got %+v, want %d cents", date.Format("2006-01-02"), got, cents)
		}
	}
}

func TestShippedHandlesBinaryAndDecimalGigabytes_1827(t *testing.T) {
	file, err := Shipped()
	if err != nil {
		t.Fatal(err)
	}
	units := map[string]string{}
	for _, p := range file.Entries {
		units[p.ID] = p.GBDefinition
	}
	if units["aws/standard/us-east-1"] != "GiB" || units["backblaze/b2"] != "GB" || units["cloudflare/r2"] != "GB" {
		t.Fatalf("units: %v", units)
	}
}

func TestParseRefusesWhatItCannotPrice_1827(t *testing.T) {
	cases := map[string]string{
		"schema":        `{"schema":2,"collected_on":"2026-12-24","entries":[]}`,
		"date":          `{"schema":1,"entries":[]}`,
		"unknown key":   `{"schema":1,"collected_on":"2026-12-24","entries":[],"extra":1}`,
		"no unit":       `{"schema":1,"collected_on":"2026-12-24","entries":[{"id":"a/b","currency":"USD"}]}`,
		"falling tiers": `{"schema":1,"collected_on":"2026-12-24","entries":[{"id":"a/b","currency":"USD","gb_definition":"GB","storage_per_gb_month":[{"up_to_gb":10,"price":"0"},{"up_to_gb":5,"price":"1"}]}]}`,
		"minimum kind":  `{"schema":1,"collected_on":"2026-12-24","entries":[{"id":"a/b","currency":"USD","gb_definition":"GB","monthly_minimum":"5"}]}`,
	}
	for name, doc := range cases {
		if _, err := Parse(strings.NewReader(doc)); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
}

func TestShippedFileHasTheDefaultComparedIds_1827(t *testing.T) {
	file, err := Shipped()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"aws/standard/us-east-1", "backblaze/b2", "cloudflare/r2"} {
		if _, ok := Select(file.Entries, id, time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)); !ok {
			t.Fatalf("the ids in the config example must exist: %s", id)
		}
	}
}

func TestShippedRedundancyIsQuotedAndNumbersAreOnlyWhereTheTextStatesThem_1827(t *testing.T) {
	file, err := Shipped()
	if err != nil {
		t.Fatal(err)
	}
	places := 0
	for _, e := range file.Entries {
		if e.Redundancy == nil || e.Redundancy.SourceURL == "" {
			t.Fatalf("%s carries no redundancy record", e.ID)
		}
		if (e.Redundancy.Scheme != "" || e.Places != nil) && e.Redundancy.Quote == "" {
			t.Fatalf("%s states a scheme or places without quoting where", e.ID)
		}
		if e.Copies != nil {
			t.Fatalf("%s: no provider states a number of copies", e.ID)
		}
		if e.Places != nil {
			places++
			if e.Redundancy.PlacesKind == "" || e.Redundancy.PlacesAtLeast == nil {
				t.Fatalf("%s: a number of places without what a place is or whether it is a lower bound", e.ID)
			}
		} else if e.Redundancy.PlacesAtLeast != nil {
			t.Fatalf("%s: places_at_least without places", e.ID)
		}
	}
	if places < 60 {
		t.Fatalf("only %d entries state places", places)
	}
	aws, found := Select(file.Entries, "aws/standard/us-east-1", time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC))
	if !found || aws.Places == nil || *aws.Places != 3 || !*aws.Redundancy.PlacesAtLeast || aws.Redundancy.PlacesKind != "zone" {
		t.Fatalf("AWS Standard is at least 3 zones: %+v", aws)
	}
}
