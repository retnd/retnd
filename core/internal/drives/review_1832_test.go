package drives

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/apicontract"
)

func TestADriveThatCannotBeReadAnymoreIsUnknownAndNamesTheFailureAndTheLastGoodReading_1832(t *testing.T) {
	start := time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)
	c := &clock{now: start}
	m, _ := newMonitor(t, c, map[string]Location{"/data/a": {Drives: []Device{nvmeDrive()}}},
		map[string]string{"/dev/nvme0": "nvme-samsung-970-evo-plus-250gb.json"})
	settings := []Setting{{Path: "/dev/nvme0"}}
	if err := m.Read(context.Background(), settings); err != nil {
		t.Fatal(err)
	}
	c.now = start.Add(30 * 24 * time.Hour)
	m.Sources = []Source{fixtureSource{byPath: map[string][]byte{}, taken: c.now}}
	if err := m.Read(context.Background(), settings); err != nil {
		t.Fatal(err)
	}
	resp, err := m.Report(context.Background(), settings, []SetPath{{BackupSetID: "s/a", Path: "/data/a"}}, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	d := resp.Drives[0]
	if *resp.ReadAt != c.now.Format(time.RFC3339) {
		t.Fatalf("read_at stays the time of the attempt: %s", *resp.ReadAt)
	}
	if d.LastGoodReadAt == nil || *d.LastGoodReadAt != start.Format(time.RFC3339) {
		t.Fatalf("last_good_read_at is the time of the stored reading: %v", d.LastGoodReadAt)
	}
	if d.Health != "unknown" {
		t.Fatalf("a reading 30 days old with a 24h cadence says %q", d.Health)
	}
	if !namesTheFailure(d.Missing) {
		t.Fatalf("the failure is named under missing: %+v", d.Missing)
	}
}

func TestAFailedReadingWithinTwoCadencesKeepsTheLastHealthButNamesTheFailure_1832(t *testing.T) {
	start := time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)
	c := &clock{now: start}
	m, _ := newMonitor(t, c, map[string]Location{"/data/a": {Drives: []Device{nvmeDrive()}}},
		map[string]string{"/dev/nvme0": "nvme-samsung-970-evo-plus-250gb.json"})
	settings := []Setting{{Path: "/dev/nvme0"}}
	if err := m.Read(context.Background(), settings); err != nil {
		t.Fatal(err)
	}
	c.now = start.Add(36 * time.Hour)
	m.Sources = []Source{fixtureSource{byPath: map[string][]byte{}, taken: c.now}}
	if err := m.Read(context.Background(), settings); err != nil {
		t.Fatal(err)
	}
	resp, err := m.Report(context.Background(), settings, []SetPath{{BackupSetID: "s/a", Path: "/data/a"}}, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	d := resp.Drives[0]
	if d.Health != "passed" || d.LastGoodReadAt == nil || !namesTheFailure(d.Missing) {
		t.Fatalf("health %q, last good %v, missing %+v", d.Health, d.LastGoodReadAt, d.Missing)
	}
}

func namesTheFailure(missing []apicontract.DriveMissing) bool {
	for _, m := range missing {
		if m.What == "smartctl" && strings.Contains(m.Why, "Permission denied") {
			return true
		}
	}
	return false
}

func TestABtrfsVolumeOnDeviceMapperMapsToItsDrive_1832(t *testing.T) {
	r := testResolver()
	r.Sys.(*fakeSys).files["class/block/dm-0/dm/name"] = "cachedev_0\n"
	r.Mounts = ParseMountInfo("40 1 0:44 / /volume1 rw - btrfs /dev/mapper/cachedev_0 rw\n")
	l := r.Locate("/volume1/backups")
	if len(l.Drives) != 1 || l.Drives[0].Name != "sdd" {
		t.Fatalf("%+v", l)
	}
}

func TestACapacityMissingFromTheTableGetsNoRatingFromAnotherSize_1832(t *testing.T) {
	table, err := EmbeddedTable()
	if err != nil {
		t.Fatal(err)
	}
	model := "Samsung SSD 970 EVO Plus 250GB"
	if _, ok := table.Match(model, 16_000_000_000_000); ok {
		t.Fatal("a 16 TB drive is rated from the 250 GB entry")
	}
	if _, ok := table.Match(model, 250_000_000_000*106/100); ok {
		t.Fatal("a gap of 6 percent is too much")
	}
	if _, ok := table.Match(model, 250_000_000_000*104/100); !ok {
		t.Fatal("a gap of 4 percent is the same size")
	}
	if _, ok := table.Match(model, 0); !ok {
		t.Fatal("an unknown size still matches by model")
	}
}

func TestAModelNameWithABackslashStaysOneLabelValue_1832(t *testing.T) {
	got := quoteLabel("a\\b\"c\nd")
	if got != "a\\\\b\\\"c\\nd" {
		t.Fatalf("%s", got)
	}
}
