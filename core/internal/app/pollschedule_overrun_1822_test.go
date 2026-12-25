package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/lifecycle"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/obs"
	"github.com/retnd/retnd/core/internal/state"
)

type overrunFixture1822 struct {
	svc     *Service
	clock   *virtualClock
	journal *perSetJournal
	set     config.BackupSet
	ctx     context.Context
	passLen time.Duration
	stream  *bytes.Buffer
}

func newOverrunFixture1822(t *testing.T) *overrunFixture1822 {
	t.Helper()
	bs := testBackupSet(t, t.TempDir())
	hour := config.Duration(time.Hour)
	bs.PollInterval = &hour

	cfg := testConfig(t, testSource("production", bs))
	cfg.PollInterval = config.Duration(time.Hour)

	f := &overrunFixture1822{
		clock:  &virtualClock{now: epoch},
		set:    bs,
		ctx:    WithScheduledCycle(context.Background()),
		stream: &bytes.Buffer{},
	}
	f.journal = &perSetJournal{Journal: openJournal(t), clock: f.clock.Now}
	f.journal.onPass = func(model.BackupSetID) {
		if f.passLen > 0 {
			f.clock.advance(f.passLen)
			f.passLen = 0
		}
	}
	f.svc = New(cfg, f.journal, newFakeTransport(), obs.New(f.stream, obs.LevelInfo))
	f.svc.Now = f.clock.Now
	return f
}

func (f *overrunFixture1822) cycleTaking(d time.Duration) CycleReport {
	f.passLen = d
	return f.svc.RunCycle(f.ctx)
}

func TestScheduledCycle_OverrunLeavesFullIntervalAfterEnd(t *testing.T) {
	f := newOverrunFixture1822(t)

	f.cycleTaking(90 * time.Minute)

	if got, want := f.svc.NextPollWake(f.clock.Now()), time.Hour; got != want {
		t.Errorf("NextPollWake right after a 90 minute pass with a 1h poll_interval = %s, want %s: the interval has to be rest after the pass ended, not time since it began", got, want)
	}
}

func TestScheduledCycle_OverrunIsLogged(t *testing.T) {
	f := newOverrunFixture1822(t)

	f.cycleTaking(90 * time.Minute)

	events := eventsOf(t, f.stream, "cycle_overran")
	if len(events) != 1 {
		t.Fatalf("cycle_overran events = %d, want exactly 1\n%s", len(events), f.stream.String())
	}
	if got, want := events[0]["level"], "WARN"; got != want {
		t.Errorf("cycle_overran level = %v, want %v", got, want)
	}
	if got, want := events[0]["duration"], float64((90 * time.Minute).Nanoseconds()); got != want {
		t.Errorf("cycle_overran duration = %v, want %v", got, want)
	}
	if got, want := events[0]["poll_interval"], float64(time.Hour.Nanoseconds()); got != want {
		t.Errorf("cycle_overran poll_interval = %v, want %v", got, want)
	}
}

func TestScheduledCycle_OverrunIsCountedAndTimedInTheExposition(t *testing.T) {
	f := newOverrunFixture1822(t)

	if got := f.svc.CycleMetrics(); got != "" {
		t.Fatalf("CycleMetrics before any cycle visited a set = %q, want nothing", got)
	}

	f.cycleTaking(2 * time.Minute)
	f.clock.advance(time.Hour)
	f.cycleTaking(90 * time.Minute)

	got := f.svc.CycleMetrics()
	for _, want := range []string{
		"retnd_cycle_duration_seconds_count 2\n",
		"retnd_cycle_duration_seconds_sum 5520\n",
		"retnd_cycle_overrun_total 1\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("CycleMetrics lacks %q:\n%s", want, got)
		}
	}
}

func TestScheduledCycle_ACycleInsideItsIntervalIsNotLoggedAsAnOverrun(t *testing.T) {
	f := newOverrunFixture1822(t)

	f.cycleTaking(2 * time.Minute)

	if events := eventsOf(t, f.stream, "cycle_overran"); len(events) != 0 {
		t.Errorf("cycle_overran events = %d for a 2 minute pass under a 1h interval, want 0", len(events))
	}
}

func TestScheduledCycle_ShortCycleKeepsHourlyCadence(t *testing.T) {
	f := newOverrunFixture1822(t)
	pass := 2 * time.Minute

	first := f.clock.Now()
	f.cycleTaking(pass)
	next := f.clock.Now().Add(f.svc.NextPollWake(f.clock.Now()))

	gap := next.Sub(first)
	if gap < time.Hour-pass || gap > time.Hour+pass {
		t.Errorf("the next pass starts %s after the previous one started, want 1h plus or minus the %s pass", gap, pass)
	}
}

func TestScheduledCycle_ConfigSaveStillWakesInFiveSeconds(t *testing.T) {
	f := newOverrunFixture1822(t)
	f.cycleTaking(90 * time.Minute)

	added := testBackupSet(t, t.TempDir())
	added.Name = "added"
	added.ID = mustSetID(t, "production", "added")
	f.svc.Config.Sources[0].BackupSets = append(f.svc.Config.Sources[0].BackupSets, added)

	if got, want := f.svc.NextPollWake(f.clock.Now()), 5*time.Second; got != want {
		t.Errorf("NextPollWake after a config save made a never-polled set due = %s, want the %s floor", got, want)
	}
}

func TestScheduledCycle_APassThatPanicsStillRestsAFullInterval(t *testing.T) {
	f := newOverrunFixture1822(t)
	f.journal.onPass = func(model.BackupSetID) {
		f.clock.advance(90 * time.Minute)
		panic("pass blew up")
	}

	func() {
		defer func() { _ = recover() }()
		f.svc.RunCycle(f.ctx)
	}()

	if got, want := f.svc.NextPollWake(f.clock.Now()), time.Hour; got != want {
		t.Errorf("NextPollWake after a pass that panicked = %s, want %s: a set whose pass cannot finish must not be retried every 5s", got, want)
	}
}

func seedHashedArtifact1822(t *testing.T, ctx context.Context, journal *state.Journal, bs config.BackupSet, name string, content []byte) {
	t.Helper()
	artifact, err := model.NewArtifactID(bs.ID, name)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(bs.LocalPath, name)
	mustWriteFile(t, path, string(content))
	at := epoch.Add(-time.Hour)
	size := int64(len(content))
	sum := hex.EncodeToString(func() []byte { s := sha256.Sum256(content); return s[:] }())
	steps := []state.Transition{
		{Artifact: artifact, Key: "discover", To: string(lifecycle.Discovered), OccurredAt: at, RemotePath: "/backups/" + name},
		{Artifact: artifact, Key: "verified", From: string(lifecycle.Discovered), To: string(lifecycle.Verified), OccurredAt: at, LocalPath: &path,
			Transfer: &state.TransferResult{BytesTransferred: size, Checksummed: true},
			Hashes:   &state.HashUpdate{Hash: sum, Alg: "sha256"}},
		{Artifact: artifact, Key: "complete", From: string(lifecycle.Verified), To: string(lifecycle.Complete), OccurredAt: at, LocalPath: &path,
			Placement: &state.PlacementUpdate{Medium: state.MediumLocal, Location: path, Size: &size, Hash: sum, HashAlg: "sha256",
				VerificationClass: state.VerificationContent, Status: state.PlacementActive}},
	}
	for _, step := range steps {
		if _, err := journal.RecordTransition(ctx, step); err != nil {
			t.Fatalf("%s: %v", step.Key, err)
		}
	}
}

func readBytesOfThisProcess1822(t *testing.T) int64 {
	t.Helper()
	raw, err := os.ReadFile("/proc/self/io")
	if err != nil {
		t.Skip("needs /proc/self/io to count the bytes this process reads")
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if rest, ok := strings.CutPrefix(line, "rchar:"); ok {
			n, err := strconv.ParseInt(strings.TrimSpace(rest), 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
	}
	t.Fatal("no rchar line in /proc/self/io")
	return 0
}

func TestScheduledCycle_OverrunReadsBoundedByCounter(t *testing.T) {
	ctx := context.Background()
	f := newOverrunFixture1822(t)
	journal := f.journal.Journal
	seedHashedArtifact1822(t, ctx, journal, f.set, "big.dump", bytes.Repeat([]byte("0123456789abcdef"), 1<<18))
	f.svc.Config.Sources[0].BackupSets[0].AssuranceConfig = &config.AssuranceOverride{Priority: config.PriorityIntegrity}
	if err := f.svc.Config.ResolveAssurance(); err != nil {
		t.Fatal(err)
	}

	manual := context.Background()
	f.svc.RunCycle(manual)
	before := readBytesOfThisProcess1822(t)
	f.svc.RunCycle(manual)
	perPass := readBytesOfThisProcess1822(t) - before
	if perPass < 4<<20 {
		t.Fatalf("one pass read %d bytes, want at least the 4 MiB copy: the fixture no longer exercises the hashing reconcile", perPass)
	}

	f.clock.advance(time.Hour)
	end := f.clock.Now().Add(3 * time.Hour)
	before = readBytesOfThisProcess1822(t)
	passes := 0
	for f.clock.Now().Before(end) {
		report := f.cycleTaking(70 * time.Minute)
		passes += len(report.Sets)
		f.clock.advance(f.svc.NextPollWake(f.clock.Now()))
	}
	read := readBytesOfThisProcess1822(t) - before

	if limit := 2*perPass + 1<<20; read > limit {
		t.Errorf("three simulated hours with 70 minute passes and a 1h interval read %d bytes over %d passes, want at most two passes' worth (%d)", read, passes, limit)
	}
}
