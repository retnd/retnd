package drives

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func parseRecorded(t *testing.T, name string) Reading {
	t.Helper()
	r, err := ParseSmartctl(fixture(t, name))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRecordedNVMeWithAFailedSelfTestLogStillReads_1826(t *testing.T) {
	r := parseRecorded(t, "real-nvme-kingston-snv2s1000g.json")
	if r.Kind != KindNVMe || r.Model != "KINGSTON SNV2S1000G" || r.SizeBytes != 1000204886016 || r.ExitStatus != 4 {
		t.Fatalf("identity: %+v", r)
	}
	wantU64(t, "read bytes", r.ReadBytes, 62116398*512000)
	wantU64(t, "written bytes", r.WrittenBytes, 44893158*512000)
	wantU64(t, "read ops", r.ReadOps, 570257008)
	wantU64(t, "write ops", r.WriteOps, 527714074)
	wantU64(t, "power on hours", r.PowerOnHours, 3496)
	wantF64(t, "wear", r.WearUsedPercent, 4)
	if r.TemperatureC == nil || *r.TemperatureC != 43 || r.Unavailable != "" || DiskFailing(r) {
		t.Fatalf("%+v", r)
	}
}

func TestRecordedHardDiskWithExitStatus160IsHealthyAndHasNoWear_1826(t *testing.T) {
	r := parseRecorded(t, "real-sata-hdd-seagate-st500lm021.json")
	if r.Kind != KindHDD || r.Model != "ST500LM021-1KJ152" || r.SizeBytes != 500107862016 || r.ExitStatus != 160 {
		t.Fatalf("identity: %+v", r)
	}
	wantU64(t, "written bytes", r.WrittenBytes, 15759509669*512)
	wantU64(t, "read bytes", r.ReadBytes, 24485521043*512)
	wantU64(t, "power on hours", r.PowerOnHours, 13435)
	wantU64(t, "reallocated", r.ReallocatedSectors, 0)
	wantU64(t, "pending", r.PendingSectors, 0)
	if r.WearUsedPercent != nil {
		t.Fatalf("a hard disk has no wear: %v", *r.WearUsedPercent)
	}
	if r.TemperatureC == nil || *r.TemperatureC != 28 || r.Unavailable != "" || DiskFailing(r) {
		t.Fatalf("%+v", r)
	}
}

func TestRecordedSamsungSSDsReadWearFromTheWearLevelingValue_1826(t *testing.T) {
	cases := []struct {
		file    string
		model   string
		written uint64
		hours   uint64
		temp    int
	}{
		{"real-sata-ssd-samsung-850-evo.json", "Samsung SSD 850 EVO 250GB", 6401173225 * 512, 12889, 27},
		{"real-sata-ssd-samsung-870-evo.json", "Samsung SSD 870 EVO 1TB", 6409800234 * 512, 3450, 26},
	}
	for _, c := range cases {
		r := parseRecorded(t, c.file)
		if r.Kind != KindSSD || r.Model != c.model || r.ExitStatus != 0 {
			t.Fatalf("%s: %+v", c.file, r)
		}
		wantU64(t, c.file+" written", r.WrittenBytes, c.written)
		wantU64(t, c.file+" hours", r.PowerOnHours, c.hours)
		wantF64(t, c.file+" wear", r.WearUsedPercent, 1)
		if r.ReadBytes != nil {
			t.Fatalf("%s: the drive reports no read counter, got %d", c.file, *r.ReadBytes)
		}
		if r.TemperatureC == nil || *r.TemperatureC != c.temp || r.Unavailable != "" || DiskFailing(r) {
			t.Fatalf("%s: %+v", c.file, r)
		}
	}
}

func TestRecordedISCSILunIsAVirtualDiskWithNothingAvailable_1826(t *testing.T) {
	r := parseRecorded(t, "real-iscsi-lun-lio.json")
	if r.Kind != KindVirtual {
		t.Fatalf("kind: %s", r.Kind)
	}
	if !strings.Contains(r.Unavailable, "virtual") {
		t.Fatalf("unavailable: %q", r.Unavailable)
	}
	if r.Model != "LIO-ORG LUN_example" || r.SizeBytes != 751619276800 {
		t.Fatalf("identity: %+v", r)
	}
	if r.HealthPassed != nil || r.TemperatureC != nil || r.PowerOnHours != nil || r.WearUsedPercent != nil ||
		r.ReadBytes != nil || r.WrittenBytes != nil {
		t.Fatalf("a LUN has nothing of its own to report: %+v", r)
	}
}

func failingByExitBit(t *testing.T, dropStatus bool) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(fixture(t, "real-sata-ssd-samsung-850-evo.json"), &doc); err != nil {
		t.Fatal(err)
	}
	doc["smartctl"].(map[string]any)["exit_status"] = 8
	if dropStatus {
		delete(doc, "smart_status")
	}
	raw, _ := json.Marshal(doc)
	return raw
}

func TestExitStatusBitThreeShowsAsFailingInRecordAPIAlertAndMetric_1826(t *testing.T) {
	for name, drop := range map[string]bool{"no smart_status": true, "smart_status says passed": false} {
		c := &clock{now: time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)}
		m, store := newMonitor(t, c, map[string]Location{"/data/a": {Drives: []Device{{Name: "sdb", Path: "/dev/sdb", SizeBytes: 250059350016}}}}, nil)
		m.Sources = []Source{fixtureSource{byPath: map[string][]byte{"/dev/sdb": failingByExitBit(t, drop)}, taken: c.now}}
		settings := []Setting{{Path: "/dev/sdb"}}
		if err := m.Read(context.Background(), settings); err != nil {
			t.Fatal(err)
		}
		if len(store.rows) != 1 || store.rows[0].HealthPassed == nil || *store.rows[0].HealthPassed {
			t.Fatalf("%s: record: %+v", name, store.rows)
		}
		resp, _ := m.Report(context.Background(), settings, []SetPath{{BackupSetID: "s/a", Path: "/data/a"}}, 24*time.Hour)
		d := resp.Drives[0]
		if d.Health != "failing" || len(d.Warnings) == 0 || d.Warnings[0].Code != WarningHealthFailing {
			t.Fatalf("%s: row: %+v", name, d)
		}
		if !strings.Contains(RenderMetrics(resp), "retnd_drive_health_passed{") || !strings.Contains(RenderMetrics(resp), "} 0\n") {
			t.Fatalf("%s: metrics:\n%s", name, RenderMetrics(resp))
		}
	}
}

func TestExitStatusWithoutBitThreeIsNotFailing_1826(t *testing.T) {
	for _, file := range []string{"real-nvme-kingston-snv2s1000g.json", "real-sata-hdd-seagate-st500lm021.json"} {
		r := parseRecorded(t, file)
		if rec := toRecord("/dev/x", "smartctl", r, time.Now()); rec.HealthPassed == nil || !*rec.HealthPassed {
			t.Fatalf("%s: %+v", file, rec.HealthPassed)
		}
	}
}

func TestANewlyAddedDeviceIsDueAtTheNextTick_1826(t *testing.T) {
	c := &clock{now: time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)}
	m, _ := newMonitor(t, c, nil, map[string]string{"/dev/a": "real-sata-ssd-samsung-850-evo.json", "/dev/b": "real-sata-ssd-samsung-870-evo.json"})
	a, b, gone := Setting{Path: "/dev/a"}, Setting{Path: "/dev/b"}, Setting{Path: "/dev/gone"}
	every := 24 * time.Hour
	if !m.Due([]Setting{a}, every) {
		t.Fatal("nothing read yet")
	}
	_ = m.Read(context.Background(), []Setting{a})
	if m.Due([]Setting{a}, every) {
		t.Fatal("read a moment ago")
	}
	c.now = c.now.Add(time.Minute)
	if !m.Due([]Setting{a, b}, every) {
		t.Fatal("b was added and never read")
	}
	_ = m.Read(context.Background(), []Setting{a, b, gone})
	if m.Due([]Setting{a, b, gone}, every) {
		t.Fatal("a device that failed to read is not retried every tick")
	}
	c.now = c.now.Add(25 * time.Hour)
	if !m.Due([]Setting{a, b}, every) {
		t.Fatal("past read_every")
	}
}
