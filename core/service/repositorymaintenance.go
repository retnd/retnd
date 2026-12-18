package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/retnd/retnd/core/internal/app"
	"github.com/retnd/retnd/core/internal/repomaintenance"
)

type RunRepositoryMaintenanceRequest struct {
	Domain string
	Full   bool
}

type RepositoryMaintenanceRun struct {
	Domain              string
	Mode                string
	Attempted           bool
	Ran                 bool
	Failed              bool
	Reason              string
	StartedAt           time.Time
	Duration            time.Duration
	PhysicalBytesBefore int64
	PhysicalBytesAfter  int64
	ReclaimedBytes      int64
	Maintenance         RepositoryMaintenance
}

func (b *BackupService) RunRepositoryMaintenance(ctx context.Context, req RunRepositoryMaintenanceRequest) (RepositoryMaintenanceRun, error) {
	run, err := b.state.Load().inner.RunRepositoryMaintenance(ctx, req.Domain, req.Full)
	switch {
	case errors.Is(err, app.ErrRepositoryDomainNotDeclared):
		return RepositoryMaintenanceRun{}, fmt.Errorf("%w: %s", ErrRepositoryDomainNotFound, req.Domain)
	case errors.Is(err, ErrIncrementalEngineDisabled), errors.Is(err, app.ErrNoMaintenanceOwner):
		return RepositoryMaintenanceRun{}, err
	case errors.Is(err, repomaintenance.ErrNotOwner):
		return RepositoryMaintenanceRun{}, fmt.Errorf(
			"%w: %s holds maintenance for %s, so this deployment refused before opening the repository. Ownership moves by transfer, never by asking (ADR 0017)",
			ErrRepositoryDomainMaintainedElsewhere, run.State.Metrics.Owner, req.Domain)
	case err != nil && !run.Result.Attempted:
		return RepositoryMaintenanceRun{}, fmt.Errorf("service: maintenance of %s did not start: the repository could not be opened or its maintenance record could not be written", req.Domain)
	}

	out := RepositoryMaintenanceRun{
		Domain:              req.Domain,
		Mode:                string(run.Result.Mode),
		Attempted:           run.Result.Attempted,
		Ran:                 run.Result.Ran,
		Reason:              run.Result.Reason,
		StartedAt:           run.Result.StartedAt,
		Duration:            run.Result.Duration,
		PhysicalBytesBefore: run.Result.PhysicalBytesBefore,
		PhysicalBytesAfter:  run.Result.PhysicalBytesAfter,
		ReclaimedBytes:      run.Result.Reclaimed,
		Maintenance:         toRepositoryMaintenance(b.state.Load().inner.Config, req.Domain, run.State),
	}
	if err != nil {
		out.Failed = true
		out.Reason = "the maintenance window failed. No snapshot was deleted and no restore point was affected; the failure is recorded, the alert is raised, and the scheduled window retries after the backoff"
	}

	return out, nil
}

func (b *BackupService) runMaintenanceTicks(ctx context.Context) {
	for {
		b.tickMaintenance(ctx)

		timer := time.NewTimer(5 * time.Minute)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (b *BackupService) tickMaintenance(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			b.logger.Error(context.Background(), "maintenance-tick-panic", fmt.Errorf("recovered panic: %v", r))
		}
	}()

	b.state.Load().inner.MaintainRepositories(ctx)
}
