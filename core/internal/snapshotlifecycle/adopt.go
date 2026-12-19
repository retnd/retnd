package snapshotlifecycle

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

const repositoryAdoptionPrefix = "adopted:"

type repositoryListing interface {
	ListRepositorySnapshots(ctx context.Context) ([]backupengine.SnapshotInfo, error)
}

func repositoryAdoptionRunID(domain model.RepositoryDomainID, snapshotID string) string {
	return repositoryAdoptionPrefix + domain.String() + ":" + snapshotID
}

func isRepositoryAdoption(run state.SnapshotRun) bool {
	return strings.HasPrefix(run.RunID, repositoryAdoptionPrefix)
}

func (r *Reconciler) Adopt(ctx context.Context, req ReconcileRequest) (ReconcileReport, error) {
	if r.Catalog == nil {
		return ReconcileReport{}, ErrNoCatalog
	}

	if req.Repository == nil {
		return ReconcileReport{}, ErrNoRepository
	}

	if req.Set.IsZero() || req.SetUUID == "" || req.Domain.IsZero() || req.VerificationLevel == "" {
		return ReconcileReport{}, errors.New(
			"snapshotlifecycle: adopting a repository's snapshots needs the backup set, its durable uuid, the repository domain and the level its points are verified to")
	}

	present, err := r.repositorySnapshots(ctx, req)
	if err != nil {
		return ReconcileReport{}, err
	}

	here, elsewhere, err := r.repositoryPoints(ctx, req)
	if err != nil {
		return ReconcileReport{}, err
	}

	for _, info := range here {
		present[string(info.ID)] = info
	}

	owned, err := r.Catalog.DomainSnapshotIDs(ctx, req.Domain.String())
	if err != nil {
		return ReconcileReport{}, fmt.Errorf(
			"snapshotlifecycle: reading which of repository %s's snapshots this catalog accounts for: %w", req.Domain, err)
	}

	report := ReconcileReport{Set: req.Set}

	report.Verdicts, err = r.adoptRepositoryPoints(ctx, req, here, elsewhere, present, owned)
	if err != nil {
		return report, err
	}

	lkg, err := r.Catalog.LastKnownGoodSnapshot(ctx, req.SetUUID)
	switch {
	case err == nil:
		report.LastKnownGoodRunID = lkg.RunID
	case errors.Is(err, state.ErrSnapshotRunNotFound):
	default:
		return report, fmt.Errorf("snapshotlifecycle: reading %s's last-known-good snapshot: %w", req.Set, err)
	}

	return report, nil
}

func (r *Reconciler) repositoryPoints(ctx context.Context, req ReconcileRequest) (here, elsewhere []backupengine.SnapshotInfo, err error) {
	listing, ok := req.Repository.(repositoryListing)
	if !ok || req.VerificationLevel == "" {
		return nil, nil, nil
	}

	all, err := listing.ListRepositorySnapshots(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("snapshotlifecycle: listing every snapshot repository %s holds: %w", req.Domain, err)
	}

	for _, info := range all {
		if info.Incomplete != "" || info.Tags[backupengine.TagKeyBackupSet] != req.Set.String() {
			continue
		}

		if info.Tags[backupengine.TagKeyDomain] == req.Domain.String() {
			here = append(here, info)
		} else {
			elsewhere = append(elsewhere, info)
		}
	}

	return here, elsewhere, nil
}

func (r *Reconciler) adoptRepositoryPoints(
	ctx context.Context,
	req ReconcileRequest,
	here, elsewhere []backupengine.SnapshotInfo,
	present map[string]backupengine.SnapshotInfo,
	owned map[string]string,
) ([]Verdict, error) {
	var verdicts []Verdict

	for _, info := range elsewhere {
		if _, ours := owned[string(info.ID)]; ours {
			continue
		}

		v, err := r.quarantineBecause(ctx, req, info, fmt.Sprintf(
			"this snapshot is in repository %s and carries backup set %s's tag, but says it was written for repository %q; "+
				"it was not adopted, and it has been quarantined rather than deleted",
			req.Domain, req.Set, info.Tags[backupengine.TagKeyDomain]))
		if err != nil {
			return verdicts, err
		}

		if v != nil {
			owned[string(info.ID)] = v.RunID
			verdicts = append(verdicts, *v)
		}
	}

	prior, err := r.Catalog.LastKnownGoodSnapshot(ctx, req.SetUUID)
	hadPrior := err == nil

	if err != nil && !errors.Is(err, state.ErrSnapshotRunNotFound) {
		return verdicts, fmt.Errorf("snapshotlifecycle: reading %s's last-known-good snapshot: %w", req.Set, err)
	}

	adopted := false

	for _, info := range here {
		if _, ours := owned[string(info.ID)]; ours {
			continue
		}

		more, err := r.adoptRepositoryPoint(ctx, req, info, present, owned)
		verdicts = append(verdicts, more...)

		if err != nil {
			return verdicts, err
		}

		adopted = adopted || len(more) > 0
	}

	if !hadPrior || !adopted {
		return verdicts, nil
	}

	current, err := r.Catalog.LastKnownGoodSnapshot(ctx, req.SetUUID)
	if err != nil || current.RunID == prior.RunID || current.StartedAt.After(prior.StartedAt) {
		return verdicts, nil
	}

	if err := r.Catalog.RepointLastKnownGood(ctx, req.SetUUID, prior.RunID); err != nil {
		return verdicts, fmt.Errorf("snapshotlifecycle: keeping %s's last-known-good snapshot on run %s: %w", req.Set, prior.RunID, err)
	}

	return verdicts, nil
}

func (r *Reconciler) adoptRepositoryPoint(
	ctx context.Context,
	req ReconcileRequest,
	info backupengine.SnapshotInfo,
	present map[string]backupengine.SnapshotInfo,
	owned map[string]string,
) ([]Verdict, error) {
	id := repositoryAdoptionRunID(req.Domain, string(info.ID))

	started := info.Start
	if started.IsZero() {
		started = r.now()
	}

	outcome, err := r.Catalog.BeginSnapshotRun(ctx, state.SnapshotRunRequest{
		RunID:             id,
		IdempotencyKey:    id,
		Set:               req.Set,
		SetUUID:           req.SetUUID,
		Engine:            model.EngineKopia.String(),
		Domain:            req.Domain.String(),
		SourceIdentity:    sourceIdentityOf(req),
		VerificationLevel: string(req.VerificationLevel),
		StartedAt:         started.UTC(),
	})
	if err != nil {
		return nil, fmt.Errorf("snapshotlifecycle: opening a row to adopt snapshot %s: %w", info.ID, err)
	}

	if !outcome.Created {
		return nil, nil
	}

	return r.resumeRepositoryAdoption(ctx, req, outcome.Run, present, owned)
}

func (r *Reconciler) resumeRepositoryAdoption(
	ctx context.Context,
	req ReconcileRequest,
	run state.SnapshotRun,
	present map[string]backupengine.SnapshotInfo,
	owned map[string]string,
) ([]Verdict, error) {
	snapshotID := run.SnapshotID
	if snapshotID == "" {
		snapshotID = strings.TrimPrefix(run.RunID, repositoryAdoptionRunID(req.Domain, ""))
	}

	info, ok := present[snapshotID]
	if !ok {
		return r.finish(ctx, run, state.PhaseFailed, VerdictManifestMissing,
			"the repository no longer holds the snapshot this row was adopting, so there is nothing to verify")
	}

	from := run.Phase
	reason := fmt.Sprintf(
		"adopted from repository %s, where it carries backup set %s's tags; this catalog did not take it, "+
			"so the source pass behind it is not on record here and it is a restore point only once its own verification passes",
		req.Domain, req.Set)

	for _, phase := range []state.SnapshotPhase{state.PhaseSourceScan, state.PhaseSnapshotWrite, state.PhaseManifestCommitted} {
		if run.Phase == phase || Validate(run.Phase, phase) != nil {
			continue
		}

		upd := state.SnapshotRunUpdate{}

		switch phase {
		case state.PhaseSourceScan:
			upd.SnapshotID = new(string(info.ID))
		case state.PhaseManifestCommitted:
			upd.SnapshotID = new(string(info.ID))
			upd.Files = &info.Files
			upd.Directories = &info.Directories
			upd.LogicalBytes = &info.Bytes
			upd.Reason = &reason
		}

		if err := r.move(ctx, &run, phase, upd); err != nil {
			return nil, err
		}

		owned[string(info.ID)] = run.RunID
	}

	verdicts := []Verdict{{
		Kind:       VerdictManifestAdopted,
		RunID:      run.RunID,
		SnapshotID: string(info.ID),
		From:       from,
		To:         state.PhaseManifestCommitted,
		Reason:     reason,
	}}

	more, err := r.resolveUnverified(ctx, req, r.reload(ctx, run.RunID, run), present)

	return append(verdicts, more...), err
}
