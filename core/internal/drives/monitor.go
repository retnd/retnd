package drives

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/internal/state"
)

const (
	readingRetention = 800 * 24 * time.Hour
	historyWindow    = 400 * 24 * time.Hour
	minRateWindow    = 10 * time.Second
	maxRateWindow    = 10 * time.Minute
)

type Store interface {
	RecordDriveReading(ctx context.Context, r state.DriveReading) error
	DriveReadings(ctx context.Context, device, serial string, since time.Time) ([]state.DriveReading, error)
	LatestDriveReadings(ctx context.Context) ([]state.DriveReading, error)
	PruneDriveReadings(ctx context.Context, before time.Time) (int64, error)
}

type SetPath struct {
	BackupSetID string
	Path        string
}

type Monitor struct {
	Sources    []Source
	ReaderName string
	Store      Store
	Table      *Table
	Locate     func(path string) Location
	Diskstats  func() (string, error)
	Retnd      func() Attributed
	SetPaths   func() []SetPath
	Now        func() time.Time

	mu      sync.Mutex
	samples []statsSample
	readAt  time.Time
	failed  map[string]string
	keys    map[string]string

	attempted map[string]bool
}

type Attributed struct {
	Since   time.Time
	Read    map[string]int64
	Written map[string]int64
}

type statsSample struct {
	at    time.Time
	stats map[string]Counters
	retnd *Attributed
}

func (m *Monitor) sampleStats() {
	if m.Diskstats == nil {
		return
	}
	text, err := m.Diskstats()
	if err != nil {
		return
	}
	now := m.Now()
	s := statsSample{at: now, stats: ParseDiskstats(text)}
	if m.Retnd != nil {
		a := m.Retnd()
		s.retnd = &a
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if n := len(m.samples); n > 0 && now.Sub(m.samples[n-1].at) < time.Second {
		return
	}
	m.samples = append(m.samples, s)
	keep := m.samples[:0]
	for _, old := range m.samples {
		if now.Sub(old.at) <= maxRateWindow {
			keep = append(keep, old)
		}
	}
	m.samples = keep
}

func (m *Monitor) SampleStats() { m.sampleStats() }

func (m *Monitor) window() (prev, cur statsSample, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.samples) < 2 {
		return statsSample{}, statsSample{}, false
	}
	cur = m.samples[len(m.samples)-1]
	for _, s := range m.samples[:len(m.samples)-1] {
		if cur.at.Sub(s.at) >= minRateWindow {
			return s, cur, true
		}
	}
	return statsSample{}, statsSample{}, false
}

func (m *Monitor) Configure(sources []Source, readerName string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Sources, m.ReaderName = sources, readerName
}

func (m *Monitor) Due(settings []Setting, every time.Duration) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.readAt.IsZero() || m.Now().Sub(m.readAt) >= every {
		return true
	}
	for _, s := range settings {
		if !m.attempted[s.Path] {
			return true
		}
	}
	return false
}

func (m *Monitor) ReadAt() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.readAt
}

func (m *Monitor) Read(ctx context.Context, settings []Setting) error {
	now := m.Now()
	m.mu.Lock()
	sources := m.Sources
	m.mu.Unlock()
	failed := map[string]string{}
	var firstErr error
	for _, set := range settings {
		reading, taken, source, reason := readOne(ctx, sources, set)
		if reason != "" {
			failed[set.Path] = reason
			continue
		}
		if taken.IsZero() {
			taken = now
		}
		latest, err := m.Store.DriveReadings(ctx, set.Path, reading.Serial, taken)
		if err == nil && len(latest) > 0 {
			continue
		}
		if err := m.Store.RecordDriveReading(ctx, toRecord(set.Path, source, reading, taken)); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if _, err := m.Store.PruneDriveReadings(ctx, now.Add(-readingRetention)); err != nil && firstErr == nil {
		firstErr = err
	}
	m.mu.Lock()
	m.failed = failed
	m.attempted = make(map[string]bool, len(settings))
	for _, s := range settings {
		m.attempted[s.Path] = true
	}
	m.readAt = now
	m.mu.Unlock()
	return firstErr
}

func readOne(ctx context.Context, sources []Source, set Setting) (Reading, time.Time, string, string) {
	var reasons []string
	for _, src := range sources {
		r, taken, err := src.Read(ctx, set)
		if err != nil {
			reasons = append(reasons, fmt.Sprintf("%s: %v", src.Name(), err))
			continue
		}
		if r.Unavailable != "" {
			reasons = append(reasons, src.Name()+": "+r.Unavailable)
			continue
		}
		return r, taken, src.Name(), ""
	}
	if len(reasons) == 0 {
		return Reading{}, time.Time{}, "", "no source of health data is available"
	}
	out := reasons[0]
	for _, r := range reasons[1:] {
		out += "; " + r
	}
	return Reading{}, time.Time{}, "", out
}

func toRecord(path, source string, r Reading, taken time.Time) state.DriveReading {
	rec := state.DriveReading{
		Device: path, Serial: r.Serial, Model: r.Model, Kind: string(r.Kind), Source: source, TakenAt: taken,
		PowerOnHours: u64i(r.PowerOnHours), HealthPassed: r.HealthPassed, WearUsedPercent: r.WearUsedPercent,
		ReadBytes: u64i(r.ReadBytes), WrittenBytes: u64i(r.WrittenBytes), ReadOps: u64i(r.ReadOps), WriteOps: u64i(r.WriteOps),
		ReallocatedSectors: u64i(r.ReallocatedSectors), PendingSectors: u64i(r.PendingSectors), MediaErrors: u64i(r.MediaErrors),
	}
	if r.TemperatureC != nil {
		v := int64(*r.TemperatureC)
		rec.TemperatureC = &v
	}
	if DiskFailing(r) || (r.CriticalWarning != nil && *r.CriticalWarning != 0) {
		failing := false
		rec.HealthPassed = &failing
	}
	if r.SizeBytes > 0 {
		size := int64(r.SizeBytes)
		rec.SizeBytes = &size
	}
	return rec
}

func u64i(v *uint64) *int64 {
	if v == nil {
		return nil
	}
	n := int64(*v)
	return &n
}

func fromRecord(rec state.DriveReading) Reading {
	r := Reading{Device: rec.Device, Serial: rec.Serial, Model: rec.Model, Kind: Kind(rec.Kind), HealthPassed: rec.HealthPassed, WearUsedPercent: rec.WearUsedPercent}
	if rec.SizeBytes != nil {
		r.SizeBytes = uint64(*rec.SizeBytes)
	}
	r.PowerOnHours = i64u(rec.PowerOnHours)
	r.ReadBytes, r.WrittenBytes = i64u(rec.ReadBytes), i64u(rec.WrittenBytes)
	r.ReadOps, r.WriteOps = i64u(rec.ReadOps), i64u(rec.WriteOps)
	r.ReallocatedSectors, r.PendingSectors, r.MediaErrors = i64u(rec.ReallocatedSectors), i64u(rec.PendingSectors), i64u(rec.MediaErrors)
	if rec.TemperatureC != nil {
		v := int(*rec.TemperatureC)
		r.TemperatureC = &v
	}
	return r
}

func i64u(v *int64) *uint64 {
	if v == nil || *v < 0 {
		return nil
	}
	n := uint64(*v)
	return &n
}

type group struct {
	device Device
	sets   []string
	shared bool
}

func (m *Monitor) KeyFor(path string) string {
	if m.SetPaths == nil || m.Locate == nil {
		return ""
	}
	best := ""
	for _, sp := range m.SetPaths() {
		if (path == sp.Path || strings.HasPrefix(path, strings.TrimSuffix(sp.Path, "/")+"/")) && len(sp.Path) > len(best) {
			best = sp.Path
		}
	}
	if best == "" {
		return ""
	}
	m.mu.Lock()
	key, ok := m.keys[best]
	m.mu.Unlock()
	if ok {
		return key
	}
	loc := m.Locate(best)
	if len(loc.Drives) == 1 {
		key = loc.Drives[0].Name
	}
	m.mu.Lock()
	if m.keys == nil {
		m.keys = map[string]string{}
	}
	m.keys[best] = key
	m.mu.Unlock()
	return key
}

func (m *Monitor) Report(ctx context.Context, settings []Setting, sets []SetPath, readEvery time.Duration) (apicontract.DrivesResponse, error) {
	m.sampleStats()
	now := m.Now()
	m.mu.Lock()
	readAt := m.readAt
	failed := m.failed
	readerName := m.ReaderName
	m.mu.Unlock()

	resp := apicontract.DrivesResponse{
		Enabled: true,
		Reader:  readerName,
		Drives:  []apicontract.Drive{},
		Missing: []apicontract.DriveMissing{},
	}
	if !readAt.IsZero() {
		s := readAt.UTC().Format(time.RFC3339)
		resp.ReadAt = &s
	}
	if readerName == "none" {
		resp.Missing = append(resp.Missing, apicontract.DriveMissing{
			What:  "smartctl",
			Why:   "smartctl is not on the path, and no report_file is configured, so the drives' own health logs cannot be read.",
			Allow: strp("Install smartmontools on the host and name its smartctl under drives.smartctl, or have the host write the output of smartctl --json into the file named under drives.report_file."),
		})
	}
	if len(settings) == 0 {
		resp.Missing = append(resp.Missing, apicontract.DriveMissing{
			What:  "devices",
			Why:   "No device is listed under drives.devices, so only the rates the kernel counts are shown.",
			Allow: strp("List each drive under drives.devices, and pass the device into the container."),
		})
	}

	latest, err := m.Store.LatestDriveReadings(ctx)
	if err != nil {
		return resp, err
	}
	latestByPath := map[string]state.DriveReading{}
	for _, rec := range latest {
		latestByPath[rec.Device] = rec
	}
	settingByPath := map[string]Setting{}
	for _, s := range settings {
		settingByPath[s.Path] = s
	}

	groups := map[string]*group{}
	var network []apicontract.Drive
	used := map[string]bool{}
	for _, sp := range sets {
		loc := m.Locate(sp.Path)
		if len(loc.Drives) == 0 {
			network = append(network, unreachableRow(sp, loc.Unavailable))
			continue
		}
		for _, d := range loc.Drives {
			g := groups[d.Name]
			if g == nil {
				g = &group{device: d}
				groups[d.Name] = g
			}
			g.sets = appendUnique(g.sets, sp.BackupSetID)
			if len(loc.Drives) > 1 {
				g.shared = true
			}
		}
	}

	names := make([]string, 0, len(groups))
	for n := range groups {
		names = append(names, n)
	}
	sort.Strings(names)
	prev, cur, haveRates := m.window()
	for _, n := range names {
		g := groups[n]
		setting, ok := matchSetting(settingByPath, g.device)
		in := rowInput{
			now: now, device: g.device, sets: g.sets, table: m.Table, failed: failed, readEvery: readEvery,
		}
		if ok {
			used[setting.Path] = true
			in.setting = &setting
			if rec, has := latestByPath[setting.Path]; has {
				r := fromRecord(rec)
				in.reading = &r
				in.takenAt = rec.TakenAt
				in.history = m.history(ctx, setting.Path, rec.Serial, now)
			}
		}
		row := buildRow(in)
		if haveRates {
			row.Rates = m.ratesFor(n, prev, cur, !g.shared)
		}
		m.fillRetnd(&row, n, g.shared)
		resp.Drives = append(resp.Drives, row)
	}
	for _, s := range settings {
		if used[s.Path] {
			continue
		}
		in := rowInput{now: now, device: Device{Name: baseName(s.Path), Path: s.Path}, sets: []string{}, table: m.Table, failed: failed, readEvery: readEvery, setting: &s}
		if rec, has := latestByPath[s.Path]; has {
			r := fromRecord(rec)
			in.reading = &r
			in.takenAt = rec.TakenAt
			in.history = m.history(ctx, s.Path, rec.Serial, now)
		}
		resp.Drives = append(resp.Drives, buildRow(in))
	}
	resp.Drives = append(resp.Drives, network...)
	return resp, nil
}

func (m *Monitor) history(ctx context.Context, path, serial string, now time.Time) []Sample {
	recs, err := m.Store.DriveReadings(ctx, path, serial, now.Add(-historyWindow))
	if err != nil {
		return nil
	}
	var out []Sample
	for _, rec := range recs {
		if rec.WrittenBytes == nil {
			continue
		}
		s := Sample{At: rec.TakenAt, WrittenBytes: uint64(*rec.WrittenBytes), PowerOnHours: i64u(rec.PowerOnHours)}
		out = append(out, s)
	}
	return out
}

func (m *Monitor) fillRetnd(row *apicontract.Drive, name string, shared bool) {
	m.mu.Lock()
	var cur *Attributed
	if n := len(m.samples); n > 0 {
		cur = m.samples[n-1].retnd
	}
	m.mu.Unlock()
	if cur == nil {
		return
	}
	if shared {
		row.Missing = append(row.Missing, retndShareMissing("this drive shares a backup set's volume with another drive, and retnd's counters cannot say which of them a file was on"))
		return
	}
	read, written := cur.Read[name], cur.Written[name]
	row.RetndReadBytes, row.RetndWrittenBytes = &read, &written
	since := cur.Since.UTC().Format(time.RFC3339)
	row.RetndCountedSince = &since
}

func (m *Monitor) ratesFor(name string, prev, cur statsSample, attributable bool) *apicontract.DriveRates {
	p, ok1 := prev.stats[name]
	c, ok2 := cur.stats[name]
	if !ok1 || !ok2 {
		return nil
	}
	rates, ok := RatesBetween(p, c, cur.at.Sub(prev.at))
	if !ok {
		return nil
	}
	out := &apicontract.DriveRates{
		ReadBps: rates.ReadBytesPerSecond, WriteBps: rates.WriteBytesPerSecond,
		ReadOpsPs: rates.ReadOpsPerSecond, WriteOpsPs: rates.WriteOpsPerSecond,
	}
	if attributable && prev.retnd != nil && cur.retnd != nil {
		secs := cur.at.Sub(prev.at).Seconds()
		if d := cur.retnd.Read[name] - prev.retnd.Read[name]; d >= 0 {
			v := float64(d) / secs
			out.RetndReadBps = &v
		}
		if d := cur.retnd.Written[name] - prev.retnd.Written[name]; d >= 0 {
			v := float64(d) / secs
			out.RetndWriteBps = &v
		}
	}
	return out
}

func matchSetting(byPath map[string]Setting, d Device) (Setting, bool) {
	if s, ok := byPath[d.Path]; ok {
		return s, true
	}
	if s, ok := byPath[ControllerPath(d.Path)]; ok {
		return s, true
	}
	return Setting{}, false
}

func appendUnique(list []string, v string) []string {
	for _, e := range list {
		if e == v {
			return list
		}
	}
	return append(list, v)
}

func baseName(p string) string {
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '/' {
			return p[i+1:]
		}
	}
	return p
}

func strp(s string) *string { return &s }
