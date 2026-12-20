package app

import (
	"context"
	"errors"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/snapshotlifecycle"
	"github.com/retnd/retnd/core/internal/state"
)

func (s *Service) AdoptRepositorySnapshots(ctx context.Context, sourceName, setName string) (snapshotlifecycle.ReconcileReport, error) {
	bs, err := s.incrementalBackupSet(sourceName, setName)
	if err != nil {
		return snapshotlifecycle.ReconcileReport{}, err
	}

	catalog, ok := s.Journal.(snapshotlifecycle.Catalog)
	if !ok {
		return snapshotlifecycle.ReconcileReport{}, ErrNoSnapshotCatalog
	}

	opened, closeRepository, err := s.openSetRepository(ctx, bs)
	if errors.Is(err, backupengine.ErrRepositoryNotFound) {
		return snapshotlifecycle.ReconcileReport{Set: bs.ID}, nil
	}

	if err != nil {
		return snapshotlifecycle.ReconcileReport{}, err
	}

	defer closeRepository()

	repo, ok := opened.(snapshotlifecycle.Repository)
	if !ok {
		return snapshotlifecycle.ReconcileReport{}, errors.New("app: this repository cannot store a source tree as one snapshot")
	}

	rec := &snapshotlifecycle.Reconciler{
		Catalog:      catalog,
		Now:          s.now,
		Observer:     s.snapshotObserver(ctx),
		Verification: s.verificationOptions(bs),
	}

	report, err := rec.Adopt(ctx, snapshotlifecycle.ReconcileRequest{
		Set:               bs.ID,
		SetUUID:           snapshotLineage(bs),
		Domain:            bs.Repository.Domain,
		Source:            snapshotSource(bs),
		SourceIdentity:    bs.SourceIdentity,
		Repository:        repo,
		VerificationLevel: bs.VerificationLevel,
	})

	for _, v := range report.Changed() {
		s.logger().SnapshotPhase(ctx, bs.ID.String(), v.RunID, v.SnapshotID, string(v.From), string(v.To), v.Reason,
			v.To == state.PhaseFailed)
	}

	if err != nil {
		s.logger().Error(ctx, "snapshot-adopt", err)
	}

	return report, err
}
