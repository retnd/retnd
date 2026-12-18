package app

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/alert"
	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/health"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/secretref"
)

type steppedTimer struct {
	at time.Time
	ch chan time.Time
}

type steppedClock struct {
	mu      sync.Mutex
	now     time.Time
	pending []*steppedTimer
	armed   chan struct{}
}

func newSteppedClock(at time.Time) *steppedClock {
	return &steppedClock{now: at, armed: make(chan struct{}, 64)}
}

func (c *steppedClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *steppedClock) timer(d time.Duration) (<-chan time.Time, func() bool) {
	c.mu.Lock()
	t := &steppedTimer{at: c.now.Add(d), ch: make(chan time.Time, 1)}
	c.pending = append(c.pending, t)
	c.mu.Unlock()
	select {
	case c.armed <- struct{}{}:
	default:
	}

	return t.ch, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		for i, p := range c.pending {
			if p == t {
				c.pending = append(c.pending[:i], c.pending[i+1:]...)
				return true
			}
		}
		return false
	}
}

func (c *steppedClock) waiting() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.pending)
}

func (c *steppedClock) drive(t *testing.T, until time.Time, loops int, cancel context.CancelFunc) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Minute)
	for {
		if time.Now().After(deadline) {
			cancel()
			t.Errorf("the daemon never let simulated time reach %s", until)
			return
		}
		for c.waiting() < loops {
			select {
			case <-c.armed:
				continue
			case <-time.After(500 * time.Millisecond):
			}
			break
		}

		c.mu.Lock()
		if len(c.pending) == 0 {
			c.mu.Unlock()
			continue
		}
		sort.SliceStable(c.pending, func(i, j int) bool { return c.pending[i].at.Before(c.pending[j].at) })
		next := c.pending[0]
		if next.at.After(until) {
			c.mu.Unlock()
			cancel()
			return
		}
		c.pending = c.pending[1:]
		c.now = next.at
		c.mu.Unlock()
		next.ch <- next.at
	}
}

type maintenanceWindow struct {
	mode backupengine.MaintenanceMode
	at   time.Time
}

type maintainedEngine struct {
	mu       sync.Mutex
	clock    func() time.Time
	opens    int
	windows  []maintenanceWindow
	failNext int
	physical int64
}

func (e *maintainedEngine) CreateRepository(context.Context, backupengine.RepositoryLocation) error {
	return errors.New("maintainedEngine: maintenance must never create a repository")
}

func (e *maintainedEngine) OpenRepository(context.Context, backupengine.RepositoryLocation) (backupengine.Repository, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.opens++
	return &maintainedRepository{engine: e}, nil
}

func (e *maintainedEngine) opened() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.opens
}

func (e *maintainedEngine) maintained() []maintenanceWindow {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]maintenanceWindow(nil), e.windows...)
}

type maintainedRepository struct {
	engine *maintainedEngine
}

func (r *maintainedRepository) Snapshot(context.Context, backupengine.SnapshotRequest) (backupengine.SnapshotInfo, error) {
	panic("maintainedRepository: maintenance must not take a snapshot")
}

func (r *maintainedRepository) ListSnapshots(context.Context, backupengine.Source) ([]backupengine.SnapshotInfo, error) {
	panic("maintainedRepository: maintenance must not list snapshots")
}

func (r *maintainedRepository) LookupSnapshot(context.Context, backupengine.SnapshotID) (backupengine.SnapshotInfo, error) {
	panic("maintainedRepository: maintenance must not look up a snapshot")
}

func (r *maintainedRepository) Verify(context.Context, backupengine.SnapshotID, backupengine.VerifyRequest) (backupengine.VerifyReport, error) {
	panic("maintainedRepository: maintenance must not verify")
}

func (r *maintainedRepository) Restore(context.Context, backupengine.SnapshotID, backupengine.RestoreRequest) (backupengine.RestoreReport, error) {
	panic("maintainedRepository: maintenance must not restore")
}

func (r *maintainedRepository) DeleteSnapshot(context.Context, backupengine.SnapshotID) error {
	panic("maintainedRepository: maintenance must not delete a snapshot")
}

func (r *maintainedRepository) Maintain(_ context.Context, mode backupengine.MaintenanceMode) (backupengine.MaintenanceReport, error) {
	e := r.engine
	e.mu.Lock()
	defer e.mu.Unlock()
	e.windows = append(e.windows, maintenanceWindow{mode: mode, at: e.clock()})
	if e.failNext > 0 {
		e.failNext--
		return backupengine.MaintenanceReport{}, errors.New("the storage refused the write")
	}
	if mode == backupengine.MaintenanceFull && e.physical > 1024 {
		e.physical -= 1024
	}
	return backupengine.MaintenanceReport{Mode: mode, Ran: true}, nil
}

func (r *maintainedRepository) Health(context.Context) (backupengine.HealthReport, error) {
	return backupengine.HealthReport{Reachable: true}, nil
}

func (r *maintainedRepository) Stats(context.Context) (backupengine.RepositoryStats, error) {
	r.engine.mu.Lock()
	defer r.engine.mu.Unlock()
	return backupengine.RepositoryStats{PhysicalBytes: r.engine.physical}, nil
}

func (r *maintainedRepository) Close(context.Context) error { return nil }

func maintenanceDomain(t *testing.T) config.RepositoryDomainConfig {
	t.Helper()
	id, err := model.NewRepositoryDomainID("production-vault")
	if err != nil {
		t.Fatalf("NewRepositoryDomainID: %v", err)
	}
	return config.RepositoryDomainConfig{
		ID:            id.String(),
		Isolation:     string(model.RepositoryShared),
		Domain:        model.RepositoryDomain{ID: id, Isolation: model.RepositoryShared},
		PassphraseRef: secretref.Ref{Env: "RETND_TEST_PASSPHRASE"},
	}
}

func maintenanceService(t *testing.T, root string, owner string, clock *steppedClock, domains ...config.RepositoryDomainConfig) (*Service, *maintainedEngine) {
	t.Helper()
	cfg := &config.Config{
		PollInterval:      config.Duration(time.Hour),
		Capacity:          config.Capacity{BackupRoot: root},
		IncrementalEngine: config.IncrementalEngine{Enabled: new(true)},
		RepositoryDomains: domains,
	}
	engine := &maintainedEngine{clock: clock.Now, physical: 1 << 30}
	svc := New(cfg, openJournal(t), newFakeTransport(), nil)
	svc.Repositories = engine
	svc.Now = clock.Now
	svc.newTimer = clock.timer
	svc.MaintenanceOwner = backupengine.MaintenanceOwner(owner)
	return svc, engine
}

func runDaemonFor(t *testing.T, svc *Service, clock *steppedClock, d time.Duration) {
	t.Helper()
	clock.mu.Lock()
	clock.pending = nil
	clock.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- svc.Daemon(ctx) }()
	clock.drive(t, clock.Now().Add(d), 2, cancel)
	if err := <-done; err != nil {
		t.Fatalf("Daemon: %v", err)
	}
}

func maintenanceRecordAt(t *testing.T, root string, domain config.RepositoryDomainConfig) (backupengine.MaintenanceOwnership, bool) {
	t.Helper()
	dir, err := backupengine.ReservedLocalStateDir(root)
	if err != nil {
		t.Fatalf("ReservedLocalStateDir: %v", err)
	}
	store, err := backupengine.NewFileMaintenanceOwnershipStore(dir)
	if err != nil {
		t.Fatalf("NewFileMaintenanceOwnershipStore: %v", err)
	}
	record, err := store.Load(context.Background(), domain.Domain.ID)
	if errors.Is(err, backupengine.ErrNoMaintenanceOwnership) {
		return backupengine.MaintenanceOwnership{}, false
	}
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return record, true
}

func windowsOf(history []backupengine.MaintenanceOutcome, mode backupengine.MaintenanceMode) []backupengine.MaintenanceOutcome {
	var out []backupengine.MaintenanceOutcome
	for _, o := range history {
		if o.Mode == mode {
			out = append(out, o)
		}
	}
	return out
}

func TestDaemon1700_TwentyFiveHoursOnAFakeClockRecordQuickAndFullWindows(t *testing.T) {
	root := t.TempDir()
	domain := maintenanceDomain(t)
	clock := newSteppedClock(epoch)
	svc, engine := maintenanceService(t, root, "instance-a", clock, domain)

	runDaemonFor(t, svc, clock, 25*time.Hour)

	record, ok := maintenanceRecordAt(t, root, domain)
	if !ok {
		t.Fatalf("a daemon ran for 25 simulated hours against a repository domain this instance owns and recorded no maintenance window at all (the repository was opened %d time(s) and maintained %d time(s)); repository maintenance is due hourly (quick) and daily (full) and nothing ever runs it", engine.opened(), len(engine.maintained()))
	}

	if record.Owner != "instance-a" {
		t.Errorf("the record names %q as the owner, want the instance that claimed an unclaimed repository (instance-a)", record.Owner)
	}

	full := windowsOf(record.History, backupengine.MaintenanceFull)
	quick := windowsOf(record.History, backupengine.MaintenanceQuick)
	if len(full) < 2 {
		t.Errorf("25 hours recorded %d full window(s), want at least 2: one on the first pass and one a day later", len(full))
	}
	if len(quick) < 20 {
		t.Errorf("25 hours recorded %d quick window(s), want one roughly every hour between the full ones", len(quick))
	}
	for i := 1; i < len(full); i++ {
		if gap := full[i].At.Sub(full[i-1].At); gap < 24*time.Hour-time.Minute {
			t.Errorf("full windows %d and %d were %s apart, want at least the daily cadence", i-1, i, gap)
		}
	}
	for i := 1; i < len(quick); i++ {
		if gap := quick[i].At.Sub(quick[i-1].At); gap < time.Hour-time.Minute {
			t.Errorf("quick windows %d and %d were %s apart, want at least the hourly cadence", i-1, i, gap)
		}
	}
	for _, o := range record.History {
		if o.Err != "" {
			t.Errorf("a window failed against a repository that never fails: %+v", o)
		}
	}
	if record.Failures != 0 {
		t.Errorf("the record counts %d failure(s), want none", record.Failures)
	}
	if got, want := engine.opened(), len(engine.maintained()); got != want {
		t.Errorf("the repository was opened %d time(s) for %d window(s); a pass with nothing due must not open it", got, want)
	}
}

func TestDaemon1700_AFailedWindowBacksOffAndRaisesTheAlert(t *testing.T) {
	root := t.TempDir()
	domain := maintenanceDomain(t)
	clock := newSteppedClock(epoch)
	svc, engine := maintenanceService(t, root, "instance-a", clock, domain)
	engine.failNext = 1

	runDaemonFor(t, svc, clock, 20*time.Minute)

	record, ok := maintenanceRecordAt(t, root, domain)
	if !ok {
		t.Fatalf("the first window failed and nothing was recorded, so the next pass cannot tell \"it failed\" from \"it never ran\" (maintained %d time(s))", len(engine.maintained()))
	}
	if got := len(engine.maintained()); got != 1 {
		t.Errorf("the repository was maintained %d time(s) in the 20 minutes after a failure, want exactly the one that failed: a failed window backs off for the retry interval", got)
	}
	if record.Failures != 1 || record.LastResult.Err == "" {
		t.Errorf("the record shows %d failure(s) and last error %q, want the one failure recorded", record.Failures, record.LastResult.Err)
	}
	if want := epoch.Add(30 * time.Minute); !record.NextEligible.Equal(want) {
		t.Errorf("next eligible = %s, want %s (the failure plus the 30 minute retry)", record.NextEligible, want)
	}

	conditions := svc.RepositoryAlertConditions(context.Background())
	raised := false
	for _, c := range conditions {
		if c.Kind == alert.MaintenanceFailed && c.Scope == domain.ID {
			raised = true
		}
	}
	if !raised {
		t.Errorf("a failed maintenance window raised no %s condition for %s: %+v", alert.MaintenanceFailed, domain.ID, conditions)
	}

	runDaemonFor(t, svc, clock, 40*time.Minute)

	windows := engine.maintained()
	if len(windows) < 2 {
		t.Fatalf("the window after the backoff never ran (maintained %d time(s))", len(windows))
	}
	if windows[1].at.Before(epoch.Add(30 * time.Minute)) {
		t.Errorf("the retry ran at %s, before the backoff ended at %s", windows[1].at, epoch.Add(30*time.Minute))
	}
	record, _ = maintenanceRecordAt(t, root, domain)
	if record.LastResult.Err != "" {
		t.Errorf("the retry is recorded as failing too: %q", record.LastResult.Err)
	}
	for _, c := range svc.RepositoryAlertConditions(context.Background()) {
		if c.Kind == alert.MaintenanceFailed {
			t.Errorf("the alert is still raised after a window succeeded: %+v", c)
		}
	}
}

func TestDaemon1700_ASecondInstanceIsRefusedBeforeTheRepositoryIsOpened(t *testing.T) {
	root := t.TempDir()
	domain := maintenanceDomain(t)

	clockA := newSteppedClock(epoch)
	first, _ := maintenanceService(t, root, "instance-a", clockA, domain)
	runDaemonFor(t, first, clockA, 2*time.Hour)

	before, ok := maintenanceRecordAt(t, root, domain)
	if !ok {
		t.Fatalf("the first instance recorded no maintenance, so there is no claim for the second one to be refused by")
	}

	clockB := newSteppedClock(epoch.Add(3 * time.Hour))
	second, engineB := maintenanceService(t, root, "instance-b", clockB, domain)
	runDaemonFor(t, second, clockB, 25*time.Hour)

	if got := engineB.opened(); got != 0 {
		t.Errorf("an instance that does not own the repository opened it %d time(s); another instance's domain is refused before it is opened (ADR 0017)", got)
	}
	after, _ := maintenanceRecordAt(t, root, domain)
	if after.Owner != "instance-a" {
		t.Errorf("the owner moved to %q without a transfer", after.Owner)
	}
	if after.Runs != before.Runs {
		t.Errorf("the record went from %d to %d runs while only the instance that does not own it was running", before.Runs, after.Runs)
	}
}

func TestDaemon1700_MaintenanceTurnedOffRunsNothingAndSaysDegradedOverdue(t *testing.T) {
	off := false
	on := true
	for _, tc := range []struct {
		name   string
		global *bool
		domain *bool
		runs   bool
	}{
		{name: "the deployment turns it off", global: &off, runs: false},
		{name: "the domain opts out", domain: &off, runs: false},
		{name: "the domain opts back in under a deployment that turned it off", global: &off, domain: &on, runs: true},
		{name: "nobody says anything", runs: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			domain := maintenanceDomain(t)
			domain.Maintenance = config.RepositoryMaintenance{Enabled: tc.domain}
			clock := newSteppedClock(epoch)
			svc, engine := maintenanceService(t, root, "instance-a", clock, domain)
			svc.Config.RepositoryMaintenance = config.RepositoryMaintenance{Enabled: tc.global}

			runDaemonFor(t, svc, clock, 25*time.Hour)

			windows := len(engine.maintained())
			if !tc.runs {
				if windows != 0 {
					t.Errorf("maintenance is off and the repository was maintained %d time(s)", windows)
				}
				if _, ok := maintenanceRecordAt(t, root, domain); ok {
					t.Errorf("maintenance is off and a maintenance record was written, which is a claim nobody asked for")
				}

				repos, err := svc.RepositoryHealth(context.Background())
				if err != nil {
					t.Fatalf("RepositoryHealth: %v", err)
				}
				if len(repos) != 1 {
					t.Fatalf("RepositoryHealth reported %d repositories, want 1", len(repos))
				}
				if repos[0].State != health.Degraded || !repos[0].MaintenanceOverdue {
					t.Errorf("with maintenance off the repository reads %s, overdue=%v, want %s and overdue: storage freed by deleted snapshots is never reclaimed", repos[0].State, repos[0].MaintenanceOverdue, health.Degraded)
				}
				if !strings.Contains(repos[0].Detail, "repository_maintenance") {
					t.Errorf("the health reason does not name the setting that turned maintenance off: %q", repos[0].Detail)
				}
				return
			}
			if windows == 0 {
				t.Errorf("maintenance is on for this domain and nothing ran in 25 hours")
			}
		})
	}
}

func TestDaemon1700_AShutGateOpensNoRepositoryForMaintenance(t *testing.T) {
	root := t.TempDir()
	domain := maintenanceDomain(t)
	clock := newSteppedClock(epoch)
	svc, engine := maintenanceService(t, root, "instance-a", clock, domain)
	svc.Config.IncrementalEngine.Enabled = new(false)
	t.Setenv(config.IncrementalEngineEnvVar, "false")

	runDaemonFor(t, svc, clock, 3*time.Hour)

	if got := engine.opened(); got != 0 {
		t.Errorf("the incremental engine is disabled and maintenance opened a repository %d time(s)", got)
	}
	if _, ok := maintenanceRecordAt(t, root, domain); ok {
		t.Errorf("the incremental engine is disabled and a maintenance record was written")
	}
}

func TestMaintainRepositories1700_BothSchedulersReachIt(t *testing.T) {
	for _, tc := range []struct {
		dir, fn string
	}{
		{dir: ".", fn: "maintenanceTickRecovered"},
		{dir: "../../service", fn: "tickMaintenance"},
	} {
		called, ok := calledIn(parseGoFiles(t, tc.dir), tc.fn)
		if !ok {
			t.Fatalf("%s declares no %s, so this guard is checking the wrong function", tc.dir, tc.fn)
		}
		if !called["MaintainRepositories"] {
			t.Errorf("%s in %s does not call MaintainRepositories, so that scheduler never maintains a repository", tc.fn, tc.dir)
		}
	}
}

func TestDaemon1700_ADomainAnotherInstanceMaintainsIsNotDegradedWhileItsOwnerKeepsUp(t *testing.T) {
	root := t.TempDir()
	domain := maintenanceDomain(t)

	clockA := newSteppedClock(epoch)
	owner, _ := maintenanceService(t, root, "instance-a", clockA, domain)
	runDaemonFor(t, owner, clockA, 2*time.Hour)
	if _, ok := maintenanceRecordAt(t, root, domain); !ok {
		t.Fatalf("the owning instance recorded no maintenance, so there is nothing for the declaring instance to read")
	}

	off := false
	elsewhere := domain
	elsewhere.Maintenance = config.RepositoryMaintenance{Enabled: &off}
	clockB := newSteppedClock(epoch.Add(4 * time.Hour))
	declarer, _ := maintenanceService(t, root, "instance-b", clockB, elsewhere)

	repos, err := declarer.RepositoryHealth(context.Background())
	if err != nil || len(repos) != 1 {
		t.Fatalf("RepositoryHealth: %d repositories, %v", len(repos), err)
	}
	if repos[0].State == health.Degraded || repos[0].MaintenanceOverdue {
		t.Errorf("a domain declared as maintained by another instance, whose owner ran a full window four hours ago, reads %s, overdue=%v (%q); the owner is keeping up, so this deployment has nothing to report", repos[0].State, repos[0].MaintenanceOverdue, repos[0].Detail)
	}
	if strings.Contains(repos[0].Detail, "never reclaimed") {
		t.Errorf("the health reason says storage is never reclaimed while instance-a reclaims it: %q", repos[0].Detail)
	}

	clockB.mu.Lock()
	clockB.now = epoch.Add(16 * 24 * time.Hour)
	clockB.mu.Unlock()
	repos, err = declarer.RepositoryHealth(context.Background())
	if err != nil || len(repos) != 1 {
		t.Fatalf("RepositoryHealth: %d repositories, %v", len(repos), err)
	}
	if repos[0].State != health.Degraded || !repos[0].MaintenanceOverdue {
		t.Errorf("the owner has run nothing for 16 days and the domain reads %s, overdue=%v; a store nobody is maintaining is still overdue", repos[0].State, repos[0].MaintenanceOverdue)
	}
}
