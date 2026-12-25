package storagecost

import (
	"math/big"
	"testing"
	"time"
)

func rt(s string) *big.Rat {
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		panic(s)
	}
	return r
}

func ip(n int) *int { return &n }

func i64(n int64) *int64 { return &n }

func tier(upTo int64, price string) Tier {
	t := Tier{PerGB: rt(price)}
	if upTo >= 0 {
		t.UpToGB = i64(upTo)
	}
	return t
}

func flat(price string) []Tier { return []Tier{tier(-1, price)} }

func base(def string) Price {
	return Price{
		ID: "test/base", Currency: "USD", GBDefinition: def,
		Storage: flat("0.01"), PutPer1000: rt("0"), GetPer1000: rt("0"), IngressPerGB: rt("0"),
		RetrievalPerGB: map[string]*big.Rat{"standard": rt("0")}, Egress: flat("0"),
		MinStorageDays: ip(0), MinObjectKB: ip(0),
	}
}

func wantMicro(t *testing.T, name string, got Total, micro, cents int64) {
	t.Helper()
	if got.Amount == nil {
		t.Fatalf("%s: total is null (%s)", name, got.Reason)
	}
	if got.Amount.Micro != micro || got.Amount.Cents != cents {
		t.Fatalf("%s: got %d micro, %d cents; want %d micro, %d cents", name, got.Amount.Micro, got.Amount.Cents, micro, cents)
	}
}

func line(t *testing.T, r Row, item string) Line {
	t.Helper()
	for _, l := range r.Lines {
		if l.Item == item {
			return l
		}
	}
	t.Fatalf("no line %q in %+v", item, r.Lines)
	return Line{}
}

func wantLine(t *testing.T, r Row, item string, micro int64) {
	t.Helper()
	l := line(t, r, item)
	if l.Amount == nil || l.Amount.Micro != micro {
		t.Fatalf("line %q: got %+v, want %d micro", item, l, micro)
	}
}

func noLine(t *testing.T, r Row, item string) {
	t.Helper()
	for _, l := range r.Lines {
		if l.Item == item {
			t.Fatalf("line %q must not be there: %+v", item, l)
		}
	}
}

func TestWorkedExamplesOneTerabyteTenThousandPutsHundredThousandGets_1827(t *testing.T) {
	usage := Usage{StoredBytes: 1_000_000_000_000, PutOps: 10_000, GetOps: 100_000, EgressBytes: 100_000_000_000}
	awsEgress := []Tier{tier(100, "0"), tier(10340, "0.09"), tier(51300, "0.085"), tier(153700, "0.07"), tier(-1, "0.05")}
	cases := []struct {
		name         string
		price        Price
		micro, cents int64
	}{
		{"AWS S3 Standard us-east-1", func() Price {
			p := base("GiB")
			p.Storage = []Tier{tier(51200, "0.023"), tier(512000, "0.022"), tier(-1, "0.021")}
			p.PutPer1000, p.GetPer1000, p.Egress = rt("0.005"), rt("0.0004"), awsEgress
			return p
		}(), 21_510_419, 2151},
		{"Azure Hot LRS eastus", func() Price {
			p := base("GiB")
			p.Storage = []Tier{tier(51200, "0.0208"), tier(512000, "0.019968"), tier(-1, "0.019136")}
			p.PutPer1000, p.GetPer1000 = rt("0.005"), rt("0.0004")
			p.Egress = []Tier{tier(100, "0"), tier(10335, "0.087"), tier(-1, "0.083")}
			return p
		}(), 19_461_510, 1946},
		{"Google Standard us-central1", func() Price {
			p := base("GiB")
			p.Storage = flat("0.02")
			p.PutPer1000, p.GetPer1000 = rt("0.005"), rt("0.0004")
			p.FreeStorageGB, p.FreePut, p.FreeGet, p.FreeEgressGB = 5, 5000, 50000, 100
			p.Egress = []Tier{tier(10240, "0.12"), tier(-1, "0.11")}
			return p
		}(), 18_571_451, 1857},
		{"Backblaze B2", func() Price {
			p := base("GB")
			p.Storage = []Tier{tier(10, "0"), tier(-1, "0.00695")}
			p.Egress, p.FreeEgressXStored = flat("0.01"), 3
			return p
		}(), 6_880_500, 688},
		{"Cloudflare R2 Standard", func() Price {
			p := base("GB")
			p.Storage = []Tier{tier(10, "0"), tier(-1, "0.015")}
			p.PutPer1000, p.GetPer1000 = rt("0.0045"), rt("0.00036")
			p.FreePut, p.FreeGet = 1_000_000, 10_000_000
			p.IngressPerGB, p.MinObjectKB = nil, nil
			return p
		}(), 14_850_000, 1485},
		{"Cloudflare R2 Standard from 2027", func() Price {
			p := base("GB")
			p.Storage = []Tier{tier(10, "0"), tier(-1, "0.0185")}
			p.PutPer1000, p.GetPer1000 = rt("0.0045"), rt("0.00036")
			p.FreePut, p.FreeGet = 1_000_000, 10_000_000
			return p
		}(), 18_315_000, 1832},
		{"Wasabi North America", func() Price {
			p := base("GiB")
			p.Storage = flat("0.007802734")
			p.MonthlyMinimum, p.MonthlyMinimumKind = rt("7.99"), "floor"
			return p
		}(), 7_990_000, 799},
	}
	for _, c := range cases {
		row := Provider(c.price, usage)
		wantMicro(t, c.name, row.Month, c.micro, c.cents)
	}
}

func TestStorageTiersAreCumulative_1827(t *testing.T) {
	p := base("GB")
	p.Storage = []Tier{tier(100, "0"), tier(1000, "0.02"), tier(-1, "0.01")}
	wantMicro(t, "tiers", Provider(p, Usage{StoredBytes: 2_500_000_000_000}).Month, 33_000_000, 3300)
	wantMicro(t, "inside the free tier", Provider(p, Usage{StoredBytes: 50_000_000_000}).Month, 0, 0)
}

func TestGiBAndGBStartFromBytes_1827(t *testing.T) {
	usage := Usage{StoredBytes: 1_000_000_000_000}
	wantMicro(t, "GB", Provider(base("GB"), usage).Month, 10_000_000, 1000)
	wantMicro(t, "GiB", Provider(base("GiB"), usage).Month, 9_313_226, 931)
}

func TestSmallObjectMinimumBillsWhatTheProviderBills_1827(t *testing.T) {
	p := base("GiB")
	p.Storage = flat("0.0125")
	p.MinObjectKB = ip(128)
	row := Provider(p, Usage{StoredBytes: 100_000_000_000, Objects: 1_000_000})
	wantMicro(t, "128 KB minimum on 100,000 byte objects", row.Month, 1_525_879, 153)

	big := Provider(p, Usage{StoredBytes: 1_000_000_000_000, Objects: 1_000_000})
	plain := base("GiB")
	plain.Storage = flat("0.0125")
	same := Provider(plain, Usage{StoredBytes: 1_000_000_000_000})
	if big.Month.Amount == nil || same.Month.Amount == nil || big.Month.Amount.Micro != same.Month.Amount.Micro {
		t.Fatalf("objects above the minimum must cost the same: %+v vs %+v", big.Month, same.Month)
	}
}

func TestSmallObjectMinimumWithoutObjectCountIsSaidOutLoud_1827(t *testing.T) {
	p := base("GiB")
	p.MinObjectKB = ip(128)
	row := Provider(p, Usage{StoredBytes: 1_000_000_000_000})
	if row.Month.Amount == nil || len(row.Caveats) == 0 {
		t.Fatalf("want a total with a caveat that the minimum was not applied: %+v", row)
	}
}

func TestEarlyDeletionBillsTheRemainingDays_1827(t *testing.T) {
	p := base("GB")
	p.MinStorageDays = ip(30)
	row := Provider(p, Usage{EarlyDeleteBytes: 100_000_000_000, EarlyDeleteAgeDays: 10})
	wantLine(t, row, "Early deletion", 666_667)
	noOld := Provider(p, Usage{EarlyDeleteBytes: 100_000_000_000, EarlyDeleteAgeDays: 45})
	wantLine(t, noOld, "Early deletion", 0)

	unknown := base("GB")
	unknown.MinStorageDays = nil
	row = Provider(unknown, Usage{EarlyDeleteBytes: 100_000_000_000, EarlyDeleteAgeDays: 10})
	if l := line(t, row, "Early deletion"); l.Amount != nil || l.Reason == "" {
		t.Fatalf("an unknown minimum time is null with a reason, got %+v", l)
	}
}

func TestRetrievalAndEgressTiers_1827(t *testing.T) {
	p := base("GB")
	p.Storage = flat("0")
	p.RetrievalPerGB = map[string]*big.Rat{"standard": rt("0.01")}
	p.Egress = []Tier{tier(100, "0"), tier(-1, "0.09")}
	row := Provider(p, Usage{ReadBytes: 500_000_000_000, EgressBytes: 300_000_000_000})
	wantLine(t, row, "Retrieval", 5_000_000)
	wantLine(t, row, "Egress", 18_000_000)
	wantMicro(t, "retrieval and egress", row.Month, 23_000_000, 2300)
}

func TestFreeEgressAsAMultipleOfStoredData_1827(t *testing.T) {
	p := base("GB")
	p.Storage = flat("0")
	p.Egress, p.FreeEgressXStored = flat("0.01"), 3
	row := Provider(p, Usage{StoredBytes: 1_000_000_000_000, EgressBytes: 4_000_000_000_000})
	wantMicro(t, "4 TB out on 1 TB stored", row.Month, 10_000_000, 1000)
}

func TestMonthlyMinimumFloorAndBase_1827(t *testing.T) {
	floor := base("GB")
	floor.MonthlyMinimum, floor.MonthlyMinimumKind = rt("5"), "floor"
	row := Provider(floor, Usage{StoredBytes: 100_000_000_000})
	wantMicro(t, "floor tops up", row.Month, 5_000_000, 500)
	wantLine(t, row, "Minimum monthly charge", 4_000_000)
	row = Provider(floor, Usage{StoredBytes: 2_000_000_000_000})
	wantMicro(t, "floor leaves a bigger bill alone", row.Month, 20_000_000, 2000)
	noLine(t, row, "Minimum monthly charge")

	basePrice := base("GB")
	basePrice.Storage = []Tier{tier(1000, "0"), tier(-1, "0.01")}
	basePrice.MonthlyMinimum, basePrice.MonthlyMinimumKind = rt("6.49"), "base"
	row = Provider(basePrice, Usage{StoredBytes: 2_000_000_000_000})
	wantMicro(t, "base is added to the part above the included tier", row.Month, 16_490_000, 1649)
}

func TestOneFullRestore_1827(t *testing.T) {
	p := base("GB")
	p.RetrievalPerGB = map[string]*big.Rat{"standard": rt("0.01"), "bulk": rt("0.0025")}
	p.GetPer1000 = rt("0.0004")
	p.Egress = []Tier{tier(100, "0"), tier(-1, "0.09")}
	usage := Usage{StoredBytes: 1_000_000_000_000, RestoreBytes: 1_000_000_000_000, RestoreObjects: 1_000_000, RestoreTier: "standard"}
	row := Provider(p, usage)
	wantMicro(t, "restore", row.Restore, 91_400_000, 9140)
	usage.RestoreTier = "bulk"
	wantMicro(t, "bulk restore", Provider(p, usage).Restore, 83_900_000, 8390)
	usage.RestoreTier = "expedited"
	if r := Provider(p, usage).Restore; r.Amount != nil || r.Reason == "" {
		t.Fatalf("a retrieval tier the provider has no price for is null with a reason: %+v", r)
	}
	usage.RestoreTier, usage.RestoreObjects = "standard", 0
	if r := Provider(p, usage).Restore; r.Amount != nil || r.AtLeast == nil {
		t.Fatalf("restore without an object count cannot price the reads: %+v", r)
	}
}

func TestUnknownPriceIsNullWithAReasonNeverZero_1827(t *testing.T) {
	p := base("GB")
	p.GetPer1000 = nil
	row := Provider(p, Usage{StoredBytes: 1_000_000_000_000, GetOps: 1000})
	if row.Month.Amount != nil {
		t.Fatalf("total must be null, got %+v", row.Month.Amount)
	}
	if row.Month.AtLeast == nil || row.Month.AtLeast.Micro != 10_000_000 || row.Month.Reason == "" {
		t.Fatalf("want a floor of 10.00 and a reason, got %+v", row.Month)
	}
	if l := line(t, row, "Reads (GET)"); l.Amount != nil || l.Reason == "" {
		t.Fatalf("line must be null with a reason: %+v", l)
	}
	idle := Provider(p, Usage{StoredBytes: 1_000_000_000_000})
	if idle.Month.Amount == nil {
		t.Fatalf("an unknown price nobody uses must not null the total: %+v", idle.Month)
	}
}

func TestUnpublishedIngressIsACaveatNotAZero_1827(t *testing.T) {
	p := base("GB")
	p.IngressPerGB = nil
	row := Provider(p, Usage{StoredBytes: 1_000_000_000_000, WrittenBytes: 1_000_000_000_000})
	if row.Month.Amount == nil || len(row.Caveats) == 0 {
		t.Fatalf("want a total and a caveat: %+v", row)
	}
	if len(row.Rates) == 0 {
		t.Fatalf("a provider row lists its unit prices")
	}
}

func TestSelectUsesTheEntryInForceOnTheDate_1827(t *testing.T) {
	old, next := base("GB"), base("GB")
	old.ID, next.ID = "cloudflare/r2", "cloudflare/r2"
	old.Storage, next.Storage = flat("0.015"), flat("0.0185")
	old.ValidUntil, next.ValidFrom = "2027-01-01", "2027-01-01"
	prices := []Price{next, old}
	got, ok := Select(prices, "cloudflare/r2", time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC))
	if !ok || got.Storage[0].PerGB.Cmp(rt("0.015")) != 0 {
		t.Fatalf("before the change: %+v %v", got.Storage, ok)
	}
	got, ok = Select(prices, "cloudflare/r2", time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	if !ok || got.Storage[0].PerGB.Cmp(rt("0.0185")) != 0 {
		t.Fatalf("on the day: %+v %v", got.Storage, ok)
	}
	if _, ok := Select(prices, "nobody/none", time.Now()); ok {
		t.Fatalf("an unknown id must not match")
	}
}

func TestCurrenciesAreNotAddedAndConvertOnlyWithARate_1827(t *testing.T) {
	usd, eur := base("GB"), base("GB")
	eur.Currency = "EUR"
	rows := []Row{Provider(usd, Usage{StoredBytes: 1_000_000_000_000}), Provider(eur, Usage{StoredBytes: 1_000_000_000_000})}
	Convert(rows, Options{ReportCurrency: "USD"})
	if rows[0].Converted != nil || rows[1].Converted != nil {
		t.Fatalf("no rate given, nothing may be converted: %+v %+v", rows[0].Converted, rows[1].Converted)
	}
	if rows[0].Currency != "USD" || rows[1].Currency != "EUR" {
		t.Fatalf("each row keeps its own currency")
	}
	Convert(rows, Options{ReportCurrency: "USD", Rates: map[string]*big.Rat{"EUR": rt("1.1")}})
	if rows[1].Converted == nil || rows[1].Converted.Micro != 11_000_000 {
		t.Fatalf("want 11.00 USD, got %+v", rows[1].Converted)
	}
	if rows[0].Converted != nil {
		t.Fatalf("a row already in the report currency needs no conversion")
	}
}

func ssd() DriveSpec {
	return DriveSpec{
		ID: "ssd", Label: "SSD", Kind: "ssd", Currency: "USD", Count: 1, Copies: 1,
		PricePerDrive: rt("100"), CapacityBytes: 1_000_000_000_000,
		RatedWriteBytes: i64(600_000_000_000_000), LimitMonths: ip(60),
		Watts: rt("5"), PowerPricePerKWh: rt("0.15"), HostSharePerMonth: rt("0"),
	}
}

func hddPool() DriveSpec {
	return DriveSpec{
		ID: "hdd", Label: "HDD mirror", Kind: "hdd", Currency: "USD", Count: 2, Copies: 2,
		PricePerDrive: rt("80"), CapacityBytes: 4_000_000_000_000,
		RatedWorkloadBytesPerYear: i64(550_000_000_000_000), LimitMonths: ip(60),
		Watts: rt("6"), PowerPricePerKWh: rt("0.15"), HostSharePerMonth: rt("3"),
	}
}

const (
	lifeLine = "Drive price over its life (charged to storage)"
	wearLine = "Drive wear (charged to writes)"
)

func TestSSDLimitedByAgeChargesTheStorageOnly_1827(t *testing.T) {
	row := Drive(ssd(), Usage{StoredBytes: 500_000_000_000, WrittenBytes: 100_000_000_000})
	wantMicro(t, "ssd by age", row.Month, 1_107_271, 111)
	wantLine(t, row, lifeLine, 833_333)
	wantLine(t, row, "Power", 273_938)
	noLine(t, row, wearLine)
	if row.LimitedBy != "age" {
		t.Fatalf("limited by %q, want age", row.LimitedBy)
	}
}

func TestSSDLimitedByWearChargesTheWritesOnly_1827(t *testing.T) {
	row := Drive(ssd(), Usage{StoredBytes: 500_000_000_000, WrittenBytes: 20_000_000_000_000})
	wantMicro(t, "ssd by wear", row.Month, 3_607_271, 361)
	wantLine(t, row, wearLine, 3_333_333)
	wantLine(t, row, "Power", 273_938)
	noLine(t, row, lifeLine)
	if row.LimitedBy != "wear" {
		t.Fatalf("limited by %q, want wear", row.LimitedBy)
	}
}

func TestSSDWearIsSharedByWhatEachScopeWrites_1827(t *testing.T) {
	row := Drive(ssd(), Usage{StoredBytes: 500_000_000_000, WrittenBytes: 10_000_000_000_000, DriveWrittenBytes: 20_000_000_000_000})
	wantLine(t, row, wearLine, 1_666_667)
	wantMicro(t, "half of the wear", row.Month, 1_940_604, 194)
}

func TestSSDLifeEstimateShorterThanTheLimitWins_1827(t *testing.T) {
	d := ssd()
	d.LifeEstimateMonths = rt("30")
	row := Drive(d, Usage{StoredBytes: 500_000_000_000, WrittenBytes: 100_000_000_000})
	wantLine(t, row, lifeLine, 1_666_667)
}

func TestSSDRatesPerGBWrittenAndReadsCostNoWear_1827(t *testing.T) {
	row := Drive(ssd(), Usage{StoredBytes: 500_000_000_000, WrittenBytes: 100_000_000_000, MeanOpBytes: 1_000_000})
	rates := map[string]Rate{}
	for _, r := range row.Rates {
		rates[r.Item] = r
	}
	if r := rates["Written"]; r.Decimal == nil || *r.Decimal != "0.000166667" {
		t.Fatalf("per GB written: %+v", r)
	}
	if r := rates["1,000 writes"]; r.Decimal == nil || *r.Decimal != "0.000166667" {
		t.Fatalf("per 1,000 writes of 1 MB: %+v", r)
	}
	r := rates["1,000 reads"]
	if r.Decimal == nil || *r.Decimal != "0" || r.Reason == "" {
		t.Fatalf("flash reads cost no wear and say so: %+v", r)
	}
}

func TestHDDMirrorLimitedByAge_1827(t *testing.T) {
	row := Drive(hddPool(), Usage{StoredBytes: 2_000_000_000_000, WrittenBytes: 200_000_000_000, ReadBytes: 400_000_000_000})
	wantMicro(t, "hdd pool", row.Month, 3_490_783, 349)
	wantLine(t, row, lifeLine, 1_333_333)
	wantLine(t, row, "Power", 657_450)
	wantLine(t, row, "Share of the machine", 1_500_000)
	noLine(t, row, wearLine)
}

func TestHDDReadsCountAgainstTheWorkloadRating_1827(t *testing.T) {
	d := hddPool()
	d.RatedWorkloadBytesPerYear = i64(24_000_000_000_000)
	row := Drive(d, Usage{StoredBytes: 2_000_000_000_000, WrittenBytes: 2_000_000_000_000, ReadBytes: 4_000_000_000_000, RestoreBytes: 1_000_000_000_000})
	if row.LimitedBy != "wear" {
		t.Fatalf("limited by %q, want wear", row.LimitedBy)
	}
	wantMicro(t, "hdd by workload", row.Month, 7_490_783, 749)
	wantLine(t, row, wearLine, 5_333_333)
	noLine(t, row, lifeLine)
	wantMicro(t, "restore reads share the price", row.Restore, 666_667, 67)

	calm := Drive(hddPool(), Usage{StoredBytes: 2_000_000_000_000, RestoreBytes: 1_000_000_000_000})
	wantMicro(t, "restore on an age limited pool", calm.Restore, 0, 0)
}

func TestDriveWithAnUnknownPriceOrRatingIsNullWithAReason_1827(t *testing.T) {
	usage := Usage{StoredBytes: 500_000_000_000, WrittenBytes: 100_000_000_000}
	d := ssd()
	d.PricePerDrive = nil
	if row := Drive(d, usage); row.Month.Amount != nil || row.Month.Reason == "" {
		t.Fatalf("no price: %+v", row.Month)
	}
	d = ssd()
	d.RatedWriteBytes = nil
	if row := Drive(d, usage); row.Month.Amount != nil || row.Month.Reason == "" {
		t.Fatalf("no rating: %+v", row.Month)
	}
	d = ssd()
	d.LimitMonths = nil
	if row := Drive(d, usage); row.Month.Amount != nil || row.Month.Reason == "" {
		t.Fatalf("no life estimate and no limit: %+v", row.Month)
	}
}

func TestDrivePowerNotEnteredIsLeftOutAndSaid_1827(t *testing.T) {
	d := ssd()
	d.Watts = nil
	row := Drive(d, Usage{StoredBytes: 500_000_000_000})
	noLine(t, row, "Power")
	if row.Month.Amount == nil || len(row.Caveats) == 0 {
		t.Fatalf("want a total and a caveat: %+v", row)
	}
}

func TestCompareKeepsEveryRowAndItsCurrency_1827(t *testing.T) {
	usd, eur := base("GB"), base("GB")
	usd.ID, eur.ID, eur.Currency = "a/usd", "b/eur", "EUR"
	rows := Compare([]Price{usd, eur}, []DriveSpec{ssd()}, []string{"a/usd", "b/eur", "x/none"}, time.Now(), Usage{StoredBytes: 500_000_000_000}, Options{})
	if len(rows) != 4 {
		t.Fatalf("want drive + 2 providers + 1 row for the unknown id, got %d", len(rows))
	}
	if rows[0].Kind != "drive" || rows[1].Currency != "USD" || rows[2].Currency != "EUR" {
		t.Fatalf("order or currency wrong: %+v", rows)
	}
	if rows[3].Month.Amount != nil || rows[3].Month.Reason == "" {
		t.Fatalf("an id with no price is null with a reason: %+v", rows[3].Month)
	}
}
