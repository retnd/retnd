package drives

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "smartctl", name))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func wantU64(t *testing.T, label string, got *uint64, want uint64) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s: got nil, want %d", label, want)
	}
	if *got != want {
		t.Fatalf("%s: got %d, want %d", label, *got, want)
	}
}

func wantF64(t *testing.T, label string, got *float64, want float64) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s: got nil, want %v", label, want)
	}
	if *got != want {
		t.Fatalf("%s: got %v, want %v", label, *got, want)
	}
}

func TestParseNVMe(t *testing.T) {
	r, err := ParseSmartctl(fixture(t, "nvme-samsung-970-evo-plus-250gb.json"))
	if err != nil {
		t.Fatal(err)
	}
	if r.Kind != KindNVMe || r.Model != "Samsung SSD 970 EVO Plus 250GB" || r.Device != "/dev/nvme0" {
		t.Fatalf("identity: %+v", r)
	}
	if r.SizeBytes != 250059350016 {
		t.Fatalf("size: %d", r.SizeBytes)
	}
	wantU64(t, "read bytes", r.ReadBytes, 2025034*512000)
	wantU64(t, "written bytes", r.WrittenBytes, 1969459*512000)
	wantU64(t, "read ops", r.ReadOps, 13927240)
	wantU64(t, "write ops", r.WriteOps, 88382369)
	wantU64(t, "power on hours", r.PowerOnHours, 3149)
	wantU64(t, "media errors", r.MediaErrors, 0)
	wantU64(t, "critical warning", r.CriticalWarning, 0)
	wantF64(t, "wear", r.WearUsedPercent, 0)
	if r.TemperatureC == nil || *r.TemperatureC != 35 {
		t.Fatalf("temperature: %v", r.TemperatureC)
	}
	if r.HealthPassed == nil || !*r.HealthPassed || DiskFailing(r) {
		t.Fatalf("health: %v", r.HealthPassed)
	}
	if r.Unavailable != "" {
		t.Fatalf("unavailable: %s", r.Unavailable)
	}
}

func TestParseSATASSDCountsLBAsInLogicalBlocks(t *testing.T) {
	r, err := ParseSmartctl(fixture(t, "sata-ssd-samsung-mz7l3240.json"))
	if err != nil {
		t.Fatal(err)
	}
	if r.Kind != KindSSD || r.Model != "SAMSUNG MZ7L3240HCHQ-00A07" {
		t.Fatalf("identity: %+v", r)
	}
	wantU64(t, "written bytes", r.WrittenBytes, 652566252*512)
	wantU64(t, "read bytes", r.ReadBytes, 28190000396*512)
	wantF64(t, "wear used from Wear_Leveling_Count value 98", r.WearUsedPercent, 2)
	wantU64(t, "power on hours", r.PowerOnHours, 10106)
	wantU64(t, "reallocated", r.ReallocatedSectors, 0)
	wantU64(t, "pending", r.PendingSectors, 0)
}

func TestParseSATASSDWithGiBCountersAndNonZeroExitStatus(t *testing.T) {
	r, err := ParseSmartctl(fixture(t, "sata-ssd-kingston-sa400.json"))
	if err != nil {
		t.Fatal(err)
	}
	if r.ExitStatus != 4 {
		t.Fatalf("exit status: %d", r.ExitStatus)
	}
	if r.Unavailable != "" {
		t.Fatalf("exit status 4 still carries data, got unavailable %q", r.Unavailable)
	}
	if DiskFailing(r) {
		t.Fatal("exit status 4 is a failed command, not a failing disk")
	}
	wantU64(t, "written bytes", r.WrittenBytes, 398<<30)
	wantU64(t, "read bytes", r.ReadBytes, 937<<30)
	wantF64(t, "wear used from SSD_Life_Left value 98", r.WearUsedPercent, 2)
	if r.Kind != KindSSD {
		t.Fatalf("kind: %s", r.Kind)
	}
}

func TestParseHardDiskBehindRAIDController(t *testing.T) {
	r, err := ParseSmartctl(fixture(t, "hdd-behind-megaraid-wd4000fyyx.json"))
	if err != nil {
		t.Fatal(err)
	}
	if r.Kind != KindHDD || r.DeviceType != "sat+megaraid,0" || r.Model != "WD4000FYYX" {
		t.Fatalf("identity: %+v", r)
	}
	wantU64(t, "power on hours", r.PowerOnHours, 37787)
	wantU64(t, "reallocated", r.ReallocatedSectors, 0)
	wantU64(t, "pending", r.PendingSectors, 0)
	wantU64(t, "written bytes", r.WrittenBytes, 2754608750246*512)
	if r.WearUsedPercent != nil {
		t.Fatalf("a hard disk has no wear percentage: %v", *r.WearUsedPercent)
	}
	if r.Unavailable != "" {
		t.Fatalf("unavailable: %s", r.Unavailable)
	}
}

func TestParseSASHardDiskUsesTheErrorCounterLog(t *testing.T) {
	r, err := ParseSmartctl(fixture(t, "sas-hdd-hitachi-h109060sesun600g.json"))
	if err != nil {
		t.Fatal(err)
	}
	if r.Kind != KindHDD || r.SizeBytes != 600127266816 {
		t.Fatalf("identity: %+v", r)
	}
	wantU64(t, "read bytes", r.ReadBytes, 162438759000000)
	wantU64(t, "written bytes", r.WrittenBytes, 127551260000000)
	wantU64(t, "grown defects", r.ReallocatedSectors, 0)
	wantU64(t, "power on hours", r.PowerOnHours, 22364)
}

func TestParseFailingHealth(t *testing.T) {
	var doc map[string]any
	if err := json.Unmarshal(fixture(t, "sata-ssd-samsung-mz7l3240.json"), &doc); err != nil {
		t.Fatal(err)
	}
	doc["smart_status"] = map[string]any{"passed": false}
	raw, _ := json.Marshal(doc)
	r, err := ParseSmartctl(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !DiskFailing(r) {
		t.Fatal("smart_status.passed=false must read as failing")
	}
}

func TestParseVirtualIdentityIsNotAvailable(t *testing.T) {
	var doc map[string]any
	if err := json.Unmarshal(fixture(t, "sata-ssd-kingston-sa400.json"), &doc); err != nil {
		t.Fatal(err)
	}
	doc["model_name"] = "QEMU HARDDISK"
	raw, _ := json.Marshal(doc)
	r, err := ParseSmartctl(raw)
	if err != nil {
		t.Fatal(err)
	}
	if r.Kind != KindVirtual || r.Unavailable == "" {
		t.Fatalf("constructed from the Kingston recording with a hypervisor model string: %+v", r)
	}
}

func TestParseDeviceSmartctlCouldNotOpen(t *testing.T) {
	raw := []byte(`{"json_format_version":[1,0],"smartctl":{"version":[7,3],"messages":[{"string":"Smartctl open device: /dev/vda failed: Permission denied","severity":"error"}],"exit_status":2},"device":{"name":"/dev/vda","type":"scsi","protocol":"SCSI"}}`)
	r, err := ParseSmartctl(raw)
	if err != nil {
		t.Fatal(err)
	}
	if r.Unavailable == "" || r.WrittenBytes != nil || r.Kind != KindUnknown {
		t.Fatalf("constructed in the test from smartctl's documented messages and exit_status: %+v", r)
	}
	if want := "Permission denied"; !strings.Contains(r.Unavailable, want) {
		t.Fatalf("the reason must carry smartctl's message, got %q", r.Unavailable)
	}
}

func TestParseRefusesWhatIsNotSmartctlOutput(t *testing.T) {
	for _, in := range []string{``, `not json`, `{"model_name":"x"}`} {
		if _, err := ParseSmartctl([]byte(in)); err == nil {
			t.Fatalf("%q: want an error", in)
		}
	}
}
