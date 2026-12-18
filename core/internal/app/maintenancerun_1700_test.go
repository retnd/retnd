package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/repomaintenance"
)

func TestRunRepositoryMaintenance1700_RunsTheModeAskedForNow(t *testing.T) {
	root := t.TempDir()
	domain := maintenanceDomain(t)
	clock := newSteppedClock(epoch)
	svc, engine := maintenanceService(t, root, "instance-a", clock, domain)

	run, err := svc.RunRepositoryMaintenance(context.Background(), domain.ID, true)
	if err != nil {
		t.Fatalf("RunRepositoryMaintenance: %v", err)
	}
	if run.Result.Mode != backupengine.MaintenanceFull || !run.Result.Attempted || !run.Result.Ran {
		t.Errorf("result %+v, want a full window that ran", run.Result)
	}
	if run.Result.Reclaimed != 1024 {
		t.Errorf("reclaimed %d bytes, want the 1024 the fake freed", run.Result.Reclaimed)
	}
	if !run.State.Recorded || run.State.Metrics.Runs != 1 || run.State.Metrics.Owner != "instance-a" {
		t.Errorf("state %+v, want the record this window wrote, owned by this instance", run.State)
	}

	run, err = svc.RunRepositoryMaintenance(context.Background(), domain.ID, false)
	if err != nil {
		t.Fatalf("RunRepositoryMaintenance quick: %v", err)
	}
	if run.Result.Mode != backupengine.MaintenanceQuick {
		t.Errorf("mode %s, want quick when full is not asked for", run.Result.Mode)
	}
	if got := len(engine.maintained()); got != 2 {
		t.Errorf("maintained %d time(s), want 2: an operator's window runs whether or not one is due", got)
	}
}

func TestRunRepositoryMaintenance1700_ADomainAnotherInstanceOwnsIsRefusedUnopened(t *testing.T) {
	root := t.TempDir()
	domain := maintenanceDomain(t)
	first, _ := maintenanceService(t, root, "instance-a", newSteppedClock(epoch), domain)
	if _, err := first.RunRepositoryMaintenance(context.Background(), domain.ID, false); err != nil {
		t.Fatalf("the first instance's window: %v", err)
	}

	second, engine := maintenanceService(t, root, "instance-b", newSteppedClock(epoch.Add(time.Hour)), domain)
	run, err := second.RunRepositoryMaintenance(context.Background(), domain.ID, true)
	if !errors.Is(err, repomaintenance.ErrNotOwner) {
		t.Fatalf("err = %v, want the not-owner refusal", err)
	}
	if engine.opened() != 0 {
		t.Errorf("the refused instance opened the repository %d time(s)", engine.opened())
	}
	if run.State.Metrics.Owner != "instance-a" {
		t.Errorf("the refusal reports owner %q, want the instance that holds it", run.State.Metrics.Owner)
	}
}

func TestRunRepositoryMaintenance1700_RunsByHandWithTheScheduleOff(t *testing.T) {
	root := t.TempDir()
	domain := maintenanceDomain(t)
	off := false
	domain.Maintenance = config.RepositoryMaintenance{Enabled: &off}
	svc, engine := maintenanceService(t, root, "instance-a", newSteppedClock(epoch), domain)

	run, err := svc.RunRepositoryMaintenance(context.Background(), domain.ID, true)
	if err != nil {
		t.Fatalf("RunRepositoryMaintenance: %v", err)
	}
	if len(engine.maintained()) != 1 || !run.State.Disabled {
		t.Errorf("maintained %d time(s), disabled=%v; the setting stops the schedule and leaves an operator's window alone", len(engine.maintained()), run.State.Disabled)
	}
}

func TestRunRepositoryMaintenance1700_RefusesAnUndeclaredDomainAndAShutGate(t *testing.T) {
	root := t.TempDir()
	domain := maintenanceDomain(t)
	svc, engine := maintenanceService(t, root, "instance-a", newSteppedClock(epoch), domain)

	if _, err := svc.RunRepositoryMaintenance(context.Background(), "elsewhere", true); !errors.Is(err, ErrRepositoryDomainNotDeclared) {
		t.Errorf("err = %v, want ErrRepositoryDomainNotDeclared", err)
	}

	svc.Config.IncrementalEngine.Enabled = new(false)
	t.Setenv(config.IncrementalEngineEnvVar, "false")
	if _, err := svc.RunRepositoryMaintenance(context.Background(), domain.ID, true); !errors.Is(err, config.ErrIncrementalEngineDisabled) {
		t.Errorf("err = %v, want the gate's refusal", err)
	}
	if engine.opened() != 0 {
		t.Errorf("a refused run opened the repository %d time(s)", engine.opened())
	}
}

func TestBuildHealthReport1700_CarriesEachDomainsMaintenance(t *testing.T) {
	root := t.TempDir()
	domain := maintenanceDomain(t)
	off := false
	domain.Maintenance = config.RepositoryMaintenance{Enabled: &off}
	svc, _ := maintenanceService(t, root, "instance-a", newSteppedClock(epoch), domain)

	report, err := svc.BuildHealthReport(context.Background(), VersionInfo{})
	if err != nil {
		t.Fatalf("BuildHealthReport: %v", err)
	}
	if len(report.RepositoryMaintenance) != 1 {
		t.Fatalf("the report carries %d repository maintenance entries, want 1", len(report.RepositoryMaintenance))
	}
	got := report.RepositoryMaintenance[0]
	if got.Domain != domain.ID || got.Scheduled || !got.Overdue {
		t.Errorf("entry %+v, want the domain, not scheduled, overdue", got)
	}
}
