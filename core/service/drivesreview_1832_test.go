package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/storagecost"
)

func TestAPatchCannotNameTheProgramTheEngineRuns_1832(t *testing.T) {
	clearLogEnv(t)
	svc, _ := openLogFloorService(t, "")
	on, bin := true, "/bin/sh"
	_, err := svc.UpdateDrivesSettings(context.Background(), apicontract.UpdateDrivesSettingsRequest{Enabled: &on, Smartctl: &bin})
	if !errors.Is(err, ErrInvalidRequest) || !strings.Contains(err.Error(), "configuration file") {
		t.Fatalf("the refusal says where the program can be named: %v", err)
	}
	got, err := svc.DrivesSettings(context.Background())
	if err != nil || got.Smartctl == bin || got.Enabled {
		t.Fatalf("nothing was stored: %+v, %v", got, err)
	}
}

func TestAPriceEnteredForTheControllerPathIsUsedForTheNamespaceDrive_1832(t *testing.T) {
	size, price := int64(1_000_000_000_000), 100.0
	rows := []apicontract.Drive{{ID: "nvme0n1", Path: "/dev/nvme0n1", Kind: "nvme", SizeBytes: &size}}
	cfg := &config.Config{Drives: config.Drives{Devices: []config.DriveDevice{{Path: "/dev/nvme0", Price: &price}}}}
	got := ownedDrives("", rows, cfg, config.ResolvedStorageCosts{Currency: "USD"})
	if got[0].PricePerDrive == nil {
		t.Fatal("the price written for /dev/nvme0 is not used for /dev/nvme0n1")
	}
}

func TestADriveInAnotherCurrencyLeavesPowerAndHostShareOutWithAReason_1832(t *testing.T) {
	size, tbw := int64(1_000_000_000_000), 600.0
	price, watts, host, power, limit := 100.0, 5.0, 10.0, 0.15, 60
	rows := []apicontract.Drive{{ID: "sda", Path: "/dev/sda", Kind: "ssd", SizeBytes: &size, RatingTbw: &tbw}}
	cfg := &config.Config{
		Drives:       config.Drives{Devices: []config.DriveDevice{{Path: "/dev/sda", Price: &price, Currency: "EUR", Watts: &watts, LifeLimitMonths: &limit}}},
		StorageCosts: &config.StorageCosts{Currency: "USD", PowerPricePerKWh: &power, HostSharePerMonth: &host},
	}
	resolved := cfg.StorageCostsResolved()
	specs := ownedDrives("", rows, cfg, resolved)
	if specs[0].PowerPricePerKWh != nil || specs[0].HostSharePerMonth != nil {
		t.Fatalf("USD power and host share stay out of a EUR column: %+v", specs[0])
	}
	file, _ := storagecost.Shipped()
	resp := storageCostsResponse("", resolved, file, "", storagecost.Usage{StoredBytes: size}, specs, time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC))
	var col *apicontract.StorageCostColumn
	for i := range resp.Columns {
		if resp.Columns[i].ID == "sda" {
			col = &resp.Columns[i]
		}
	}
	if col == nil || col.Currency != "EUR" || col.Cells.MonthlyForSet.Value != nil {
		t.Fatalf("a month without its power is not the whole month (#1889): %+v", col)
	}
	month := col.Cells.MonthlyForSet
	if month.AtLeast == nil || *month.AtLeast != "1.666667" {
		t.Fatalf("the drive's own price is what it is at least: %+v", month.AtLeast)
	}
	if month.Reason == nil || !strings.Contains(*month.Reason, "USD") || !strings.Contains(*month.Reason, "EUR") || strings.Contains(*month.Reason, "not entered") {
		t.Fatalf("the power price is entered, in the other currency, and the reason says that: %+v", month.Reason)
	}
	said := false
	for _, c := range col.Caveats {
		said = said || (strings.Contains(c, "USD") && strings.Contains(c, "EUR"))
	}
	if !said {
		t.Fatalf("the reason is given: %v", col.Caveats)
	}
}

func TestRetndsOwnCountingStartsWhenDriveMonitoringStarts_1832(t *testing.T) {
	clearLogEnv(t)
	svc, _ := openLogFloorService(t, "")
	time.Sleep(5 * time.Millisecond)
	before := time.Now()
	since := svc.driveMonitor().Retnd().Since
	if since.Before(before) {
		t.Fatalf("counting began %s, before the monitor existed at %s", since, before)
	}
}
