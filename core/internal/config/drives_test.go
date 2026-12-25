package config

import (
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func resolveDrivesDocument(t *testing.T, document string) (Drives, error) {
	t.Helper()
	c := loadYAML(t, document)
	v := &validator{}
	c.resolveDrives(v)
	return c.Drives, v.err()
}

func TestDrives_TheContractExampleResolves(t *testing.T) {
	got, err := resolveDrivesDocument(t, `
drives:
  devices: [{path: /dev/nvme0, rated_tbw: 600, price: 100, currency: USD, bought: 2025-03-01, life_limit_months: 60, watts: 5}]
  read_every: 24h
`)
	if err != nil {
		t.Fatal(err)
	}
	d := got.Devices[0]
	if !got.Enabled || got.ReadEvery != 24*time.Hour || len(got.Devices) != 1 ||
		d.Path != "/dev/nvme0" || *d.RatedTBW != 600 || *d.Price != 100 || d.Currency != "USD" ||
		d.Bought != "2025-03-01" || *d.LifeLimitMonths != 60 || *d.Watts != 5 {
		t.Fatalf("%+v", got)
	}
}

func TestDrives_AbsentMeansOffAndIsNotInjectedByAReMarshal(t *testing.T) {
	c := loadYAML(t, "poll_interval: 15m\n")
	v := &validator{}
	c.resolveDrives(v)
	if err := v.err(); err != nil {
		t.Fatal(err)
	}
	if c.Drives.Enabled {
		t.Fatal("no drives key must leave the feature off")
	}
	out, err := yaml.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "drives") {
		t.Fatalf("an older build refuses the key, so a re-marshal must not write it:\n%s", out)
	}
}

func TestDrives_AnEmptyBlockTurnsItOnWithADailyRead(t *testing.T) {
	got, err := resolveDrivesDocument(t, "drives: {}\n")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Enabled || got.ReadEvery != DefaultDrivesReadEvery || len(got.Devices) != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestDrives_ReportFileAndSmartctlPathAreKept(t *testing.T) {
	got, err := resolveDrivesDocument(t, "drives:\n  report_file: /reports/smart.json\n  smartctl: /usr/sbin/smartctl\n")
	if err != nil {
		t.Fatal(err)
	}
	if got.ReportFile != "/reports/smart.json" || got.Smartctl != "/usr/sbin/smartctl" {
		t.Fatalf("%+v", got)
	}
}

func TestDrives_EachBadValueIsRefusedWithItsOwnPath(t *testing.T) {
	for want, document := range map[string]string{
		"drives.read_every":                   "drives: {read_every: 5m}",
		"drives.report_file":                  "drives: {report_file: smart.json}",
		"drives.smartctl":                     "drives: {smartctl: smartctl}",
		"drives.devices[0].path":              "drives: {devices: [{path: nvme0}]}",
		"drives.devices[1].path":              "drives: {devices: [{path: /dev/sda}, {path: /dev/sda}]}",
		"drives.devices[0].type":              "drives: {devices: [{path: /dev/sda, type: '-d; rm'}]}",
		"drives.devices[0].rated_tbw":         "drives: {devices: [{path: /dev/sda, rated_tbw: 0}]}",
		"drives.devices[0].price":             "drives: {devices: [{path: /dev/sda, price: -1, currency: USD}]}",
		"drives.devices[0].currency":          "drives: {devices: [{path: /dev/sda, price: 10}]}",
		"drives.devices[0].bought":            "drives: {devices: [{path: /dev/sda, bought: last spring}]}",
		"drives.devices[0].life_limit_months": "drives: {devices: [{path: /dev/sda, life_limit_months: 0}]}",
		"drives.devices[0].watts":             "drives: {devices: [{path: /dev/sda, watts: -2}]}",
	} {
		_, err := resolveDrivesDocument(t, document)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want a refusal naming %s, got %v", document, want, err)
		}
	}
}

func TestDrives_ARaidControllerTypeIsAccepted(t *testing.T) {
	got, err := resolveDrivesDocument(t, "drives: {devices: [{path: /dev/sda, type: 'megaraid,0'}, {path: /dev/sdb, type: 'sat+megaraid,1'}]}")
	if err != nil {
		t.Fatal(err)
	}
	if got.Devices[0].Type != "megaraid,0" || got.Devices[1].Type != "sat+megaraid,1" {
		t.Fatalf("%+v", got.Devices)
	}
}
