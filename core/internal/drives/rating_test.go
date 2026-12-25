package drives

import (
	"strings"
	"testing"
)

func f(v float64) *float64 { return &v }

func TestEmbeddedTableIsSourcedAndCompiles(t *testing.T) {
	table, err := EmbeddedTable()
	if err != nil {
		t.Fatal(err)
	}
	if table.CollectedOn == "" || len(table.Entries) < 400 {
		t.Fatalf("collected_on %q, %d entries", table.CollectedOn, len(table.Entries))
	}
	for _, e := range table.Entries {
		if !strings.HasPrefix(e.SourceURL, "https://") {
			t.Fatalf("%s %s %dGB has no source link: %q", e.Brand, e.Series, e.CapacityGB, e.SourceURL)
		}
		if len(e.ModelPatterns) == 0 || (e.TBWTB == nil && e.WorkloadTBPerYear == nil) {
			t.Fatalf("%s %s: an entry the compact file should have left out", e.Brand, e.Series)
		}
	}
}

func TestTableMatchesTheModelStringSmartctlPrints(t *testing.T) {
	table, err := EmbeddedTable()
	if err != nil {
		t.Fatal(err)
	}
	e, ok := table.Match("KINGSTON SA2000M8250G", 250059350016)
	if !ok || e.TBWTB == nil || *e.TBWTB != 150 {
		t.Fatalf("%+v %v", e, ok)
	}
	if _, ok := table.Match("NO SUCH DRIVE 9000", 1e12); ok {
		t.Fatal("an unknown model must not match")
	}
}

func TestTablePrefersTheNearestCapacityThenTheBetterSource(t *testing.T) {
	table, err := LoadTable([]byte(`{"collected_on":"2026-01-01","entries":[
		{"brand":"B","series":"S","kind":"nvme","capacity_gb":500,"model_patterns":["^B S"],"tbw_tb":300,"source_url":"https://a","confidence":"high"},
		{"brand":"B","series":"S","kind":"nvme","capacity_gb":1000,"model_patterns":["^B S"],"tbw_tb":600,"source_url":"https://b","confidence":"low"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	e, _ := table.Match("B S 1TB", 1000204886016)
	if *e.TBWTB != 600 {
		t.Fatalf("nearest capacity: %v", *e.TBWTB)
	}
	e, _ = table.Match("B S 500GB", 500107862016)
	if *e.TBWTB != 300 {
		t.Fatalf("nearest capacity: %v", *e.TBWTB)
	}
}

func TestTableReadsTheNegativeLookaheadRE2Lacks(t *testing.T) {
	table, err := EmbeddedTable()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := table.Match("WDC WD_BLACK SN750 250GB", 250059350016); !ok {
		t.Fatal("SN750 250GB is in the table")
	}
	if e, ok := table.Match("WDC WD_BLACK SN750 SE 250GB", 250059350016); ok && e.Series == "WD_BLACK SN750" {
		t.Fatalf("the SE is a different drive: %+v", e)
	}
}

func TestLoadTableRefusesABadPattern(t *testing.T) {
	_, err := LoadTable([]byte(`{"entries":[{"brand":"B","series":"S","model_patterns":["("]}]}`))
	if err == nil {
		t.Fatal("want an error")
	}
}

func TestRatingOrderIsSettingThenTableThenWear(t *testing.T) {
	entry := &TableEntry{TBWTB: f(150), SourceURL: "https://example.test/ds", Confidence: "high"}
	r, ok := ChooseRating(RatingInput{SettingTBW: f(600), Entry: entry, WrittenBytes: 10e12, WearUsedPercent: f(10)})
	if !ok || r.Source != RatingSourceSetting || r.TBWBytes != 600e12 {
		t.Fatalf("%+v", r)
	}
	r, ok = ChooseRating(RatingInput{Entry: entry, WrittenBytes: 10e12, WearUsedPercent: f(10)})
	if !ok || r.Source != RatingSourceTable || r.TBWBytes != 150e12 || r.SourceURL != "https://example.test/ds" {
		t.Fatalf("%+v", r)
	}
	r, ok = ChooseRating(RatingInput{WrittenBytes: 10e12, WearUsedPercent: f(10)})
	if !ok || r.Source != RatingSourceWear || r.TBWBytes != 100e12 {
		t.Fatalf("10%% worn after 10 TB means a rating of 100 TB: %+v", r)
	}
}

func TestWearRatingNeedsMoreThanFivePercent(t *testing.T) {
	for _, pct := range []float64{0, 1, 5} {
		if r, ok := ChooseRating(RatingInput{WrittenBytes: 10e12, WearUsedPercent: f(pct)}); ok {
			t.Fatalf("%v%% must not rate a drive: %+v", pct, r)
		}
	}
	if _, ok := ChooseRating(RatingInput{WrittenBytes: 10e12, WearUsedPercent: f(5.5)}); !ok {
		t.Fatal("5.5% is above the line")
	}
	if _, ok := ChooseRating(RatingInput{WrittenBytes: 0, WearUsedPercent: f(20)}); ok {
		t.Fatal("no writes recorded, no rating to derive")
	}
}

func TestHardDiskEntryCarriesAWorkloadNotAWriteLimit(t *testing.T) {
	r, ok := ChooseRating(RatingInput{Entry: &TableEntry{WorkloadTBPerYear: f(550), SourceURL: "https://example.test/hdd"}})
	if !ok || r.TBWBytes != 0 || r.WorkloadBytesPerYear != 550e12 {
		t.Fatalf("%+v", r)
	}
}
