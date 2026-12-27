package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/storagecost"
)

const (
	replacingLine_1889         = "Replacing the drive, spread over its life"
	replacingByWritesLine_1889 = "Replacing the drive, spread over its life (charged to writes)"
	powerAt15Cents_1889        = "storage_costs: {power_price_per_kwh: 0.15}\n"
)

func driveColumn_1889(t *testing.T, document string, usage storagecost.Usage) apicontract.StorageCostColumn {
	t.Helper()
	var cfg config.Config
	if err := yaml.Unmarshal([]byte(document), &cfg); err != nil {
		t.Fatal(err)
	}
	cfg.Drives.Devices = cfg.DrivesBlock.Devices
	ssdSize, tbw, diskSize, workload := int64(1_000_000_000_000), 600.0, int64(4_000_000_000_000), 24.0
	var rows []apicontract.Drive
	switch cfg.Drives.Devices[0].Path {
	case "/dev/ssd":
		rows = []apicontract.Drive{{ID: "own", Path: "/dev/ssd", Kind: "ssd", SizeBytes: &ssdSize, RatingTbw: &tbw}}
	case "/dev/disk":
		rows = []apicontract.Drive{{ID: "own", Path: "/dev/disk", Kind: "hdd", SizeBytes: &diskSize, Workload: &apicontract.DriveWorkload{RatedTbPerYear: &workload}}}
	}
	resolved := cfg.StorageCostsResolved()
	file, err := storagecost.Shipped()
	if err != nil {
		t.Fatal(err)
	}
	specs := ownedDrives("", rows, &cfg, resolved)
	resp := storageCostsResponse("", resolved, file, "", usage, specs, time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC))
	for _, col := range resp.Columns {
		if col.ID == "own" {
			return col
		}
	}
	t.Fatalf("no column for the drive: %+v", resp.Columns)
	return apicontract.StorageCostColumn{}
}

func wantValue_1889(t *testing.T, name string, got apicontract.StorageCostCell, want string) {
	t.Helper()
	if got.Value == nil {
		t.Errorf("%s: unknown (%v), want %s", name, text_1889(got.Reason), want)
		return
	}
	if *got.Value != want {
		t.Errorf("%s: got %s, want %s", name, *got.Value, want)
	}
}

func wantAtLeast_1889(t *testing.T, name string, got apicontract.StorageCostCell, want string, reasons ...string) {
	t.Helper()
	if got.Value != nil {
		t.Errorf("%s: %s looks complete, and a part is missing", name, *got.Value)
		return
	}
	if got.AtLeast == nil || *got.AtLeast != want {
		t.Errorf("%s: at least %s, want %s", name, text_1889(got.AtLeast), want)
	}
	for _, reason := range reasons {
		if !strings.Contains(text_1889(got.Reason), reason) {
			t.Errorf("%s: the reason %q does not name %s", name, text_1889(got.Reason), reason)
		}
	}
}

func text_1889(s *string) string {
	if s == nil {
		return "<null>"
	}
	return *s
}

func lines_1889(col apicontract.StorageCostColumn) map[string]string {
	out := map[string]string{}
	for _, l := range col.Lines {
		out[l.Item] = text_1889(l.Value)
	}
	return out
}

func wantLines_1889(t *testing.T, col apicontract.StorageCostColumn, want map[string]string) {
	t.Helper()
	got := lines_1889(col)
	if len(got) != len(want) {
		t.Errorf("lines: got %v, want %v", got, want)
		return
	}
	for item, value := range want {
		if got[item] != value {
			t.Errorf("line %q: got %q, want %q (all: %v)", item, got[item], value, got)
		}
	}
}

func saysPricePaid_1889(col apicontract.StorageCostColumn) bool {
	return strings.Contains(strings.Join(col.Caveats, "\n"), "the price paid is used")
}

func TestTheReplacementPriceIsThePriceInEveryFigureOfAnSSD_1889(t *testing.T) {
	usage := storagecost.Usage{StoredBytes: 500_000_000_000, WrittenBytes: 100_000_000_000, MeanOpBytes: 1_000_000}
	col := driveColumn_1889(t, powerAt15Cents_1889+"drives: {devices: [{path: /dev/ssd, price: 100, replacement_price: 120, currency: USD, life_limit_months: 60, watts: 5}]}\n", usage)
	wantValue_1889(t, "a month", col.Cells.MonthlyForSet, "1.273938")
	wantValue_1889(t, "a GB and month", col.Cells.StoredPerGbMonth, "0.002547875")
	wantValue_1889(t, "a GB written", col.Cells.PerGbWritten, "0.0002")
	wantValue_1889(t, "1,000 writes", col.Cells.Per1000Writes, "0.0002")
	wantLines_1889(t, col, map[string]string{replacingLine_1889: "1.00", "Power": "0.273938"})
	if saysPricePaid_1889(col) {
		t.Errorf("the replacement price is entered: %v", col.Caveats)
	}
}

func TestTheReplacementPriceIsThePriceInEveryFigureOfAHardDisk_1889(t *testing.T) {
	usage := storagecost.Usage{StoredBytes: 2_000_000_000_000, WrittenBytes: 2_000_000_000_000, ReadBytes: 4_000_000_000_000, RestoreBytes: 1_000_000_000_000}
	col := driveColumn_1889(t, powerAt15Cents_1889+"drives: {devices: [{path: /dev/disk, price: 80, replacement_price: 110, currency: USD, life_limit_months: 60, watts: 6}]}\n", usage)
	wantValue_1889(t, "a month", col.Cells.MonthlyForSet, "5.828725")
	wantValue_1889(t, "a GB written", col.Cells.PerGbWritten, "0.000916667")
	wantValue_1889(t, "a GB read", col.Cells.PerGbRead, "0.000916667")
	wantValue_1889(t, "a full restore", col.Cells.FullRestore, "0.916667")
	wantLines_1889(t, col, map[string]string{replacingByWritesLine_1889: "5.50", "Power": "0.328725"})
}

func TestWithoutAReplacementPriceThePricePaidIsUsedAndTheColumnSaysSo_1889(t *testing.T) {
	usage := storagecost.Usage{StoredBytes: 500_000_000_000, WrittenBytes: 100_000_000_000}
	col := driveColumn_1889(t, powerAt15Cents_1889+"drives: {devices: [{path: /dev/ssd, price: 100, currency: USD, life_limit_months: 60, watts: 5}]}\n", usage)
	wantValue_1889(t, "a month", col.Cells.MonthlyForSet, "1.107271")
	if !saysPricePaid_1889(col) {
		t.Errorf("nothing says that this is the price paid: %v", col.Caveats)
	}
}

func TestWithNeitherPriceTheDriveIsUnknownAndPowerIsWhatItIsAtLeast_1889(t *testing.T) {
	usage := storagecost.Usage{StoredBytes: 500_000_000_000, WrittenBytes: 100_000_000_000}
	col := driveColumn_1889(t, powerAt15Cents_1889+"drives: {devices: [{path: /dev/ssd, life_limit_months: 60, watts: 5}]}\n", usage)
	wantAtLeast_1889(t, "a month", col.Cells.MonthlyForSet, "0.273938", "drives.devices[].replacement_price")
	wantAtLeast_1889(t, "a GB and month", col.Cells.StoredPerGbMonth, "0.000547875", "drives.devices[].replacement_price")
	if col.Cells.PerGbWritten.Value != nil || !strings.Contains(text_1889(col.Cells.PerGbWritten.Reason), "drives.devices[].replacement_price") {
		t.Errorf("a GB written: %+v", col.Cells.PerGbWritten)
	}
	if saysPricePaid_1889(col) {
		t.Errorf("no price is used at all: %v", col.Caveats)
	}
}

func TestMissingPowerMakesTheMonthAndTheGBAMonthUnknown_1889(t *testing.T) {
	usage := storagecost.Usage{StoredBytes: 500_000_000_000, WrittenBytes: 100_000_000_000}
	const priced = "path: /dev/ssd, replacement_price: 120, currency: USD, life_limit_months: 60"
	for document, setting := range map[string]string{
		powerAt15Cents_1889 + "drives: {devices: [{" + priced + "}]}\n": "drives.devices[].watts",
		"drives: {devices: [{" + priced + ", watts: 5}]}\n":             "storage_costs.power_price_per_kwh",
	} {
		col := driveColumn_1889(t, document, usage)
		wantAtLeast_1889(t, "a month without "+setting, col.Cells.MonthlyForSet, "1.00", setting)
		wantAtLeast_1889(t, "a GB and month without "+setting, col.Cells.StoredPerGbMonth, "0.002", setting)
		wantLines_1889(t, col, map[string]string{replacingLine_1889: "1.00", "Power": "<null>"})
		wantValue_1889(t, "a GB written, which has no power in it", col.Cells.PerGbWritten, "0.0002")
	}
}

func TestAGBAMonthWithNothingKnownIsNotAtLeastZero_1889(t *testing.T) {
	usage := storagecost.Usage{StoredBytes: 500_000_000_000, WrittenBytes: 20_000_000_000_000}
	col := driveColumn_1889(t, "drives: {devices: [{path: /dev/ssd, replacement_price: 120, currency: USD, life_limit_months: 60, watts: 5}]}\n", usage)
	wantAtLeast_1889(t, "a month", col.Cells.MonthlyForSet, "4.00", "storage_costs.power_price_per_kwh")
	stored := col.Cells.StoredPerGbMonth
	if stored.Value != nil || stored.AtLeast != nil || !strings.Contains(text_1889(stored.Reason), "storage_costs.power_price_per_kwh") {
		t.Errorf("the price is charged to writes and power is unknown, so no part of a GB and month is known: %+v", stored)
	}
}

func TestAPriceWithCentsIsWorkedOutFromTheDecimalYouWrote_1889(t *testing.T) {
	usage := storagecost.Usage{StoredBytes: 1_000_000_000}
	col := driveColumn_1889(t, "storage_costs: {power_price_per_kwh: 0}\ndrives: {devices: [{path: /dev/ssd, replacement_price: 109.99, currency: USD, life_limit_months: 20, watts: 5}]}\n", usage)
	wantValue_1889(t, "109.99 over 20 months for a thousandth of the drive, 0.0054995 before rounding", col.Cells.MonthlyForSet, "0.0055")
}

func updateDrives_1889(t *testing.T, svc *BackupService, body string) (string, error) {
	t.Helper()
	var req apicontract.UpdateDrivesSettingsRequest
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatal(err)
	}
	got, err := svc.UpdateDrivesSettings(context.Background(), req)
	raw, marshalErr := json.Marshal(got)
	if marshalErr != nil {
		t.Fatal(marshalErr)
	}
	return string(raw), err
}

func TestTheReplacementPriceGoesThroughTheSettingsAPIToTheFileAndBack_1889(t *testing.T) {
	clearLogEnv(t)
	svc, _ := openLogFloorService(t, "")
	got, err := updateDrives_1889(t, svc, `{"enabled":true,"devices":[{"path":"/dev/sda","bought_for":80,"replacement_price":110.5,"currency":"EUR"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, `"bought_for":80`) || !strings.Contains(got, `"replacement_price":110.5`) {
		t.Errorf("the answer: %s", got)
	}
	written, err := os.ReadFile(svc.configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(written), " price: 80\n") || !strings.Contains(string(written), "replacement_price: 110.5\n") {
		t.Errorf("the file:\n%s", written)
	}
	if got, err = updateDrives_1889(t, svc, `{"devices":[{"path":"/dev/sda","bought_for":80,"replacement_price":null,"currency":"EUR"}]}`); err != nil {
		t.Fatal(err)
	}
	written, _ = os.ReadFile(svc.configPath)
	if !strings.Contains(got, `"replacement_price":null`) || strings.Contains(string(written), "replacement_price") {
		t.Errorf("a null takes it out again: %s\n%s", got, written)
	}
}

func TestABadReplacementPriceIsRefusedByItsOwnNameAndWritesNothing_1889(t *testing.T) {
	clearLogEnv(t)
	svc, _ := openLogFloorService(t, "")
	before, _ := os.ReadFile(svc.configPath)
	_, err := updateDrives_1889(t, svc, `{"devices":[{"path":"/dev/sda","replacement_price":-5,"currency":"EUR"}]}`)
	if !errors.Is(err, ErrInvalidRequest) || !strings.Contains(err.Error(), "drives.devices[0].replacement_price: must not be negative") {
		t.Fatalf("err = %v", err)
	}
	after, _ := os.ReadFile(svc.configPath)
	if string(before) != string(after) {
		t.Fatal("a refused patch changed the file")
	}
}
