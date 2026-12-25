package service

import (
	"math/big"
	"testing"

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
	got := ownedDrives(rows, cfg, config.ResolvedStorageCosts{Currency: "USD"})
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

func storagecostRat(n int64) *big.Rat { return big.NewRat(n, 1) }
