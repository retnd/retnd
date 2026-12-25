package drives

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/internal/state"
)

type memStore struct {
	rows []state.DriveReading
}

func (s *memStore) RecordDriveReading(ctx context.Context, r state.DriveReading) error {
	s.rows = append(s.rows, r)
	return nil
}

func (s *memStore) DriveReadings(ctx context.Context, device, serial string, since time.Time) ([]state.DriveReading, error) {
	var out []state.DriveReading
	for _, r := range s.rows {
		if r.Device == device && r.Serial == serial && !r.TakenAt.Before(since) {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].TakenAt.Before(out[j].TakenAt) })
	return out, nil
}

func (s *memStore) LatestDriveReadings(ctx context.Context) ([]state.DriveReading, error) {
	latest := map[string]state.DriveReading{}
	for _, r := range s.rows {
		if cur, ok := latest[r.Device]; !ok || !r.TakenAt.Before(cur.TakenAt) {
			latest[r.Device] = r
		}
	}
	var out []state.DriveReading
	for _, r := range latest {
		out = append(out, r)
	}
	return out, nil
}

func (s *memStore) PruneDriveReadings(ctx context.Context, before time.Time) (int64, error) {
	var kept []state.DriveReading
	var n int64
	for _, r := range s.rows {
		if r.TakenAt.Before(before) {
			n++
			continue
		}
		kept = append(kept, r)
	}
	s.rows = kept
	return n, nil
}

type fixtureSource struct {
	byPath map[string][]byte
	taken  time.Time
}

func (f fixtureSource) Name() string { return "smartctl" }

func (f fixtureSource) Read(ctx context.Context, s Setting) (Reading, time.Time, error) {
	raw, ok := f.byPath[s.Path]
	if !ok {
		return Reading{}, time.Time{}, fmt.Errorf("Permission denied")
	}
	r, err := ParseSmartctl(raw)
	return r, f.taken, err
}

type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }

func newMonitor(t *testing.T, c *clock, locate map[string]Location, files map[string]string) (*Monitor, *memStore) {
	t.Helper()
	table, err := LoadTable([]byte(`{"collected_on":"2026-12-24","entries":[
		{"brand":"WD","series":"RE4","kind":"hdd","capacity_gb":4000,"model_patterns":["^WD4000FYYX"],"workload_tb_per_year":180,"source_url":"https://example.test/wd4000","confidence":"high"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	store := &memStore{}
	src := map[string][]byte{}
	for path, name := range files {
		src[path] = fixture(t, name)
	}
	m := &Monitor{
		Sources:    []Source{fixtureSource{byPath: src, taken: c.now}},
		ReaderName: "smartctl",
		Store:      store,
		Table:      table,
		Locate:     func(p string) Location { return locate[p] },
		Now:        c.Now,
	}
	return m, store
}

func nvmeDrive() Device {
	return Device{Name: "nvme0n1", Path: "/dev/nvme0n1", SizeBytes: 250059350016}
}

func TestReportNVMeWithASettingRatingAndOneReadingUsesTheLifetimeAverage(t *testing.T) {
	c := &clock{now: time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)}
	m, _ := newMonitor(t, c, map[string]Location{"/data/a": {Drives: []Device{nvmeDrive()}}},
		map[string]string{"/dev/nvme0": "nvme-samsung-970-evo-plus-250gb.json"})
	rated := 600.0
	settings := []Setting{{Path: "/dev/nvme0", RatedTBW: &rated}}
	if err := m.Read(context.Background(), settings); err != nil {
		t.Fatal(err)
	}
	resp, err := m.Report(context.Background(), settings, []SetPath{{BackupSetID: "src/set-a", Path: "/data/a"}}, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Enabled || resp.Reader != "smartctl" || resp.ReadAt == nil || len(resp.Drives) != 1 || len(resp.Missing) != 0 {
		t.Fatalf("%+v", resp)
	}
	d := resp.Drives[0]
	if d.ID != "nvme0n1" || d.Kind != "nvme" || d.Model != "Samsung SSD 970 EVO Plus 250GB" || d.Health != "passed" {
		t.Fatalf("%+v", d)
	}
	if d.WrittenBytes == nil || *d.WrittenBytes != 1969459*512000 || d.WearUsed == nil || *d.WearUsed != 0 {
		t.Fatalf("%+v", d)
	}
	if d.RatingTbw == nil || *d.RatingTbw != 600 || *d.RatingSource != "setting" {
		t.Fatalf("rating %+v", d)
	}
	if d.YearsLeft == nil || d.YearsLeft.Basis != "lifetime_average" || d.YearsLeft.Sd != nil {
		t.Fatalf("years %+v", d.YearsLeft)
	}
	perYear := float64(1969459*512000) / (3149.0 / 8766)
	want := (600e12 - float64(1969459*512000)) / perYear
	if got := d.YearsLeft.Mean; got < want-1e-6 || got > want+1e-6 {
		t.Fatalf("mean years %v want %v", got, want)
	}
	if len(d.Sets) != 1 || d.Sets[0] != "src/set-a" || len(d.Warnings) != 0 {
		t.Fatalf("%+v", d)
	}
}

func TestReportANewSerialDoesNotInheritTheOldDrivesHistory(t *testing.T) {
	c := &clock{now: time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)}
	m, store := newMonitor(t, c, map[string]Location{"/data/a": {Drives: []Device{nvmeDrive()}}},
		map[string]string{"/dev/nvme0": "nvme-samsung-970-evo-plus-250gb.json"})
	for week := 0; week < 6; week++ {
		w := int64(500e12 + float64(week)*7e12)
		store.rows = append(store.rows, state.DriveReading{Device: "/dev/nvme0", Serial: "OLD", Kind: "nvme", Source: "smartctl",
			TakenAt: c.now.Add(-time.Duration(42-week*7) * 24 * time.Hour), WrittenBytes: &w})
	}
	rated := 600.0
	settings := []Setting{{Path: "/dev/nvme0", RatedTBW: &rated}}
	if err := m.Read(context.Background(), settings); err != nil {
		t.Fatal(err)
	}
	resp, _ := m.Report(context.Background(), settings, []SetPath{{BackupSetID: "s/a", Path: "/data/a"}}, 24*time.Hour)
	y := resp.Drives[0].YearsLeft
	if y == nil || y.Basis != "lifetime_average" || y.Weeks != 0 {
		t.Fatalf("a swapped drive starts again from its own first reading: %+v", y)
	}
}

func TestReportBelowOneYearWarns(t *testing.T) {
	c := &clock{now: time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)}
	m, _ := newMonitor(t, c, map[string]Location{"/data/a": {Drives: []Device{nvmeDrive()}}},
		map[string]string{"/dev/nvme0": "nvme-samsung-970-evo-plus-250gb.json"})
	rated := 1.2
	settings := []Setting{{Path: "/dev/nvme0", RatedTBW: &rated}}
	_ = m.Read(context.Background(), settings)
	resp, _ := m.Report(context.Background(), settings, []SetPath{{BackupSetID: "s/a", Path: "/data/a"}}, 24*time.Hour)
	d := resp.Drives[0]
	if len(d.Warnings) != 1 || d.Warnings[0].Code != WarningYearsBelowOne {
		t.Fatalf("%+v %+v", d.Warnings, d.YearsLeft)
	}
}

func TestReportPastRatingWarnsAndShowsZeroYears(t *testing.T) {
	c := &clock{now: time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)}
	m, _ := newMonitor(t, c, map[string]Location{"/data/a": {Drives: []Device{nvmeDrive()}}},
		map[string]string{"/dev/nvme0": "nvme-samsung-970-evo-plus-250gb.json"})
	rated := 0.5
	settings := []Setting{{Path: "/dev/nvme0", RatedTBW: &rated}}
	_ = m.Read(context.Background(), settings)
	resp, _ := m.Report(context.Background(), settings, []SetPath{{BackupSetID: "s/a", Path: "/data/a"}}, 24*time.Hour)
	d := resp.Drives[0]
	if d.YearsLeft == nil || d.YearsLeft.Mean != 0 || len(d.Warnings) != 1 || d.Warnings[0].Code != WarningPastRating {
		t.Fatalf("%+v %+v", d.Warnings, d.YearsLeft)
	}
}

func TestReportWithoutAnyRatingSaysSoAndHowToSetOne(t *testing.T) {
	c := &clock{now: time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)}
	m, _ := newMonitor(t, c, map[string]Location{"/data/a": {Drives: []Device{nvmeDrive()}}},
		map[string]string{"/dev/nvme0": "nvme-samsung-970-evo-plus-250gb.json"})
	settings := []Setting{{Path: "/dev/nvme0"}}
	_ = m.Read(context.Background(), settings)
	resp, _ := m.Report(context.Background(), settings, []SetPath{{BackupSetID: "s/a", Path: "/data/a"}}, 24*time.Hour)
	d := resp.Drives[0]
	if d.YearsLeft != nil || d.YearsLeftReason == nil || *d.YearsLeftReason != ReasonNoRating || d.RatingTbw != nil {
		t.Fatalf("%+v", d)
	}
	if len(d.Missing) != 1 || d.Missing[0].What != "rating" || d.Missing[0].Allow == nil || !strings.Contains(*d.Missing[0].Allow, "rated_tbw") {
		t.Fatalf("%+v", d.Missing)
	}
}

func TestReportHardDiskBehindARaidControllerGetsAWorkloadAndNoYears(t *testing.T) {
	c := &clock{now: time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)}
	hdd := Device{Name: "sda", Path: "/dev/sda", Rotational: true, SizeBytes: 4000787030016}
	m, _ := newMonitor(t, c, map[string]Location{"/pool": {Drives: []Device{hdd}}},
		map[string]string{"/dev/sda": "hdd-behind-megaraid-wd4000fyyx.json"})
	settings := []Setting{{Path: "/dev/sda", Type: "megaraid,0"}}
	if err := m.Read(context.Background(), settings); err != nil {
		t.Fatal(err)
	}
	resp, _ := m.Report(context.Background(), settings, []SetPath{{BackupSetID: "s/pool", Path: "/pool"}}, 24*time.Hour)
	d := resp.Drives[0]
	if d.Kind != "hdd" || d.YearsLeft != nil || *d.YearsLeftReason != ReasonHardDisk || d.RatingTbw != nil || d.WearUsed != nil {
		t.Fatalf("a hard disk has no years, no TBW and no wear: %+v", d)
	}
	wantTB := float64(2754608750246*512+70057180117*512) / (37787.0 / 8766) / 1e12
	if d.Workload == nil || d.Workload.TbPerYear == nil || *d.Workload.TbPerYear < wantTB-1e-6 || *d.Workload.TbPerYear > wantTB+1e-6 {
		t.Fatalf("workload %+v want %v", d.Workload, wantTB)
	}
	if d.Workload.RatedTbPerYear == nil || *d.Workload.RatedTbPerYear != 180 || *d.RatingSourceURL != "https://example.test/wd4000" {
		t.Fatalf("%+v", d.Workload)
	}
	if len(d.Warnings) != 1 || d.Warnings[0].Code != WarningWorkloadOverRated {
		t.Fatalf("%v is above 180 TB a year: %+v", wantTB, d.Warnings)
	}
	if !strings.Contains(strings.ToLower(d.Warnings[0].Message), "workload") || strings.Contains(strings.ToLower(d.Warnings[0].Message), "wear") {
		t.Fatalf("%s", d.Warnings[0].Message)
	}
}

func TestReportFailingHealthWarns(t *testing.T) {
	c := &clock{now: time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)}
	m, store := newMonitor(t, c, map[string]Location{"/data/a": {Drives: []Device{nvmeDrive()}}},
		map[string]string{"/dev/nvme0": "nvme-samsung-970-evo-plus-250gb.json"})
	rated := 600.0
	settings := []Setting{{Path: "/dev/nvme0", RatedTBW: &rated}}
	_ = m.Read(context.Background(), settings)
	failing := false
	store.rows[0].HealthPassed = &failing
	resp, _ := m.Report(context.Background(), settings, []SetPath{{BackupSetID: "s/a", Path: "/data/a"}}, 24*time.Hour)
	d := resp.Drives[0]
	if d.Health != "failing" || len(d.Warnings) != 1 || d.Warnings[0].Code != WarningHealthFailing {
		t.Fatalf("%+v", d)
	}
}

func TestReportVirtualAndNetworkPlacementsAreNotAvailable(t *testing.T) {
	c := &clock{now: time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)}
	locate := map[string]Location{
		"/vm":    {Drives: []Device{{Name: "vda", Path: "/dev/vda", SizeBytes: 10 << 30, Virtual: true}}},
		"/share": {Unavailable: "network share"},
	}
	m, _ := newMonitor(t, c, locate, nil)
	resp, _ := m.Report(context.Background(), []Setting{{Path: "/dev/vda"}}, []SetPath{{"s/vm", "/vm"}, {"s/nas", "/share"}}, 24*time.Hour)
	if len(resp.Drives) != 2 {
		t.Fatalf("%+v", resp.Drives)
	}
	byID := map[string]string{}
	for _, d := range resp.Drives {
		byID[d.ID] = d.Kind
		if d.Missing[0].What != ReasonNotAvailable || d.YearsLeft != nil || d.WrittenBytes != nil || d.Health != "unknown" {
			t.Fatalf("%+v", d)
		}
	}
	if byID["vda"] != "virtual" || byID["unmapped-s/nas"] != "network" {
		t.Fatalf("%v", byID)
	}
}

func TestReportWithNoDevicesShowsWhatIsMissingAndStillListsTheDrive(t *testing.T) {
	c := &clock{now: time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)}
	m, _ := newMonitor(t, c, map[string]Location{"/data/a": {Drives: []Device{nvmeDrive()}}}, nil)
	resp, _ := m.Report(context.Background(), nil, []SetPath{{"s/a", "/data/a"}}, 24*time.Hour)
	if len(resp.Missing) != 1 || resp.Missing[0].What != "devices" || resp.Missing[0].Allow == nil {
		t.Fatalf("%+v", resp.Missing)
	}
	d := resp.Drives[0]
	if d.Missing[0].What != "device_access" || !strings.Contains(*d.Missing[0].Allow, "/dev/nvme0n1") || d.WrittenBytes != nil {
		t.Fatalf("%+v", d)
	}
}

func TestReportNamesAMissingSmartctlForTheWholePage(t *testing.T) {
	c := &clock{now: time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)}
	m, _ := newMonitor(t, c, map[string]Location{"/data/a": {Drives: []Device{nvmeDrive()}}}, nil)
	m.ReaderName = "none"
	resp, _ := m.Report(context.Background(), []Setting{{Path: "/dev/nvme0"}}, []SetPath{{"s/a", "/data/a"}}, 24*time.Hour)
	if resp.Reader != "none" || len(resp.Missing) != 1 || resp.Missing[0].What != "smartctl" || !strings.Contains(*resp.Missing[0].Allow, "report_file") {
		t.Fatalf("%+v", resp.Missing)
	}
}

func TestReportAPermissionFailureSaysHowToAllowIt(t *testing.T) {
	c := &clock{now: time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)}
	m, _ := newMonitor(t, c, map[string]Location{"/data/a": {Drives: []Device{nvmeDrive()}}}, nil)
	settings := []Setting{{Path: "/dev/nvme0"}}
	_ = m.Read(context.Background(), settings)
	resp, _ := m.Report(context.Background(), settings, []SetPath{{"s/a", "/data/a"}}, 24*time.Hour)
	miss := resp.Drives[0].Missing
	if len(miss) != 1 || !strings.Contains(miss[0].Why, "Permission denied") || miss[0].Allow == nil || !strings.Contains(*miss[0].Allow, "SYS_RAWIO") {
		t.Fatalf("%+v", miss)
	}
}

func TestReportListsAConfiguredDeviceNoSetUses(t *testing.T) {
	c := &clock{now: time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)}
	m, _ := newMonitor(t, c, nil, map[string]string{"/dev/nvme0": "nvme-samsung-970-evo-plus-250gb.json"})
	rated := 600.0
	settings := []Setting{{Path: "/dev/nvme0", RatedTBW: &rated}}
	_ = m.Read(context.Background(), settings)
	resp, _ := m.Report(context.Background(), settings, nil, 24*time.Hour)
	if len(resp.Drives) != 1 || len(resp.Drives[0].Sets) != 0 || resp.Drives[0].YearsLeft == nil {
		t.Fatalf("%+v", resp.Drives)
	}
}

func TestReadKeepsTheReportFilesOwnTimeAndDoesNotRecordItTwice(t *testing.T) {
	c := &clock{now: time.Date(2026, 12, 5, 6, 0, 0, 0, time.UTC)}
	m, store := newMonitor(t, c, nil, nil)
	nvme := string(fixture(t, "nvme-samsung-970-evo-plus-250gb.json"))
	p, mt := writeReport(t, "["+nvme+"]")
	m.Sources = []Source{reportSource(p)}
	settings := []Setting{{Path: "/dev/nvme0"}}
	for i := 0; i < 3; i++ {
		if err := m.Read(context.Background(), settings); err != nil {
			t.Fatal(err)
		}
	}
	if len(store.rows) != 1 || !store.rows[0].TakenAt.Equal(mt) || store.rows[0].Source != "report_file" {
		t.Fatalf("%+v", store.rows)
	}
}

func TestReadFallsBackToTheReportFileWhenSmartctlCannotOpenTheDevice(t *testing.T) {
	c := &clock{now: time.Date(2026, 12, 5, 6, 0, 0, 0, time.UTC)}
	m, store := newMonitor(t, c, nil, nil)
	nvme := string(fixture(t, "nvme-samsung-970-evo-plus-250gb.json"))
	p, _ := writeReport(t, "["+nvme+"]")
	m.Sources = []Source{fixtureSource{byPath: map[string][]byte{}}, reportSource(p)}
	if err := m.Read(context.Background(), []Setting{{Path: "/dev/nvme0"}}); err != nil {
		t.Fatal(err)
	}
	if len(store.rows) != 1 || store.rows[0].Source != "report_file" {
		t.Fatalf("%+v", store.rows)
	}
}

func TestReadPrunesOldReadings(t *testing.T) {
	c := &clock{now: time.Date(2026, 12, 5, 6, 0, 0, 0, time.UTC)}
	m, store := newMonitor(t, c, nil, nil)
	store.rows = append(store.rows, state.DriveReading{Device: "/dev/x", Kind: "ssd", Source: "smartctl", TakenAt: c.now.Add(-900 * 24 * time.Hour)})
	_ = m.Read(context.Background(), nil)
	if len(store.rows) != 0 {
		t.Fatalf("%+v", store.rows)
	}
}

const statsAt0 = `   8       0 sda 1000 0 20000 0 500 0 8000 0 0 0 0
   8       1 sda1 1000 0 20000 0 500 0 8000 0 0 0 0
 253       0 dm-0 1000 0 20000 0 500 0 8000 0 0 0 0
   8      16 sdb 0 0 0 0 0 0 0 0 0 0 0
`

const statsAt60 = `   8       0 sda 1600 0 32000 0 560 0 9200 0 0 0 0
   8       1 sda1 1600 0 32000 0 560 0 9200 0 0 0 0
 253       0 dm-0 1600 0 32000 0 560 0 9200 0 0 0 0
   8      16 sdb 0 0 0 0 0 0 0 0 0 0 0
`

func TestReportRatesCountTheWholeDriveOnce(t *testing.T) {
	c := &clock{now: time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)}
	sda := Device{Name: "sda", Path: "/dev/sda"}
	m, _ := newMonitor(t, c, map[string]Location{"/one": {Drives: []Device{sda}}}, nil)
	text := statsAt0
	m.Diskstats = func() (string, error) { return text, nil }
	single := []SetPath{{"s/one", "/one"}}
	if resp, _ := m.Report(context.Background(), nil, single, time.Hour); resp.Drives[0].Rates != nil {
		t.Fatal("one sample is not a rate")
	}
	c.now = c.now.Add(60 * time.Second)
	text = statsAt60
	resp, _ := m.Report(context.Background(), nil, single, time.Hour)
	r := resp.Drives[0].Rates
	if r == nil || r.ReadBps != 12000.0*512/60 || r.WriteBps != 1200.0*512/60 || r.ReadOpsPs != 10 || r.WriteOpsPs != 1 {
		t.Fatalf("a drive behind a partition and a mapper layer is counted once: %+v", r)
	}
	if r.RetndReadBps != nil || resp.Drives[0].RetndReadBytes != nil {
		t.Fatalf("no counters from retnd, so no share: %+v", resp.Drives[0])
	}
}

func TestReportRetndsOwnShareIsPerDriveAndNotAvailableWhereAVolumeCannotBeMapped(t *testing.T) {
	c := &clock{now: time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)}
	sda := Device{Name: "sda", Path: "/dev/sda"}
	sdb := Device{Name: "sdb", Path: "/dev/sdb"}
	locate := map[string]Location{
		"/one":   {Drives: []Device{sda}},
		"/two":   {Drives: []Device{sdb}},
		"/share": {Unavailable: "network share"},
	}
	m, _ := newMonitor(t, c, locate, nil)
	sets := []SetPath{{"s/one", "/one"}, {"s/two", "/two"}, {"s/nas", "/share"}}
	m.SetPaths = func() []SetPath { return sets }
	since := c.now.Add(-time.Hour)
	counters := Attributed{Since: since, Read: map[string]int64{}, Written: map[string]int64{}}
	m.Retnd = func() Attributed { return counters }
	text := "   8 0 sda 1000 0 20000 0 500 0 8000 0 0 0 0\n   8 16 sdb 10 0 200 0 5 0 80 0 0 0 0\n"
	m.Diskstats = func() (string, error) { return text, nil }

	if got := m.KeyFor("/one/daily/a.tar"); got != "sda" {
		t.Fatalf("a file under a set on one drive is that drive's: %q", got)
	}
	if got := m.KeyFor("/two/b.tar"); got != "sdb" {
		t.Fatalf("%q", got)
	}
	if got := m.KeyFor("/share/c.tar"); got != "" {
		t.Fatalf("a volume with no drive is nobody's: %q", got)
	}
	if got := m.KeyFor("/elsewhere/d.tar"); got != "" {
		t.Fatalf("%q", got)
	}
	if got := m.KeyFor("/onefoo/e.tar"); got != "" {
		t.Fatalf("a sibling directory with the same prefix is not under the set: %q", got)
	}

	_, _ = m.Report(context.Background(), nil, sets, time.Hour)
	c.now = c.now.Add(100 * time.Second)
	counters = Attributed{Since: since, Read: map[string]int64{"sda": 5_000_000, "": 777}, Written: map[string]int64{"sdb": 2_000_000}}
	text = "   8 0 sda 1600 0 32000 0 560 0 9200 0 0 0 0\n   8 16 sdb 20 0 400 0 10 0 160 0 0 0 0\n"
	resp, _ := m.Report(context.Background(), nil, sets, time.Hour)
	byID := map[string]apicontract.Drive{}
	for _, d := range resp.Drives {
		byID[d.ID] = d
	}
	a, b := byID["sda"], byID["sdb"]
	if a.RetndReadBytes == nil || *a.RetndReadBytes != 5_000_000 || *a.RetndWrittenBytes != 0 || a.RetndCountedSince == nil || *a.RetndCountedSince != since.Format(time.RFC3339) {
		t.Fatalf("%+v", a)
	}
	if a.Rates == nil || a.Rates.RetndReadBps == nil || *a.Rates.RetndReadBps != 50000 || *a.Rates.RetndWriteBps != 0 {
		t.Fatalf("%+v", a.Rates)
	}
	if b.RetndWrittenBytes == nil || *b.RetndWrittenBytes != 2_000_000 || *b.RetndReadBytes != 0 || *b.Rates.RetndWriteBps != 20000 {
		t.Fatalf("%+v %+v", b, b.Rates)
	}
	nas := byID["unmapped-s/nas"]
	if nas.RetndReadBytes != nil || nas.RetndWrittenBytes != nil || nas.RetndCountedSince != nil {
		t.Fatalf("no figure for a volume without a drive: %+v", nas)
	}
	found := false
	for _, mi := range nas.Missing {
		if mi.What == "retnd_share" && strings.Contains(mi.Why, "network share") {
			found = true
		}
	}
	if !found {
		t.Fatalf("the unmapped volume must say its share is not available: %+v", nas.Missing)
	}
}

func TestReportADriveSharedByOneSetsMembersHasNoShare(t *testing.T) {
	c := &clock{now: time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)}
	locate := map[string]Location{"/raid": {Drives: []Device{{Name: "sda", Path: "/dev/sda"}, {Name: "sdb", Path: "/dev/sdb"}}}}
	m, _ := newMonitor(t, c, locate, nil)
	sets := []SetPath{{"s/raid", "/raid"}}
	m.SetPaths = func() []SetPath { return sets }
	m.Retnd = func() Attributed {
		return Attributed{Since: c.now, Read: map[string]int64{"": 10}, Written: map[string]int64{}}
	}
	m.Diskstats = func() (string, error) {
		return "   8 0 sda 1 0 2 0 1 0 2 0 0 0 0\n   8 16 sdb 1 0 2 0 1 0 2 0 0 0 0\n", nil
	}
	if got := m.KeyFor("/raid/x"); got != "" {
		t.Fatalf("%q", got)
	}
	resp, _ := m.Report(context.Background(), nil, sets, time.Hour)
	for _, d := range resp.Drives {
		if d.RetndReadBytes != nil || len(d.Missing) == 0 || d.Missing[len(d.Missing)-1].What != "retnd_share" {
			t.Fatalf("%+v", d)
		}
	}
}
