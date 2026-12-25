package service

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/internal/config"
)

func TestDrives_WithoutADrivesBlockTheFeatureIsOffAndNothingIsRead(t *testing.T) {
	svc := newTestService(t, config.Source{Name: "src"})
	got, err := svc.Drives(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.Enabled || len(got.Drives) != 0 || got.Drives == nil || got.Missing == nil {
		t.Fatalf("%+v", got)
	}
	if svc.DrivesMetrics(context.Background()) != "" {
		t.Fatal("an install without the block exposes no drive series")
	}
}

func TestDrivesSettings_APatchWritesTheBlockAndReadsBackWhatItWrote(t *testing.T) {
	clearLogEnv(t)
	svc, _ := openLogFloorService(t, "")
	ctx := context.Background()
	if got, _ := svc.DrivesSettings(ctx); got.Enabled || len(got.Devices) != 0 {
		t.Fatalf("an install without the block starts off: %+v", got)
	}
	on, every := true, int64(7200)
	tbw, price, months := 600.0, 89.5, int64(60)
	devices := []apicontract.DriveDeviceSetting{{Path: "/dev/nvme0n1", RatedTbw: &tbw, BoughtFor: &price, Currency: "EUR", Bought: "2025-03-01", LifeLimitMonths: &months}}
	got, err := svc.UpdateDrivesSettings(ctx, apicontract.UpdateDrivesSettingsRequest{Enabled: &on, ReadEverySeconds: &every, Devices: &devices})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Enabled || got.ReadEverySeconds != 7200 || len(got.Devices) != 1 || *got.Devices[0].RatedTbw != 600 || *got.Devices[0].LifeLimitMonths != 60 || got.Devices[0].Currency != "EUR" {
		t.Fatalf("%+v", got)
	}
	written, err := os.ReadFile(svc.configPath)
	if err != nil || !strings.Contains(string(written), "rated_tbw: 600") || !strings.Contains(string(written), "read_every: 2h") {
		t.Fatalf("%v\n%s", err, written)
	}
	resp, _ := svc.Drives(ctx)
	if !resp.Enabled {
		t.Fatalf("the patch reaches the running service: %+v", resp)
	}
	report := "/var/lib/retnd/smart.json"
	if _, err := svc.UpdateDrivesSettings(ctx, apicontract.UpdateDrivesSettingsRequest{ReportFile: &report}); err != nil {
		t.Fatal(err)
	}
	again, _ := svc.DrivesSettings(ctx)
	if again.ReportFile != report || len(again.Devices) != 1 {
		t.Fatalf("a patch leaves what it does not name alone: %+v", again)
	}
	off := false
	cleared, err := svc.UpdateDrivesSettings(ctx, apicontract.UpdateDrivesSettingsRequest{Enabled: &off})
	if err != nil || cleared.Enabled || len(cleared.Devices) != 0 {
		t.Fatalf("%v %+v", err, cleared)
	}
	written, _ = os.ReadFile(svc.configPath)
	if strings.Contains(string(written), "drives:") {
		t.Fatalf("turning it off removes the block:\n%s", written)
	}
}

func TestDrivesSettings_RefusalsWriteNothing(t *testing.T) {
	clearLogEnv(t)
	svc, _ := openLogFloorService(t, "")
	ctx := context.Background()
	before, _ := os.ReadFile(svc.configPath)
	if _, err := svc.UpdateDrivesSettings(ctx, apicontract.UpdateDrivesSettingsRequest{}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("an empty patch: %v", err)
	}
	short := int64(60)
	if _, err := svc.UpdateDrivesSettings(ctx, apicontract.UpdateDrivesSettingsRequest{ReadEverySeconds: &short}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("a read every minute: %v", err)
	}
	relative := "smart.json"
	if _, err := svc.UpdateDrivesSettings(ctx, apicontract.UpdateDrivesSettingsRequest{ReportFile: &relative}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("a relative report file: %v", err)
	}
	notDevice := []apicontract.DriveDeviceSetting{{Path: "/etc/passwd"}}
	if _, err := svc.UpdateDrivesSettings(ctx, apicontract.UpdateDrivesSettingsRequest{Devices: &notDevice}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("a path that is not under /dev: %v", err)
	}
	negative := -5.0
	badPrice := []apicontract.DriveDeviceSetting{{Path: "/dev/sda", BoughtFor: &negative, Currency: "EUR"}}
	_, err := svc.UpdateDrivesSettings(ctx, apicontract.UpdateDrivesSettingsRequest{Devices: &badPrice})
	if !errors.Is(err, ErrInvalidRequest) || !strings.Contains(err.Error(), "bought_for") || strings.Contains(err.Error(), ".price") {
		t.Fatalf("the API names its own field, not the YAML key: %v", err)
	}
	after, _ := os.ReadFile(svc.configPath)
	if string(before) != string(after) {
		t.Fatal("a refused patch changed the file")
	}
}
