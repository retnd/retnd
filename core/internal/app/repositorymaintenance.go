package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/obs"
	"github.com/retnd/retnd/core/internal/repomaintenance"
)

var ErrNoMaintenanceOwner = errors.New("app: this deployment has no identity yet, so it cannot claim maintenance for any repository; one is minted the first time retnd serve or retnd daemon starts")

type RepositoryMaintenanceRun struct {
	Result repomaintenance.Result
	State  RepositoryMaintenanceState
}

func (s *Service) MaintainRepositories(ctx context.Context) {
	if s.Config == nil || s.incrementalEngineGate() != nil {
		return
	}

	sets := s.setsByDomain()
	for i := range s.Config.RepositoryDomains {
		declared := s.Config.RepositoryDomains[i]
		if !s.Config.RepositoryMaintenanceEnabled(declared) {
			continue
		}
		_, _ = s.maintainDomain(ctx, declared, sets[declared.Domain.ID], "", "schedule")
	}
}

func (s *Service) RunRepositoryMaintenance(ctx context.Context, domain string, full bool) (RepositoryMaintenanceRun, error) {
	declared, err := s.declaredDomain(domain)
	if err != nil {
		return RepositoryMaintenanceRun{}, err
	}
	if err := s.incrementalEngineGate(); err != nil {
		return RepositoryMaintenanceRun{}, err
	}

	mode := backupengine.MaintenanceQuick
	if full {
		mode = backupengine.MaintenanceFull
	}

	result, err := s.maintainDomain(ctx, declared, s.setsByDomain()[declared.Domain.ID], mode, "operator")

	return RepositoryMaintenanceRun{Result: result, State: s.maintenanceState(ctx, declared)}, err
}

func (s *Service) maintainDomain(
	ctx context.Context,
	declared config.RepositoryDomainConfig,
	sets []config.BackupSet,
	mode backupengine.MaintenanceMode,
	trigger string,
) (repomaintenance.Result, error) {
	id := declared.Domain.ID
	result := repomaintenance.Result{Domain: id, Mode: mode}

	if s.MaintenanceOwner.IsZero() {
		s.logMaintenance(ctx, trigger, result, ErrNoMaintenanceOwner)
		return result, ErrNoMaintenanceOwner
	}

	runner, err := s.maintenanceRunner()
	if err != nil {
		s.logMaintenance(ctx, trigger, result, err)
		return result, err
	}

	now := s.now()
	record, err := runner.Claim(ctx, id)
	if err != nil {
		if trigger == "operator" || !errors.Is(err, repomaintenance.ErrNotOwner) {
			s.logMaintenance(ctx, trigger, result, err)
		}
		return result, err
	}

	if mode == "" {
		decision := repomaintenance.Due(record, runner.Intervals, now)
		if !decision.Due {
			return repomaintenance.Result{Domain: id, Reason: decision.Reason, Record: record}, nil
		}
	}

	if s.Repositories == nil {
		err := errors.New("app: this build has no incremental backup engine wired, so no repository could be opened for maintenance")
		s.logMaintenance(ctx, trigger, result, err)
		return result, err
	}

	loc, err := s.domainLocation(declared, sets)
	if err != nil {
		s.logMaintenance(ctx, trigger, result, err)
		return result, err
	}

	repo, err := s.Repositories.OpenRepository(ctx, loc)
	if err != nil {
		err = fmt.Errorf("app: opening repository %s for maintenance: %w", id, err)
		if trigger == "operator" || !errors.Is(err, backupengine.ErrRepositoryNotFound) {
			s.logMaintenance(ctx, trigger, result, err)
		}
		return result, err
	}
	defer func() { _ = repo.Close(ctx) }()

	if mode == "" {
		result, err = runner.RunDue(ctx, id, repo, now)
	} else {
		result, err = runner.Run(ctx, id, repo, mode, now)
	}

	if result.Attempted || err != nil {
		s.logMaintenance(ctx, trigger, result, err)
	}

	return result, err
}

func (s *Service) maintenanceRunner() (repomaintenance.Runner, error) {
	dir, err := backupengine.ReservedLocalStateDir(s.Config.EffectiveBackupRoot())
	if err != nil {
		return repomaintenance.Runner{}, fmt.Errorf("app: this deployment has no state directory to keep a maintenance record in: %w", err)
	}

	store, err := backupengine.NewFileMaintenanceOwnershipStore(dir)
	if err != nil {
		return repomaintenance.Runner{}, fmt.Errorf("app: opening the maintenance records: %w", err)
	}

	return repomaintenance.Runner{Owner: s.MaintenanceOwner, Store: store, Fence: s.MaintenanceFence}, nil
}

func (s *Service) logMaintenance(ctx context.Context, trigger string, result repomaintenance.Result, err error) {
	outcome, reason := obs.RepositoryMaintenanceRan, result.Reason
	switch {
	case err != nil && result.Attempted:
		outcome, reason = obs.RepositoryMaintenanceFailed, err.Error()
	case err != nil:
		outcome, reason = obs.RepositoryMaintenanceRefused, err.Error()
	}

	s.logger().RepositoryMaintenance(ctx, result.Domain.String(), trigger, string(result.Mode), outcome, reason, result.Reclaimed, result.Duration)
}

func (s *Service) runMaintenanceTicks(ctx context.Context) {
	for {
		s.maintenanceTickRecovered(ctx)

		fire, stop := s.pollSleep(5 * time.Minute)
		select {
		case <-ctx.Done():
			stop()
			return
		case <-fire:
		}
	}
}

func (s *Service) maintenanceTickRecovered(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			s.logger().Error(context.Background(), "maintenance-tick-panic", fmt.Errorf("recovered panic: %v", r))
		}
	}()
	s.MaintainRepositories(ctx)
}

func (s *Service) declaredDomain(domain string) (config.RepositoryDomainConfig, error) {
	if s.Config != nil {
		for i := range s.Config.RepositoryDomains {
			if s.Config.RepositoryDomains[i].Domain.ID.String() == domain {
				return s.Config.RepositoryDomains[i], nil
			}
		}
	}

	return config.RepositoryDomainConfig{}, fmt.Errorf("%w: %q", ErrRepositoryDomainNotDeclared, domain)
}
