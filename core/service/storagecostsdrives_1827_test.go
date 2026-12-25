package service

import (
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/storagecost"
)

func TestOwnedDrivesTakeKindRatingPriceAndLifeFromTheRowsAndTheSettings_1827(t *testing.T) {
	size, tbw, years := int64(1_000_000_000_000), 600.0, 2.5
	price, watts, limit := 100.0, 5.0, 60
	hddSize, workload := int64(4_000_000_000_000), 550.0
	rows := []apicontract.Drive{
		{ID: "nvme0n1", Path: "/dev/nvme0n1", Kind: "nvme", Model: "Test SSD", SizeBytes: &size, RatingTbw: &tbw, YearsLeft: &apicontract.DriveYearsLeft{Mean: years}},
		{ID: "sda", Path: "/dev/sda", Kind: "hdd", SizeBytes: &hddSize, Workload: &apicontract.DriveWorkload{RatedTbPerYear: &workload}},
		{ID: "vda", Path: "/dev/vda", Kind: "virtual", SizeBytes: &size},
		{ID: "sdb", Path: "/dev/sdb", Kind: "ssd"},
	}
	cfg := &config.Config{Drives: config.Drives{Devices: []config.DriveDevice{{Path: "/dev/nvme0n1", Price: &price, Currency: "EUR", Watts: &watts, LifeLimitMonths: &limit}}}}
	got := ownedDrives("", rows, cfg, config.ResolvedStorageCosts{Currency: "USD"})
	if len(got) != 2 {
		t.Fatalf("a virtual disk and a drive of unknown size are not priced: %d", len(got))
	}
	ssd, hdd := got[0], got[1]
	if ssd.Kind != "ssd" || ssd.Currency != "EUR" || ssd.CapacityBytes != size || *ssd.RatedWriteBytes != 600_000_000_000_000 || *ssd.LimitMonths != 60 {
		t.Fatalf("ssd: %+v", ssd)
	}
	if ssd.PricePerDrive.Cmp(storagecostRat(100)) != 0 || ssd.LifeEstimateMonths.Cmp(storagecostRat(30)) != 0 {
		t.Fatalf("ssd price %s, life %s", ssd.PricePerDrive, ssd.LifeEstimateMonths)
	}
	if hdd.Kind != "hdd" || *hdd.RatedWorkloadBytesPerYear != 550_000_000_000_000 || hdd.PricePerDrive != nil || hdd.Currency != "USD" {
		t.Fatalf("hdd without a price entered keeps it unknown: %+v", hdd)
	}
	row := storagecost.Drive(hdd, storagecost.Usage{StoredBytes: 1})
	if row.Month.Amount != nil || row.Month.Reason == "" {
		t.Fatalf("an unpriced drive is null with a reason: %+v", row.Month)
	}
}

func TestADriveReadingAndAPriceBecomeAColumnWithCopiesAndTheSettingNamed_1827(t *testing.T) {
	size, tbw := int64(1_000_000_000_000), 600.0
	price := 100.0
	rows := []apicontract.Drive{
		{ID: "a", Path: "/dev/a", Kind: "ssd", Model: "A", SizeBytes: &size, RatingTbw: &tbw, Sets: []string{"s/x"}},
		{ID: "b", Path: "/dev/b", Kind: "ssd", Model: "B", SizeBytes: &size, RatingTbw: &tbw, Sets: []string{"s/x"}},
		{ID: "v", Path: "/dev/v", Kind: "virtual", SizeBytes: &size, Sets: []string{"s/x"}},
	}
	cfg := &config.Config{Drives: config.Drives{Devices: []config.DriveDevice{{Path: "/dev/a", Price: &price}}}}
	resolved := cfg.StorageCostsResolved()
	specs := ownedDrives("s/x", rows, cfg, resolved)
	file, _ := storagecost.Shipped()
	usage := storagecost.Usage{StoredBytes: 1_000_000_000, WrittenBytes: 1_000_000_000}
	resp := storageCostsResponse("s/x", resolved, file, "", usage, specs, time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC))
	var priced, unpriced *apicontract.StorageCostColumn
	for i := range resp.Columns {
		switch resp.Columns[i].ID {
		case "a":
			priced = &resp.Columns[i]
		case "b":
			unpriced = &resp.Columns[i]
		}
	}
	if priced == nil || unpriced == nil {
		t.Fatalf("both drives are columns: %+v", resp.Columns)
	}
	if v := priced.Cells.PerGbWritten.Value; v == nil || *v != "0.000166667" {
		t.Fatalf("100 USD over 600 TB is 0.017 cents a GB written: %v", v)
	}
	if priced.Copies == nil || *priced.Copies != 2 {
		t.Fatalf("two drives hold the set: %v", priced.Copies)
	}
	c := unpriced.Cells.StoredPerGbMonth
	if c.Value != nil || c.Reason == nil || !strings.Contains(*c.Reason, "drives.devices[].price") {
		t.Fatalf("no price says so and names the setting: %+v", c)
	}
}

func storagecostRat(n int64) *big.Rat { return big.NewRat(n, 1) }
