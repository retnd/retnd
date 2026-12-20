package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/obs"
)

var ErrAdoptionPending = errors.New("adoption pending, a run will do it")

func (f *FirstRun) AdoptRepositorySnapshots(ctx context.Context, set BackupSet) error {
	if set.Engine != string(model.EngineKopia) {
		return nil
	}

	svc, closeService, err := OpenWith(context.WithoutCancel(ctx), f.defaults.ConfigPath, OpenOptions{LogTo: f.logTo()})
	if err == nil {
		_, err = svc.state.Load().inner.AdoptRepositorySnapshots(ctx, set.SourceName, set.Name)
		_ = closeService()
	}

	if err == nil {
		return nil
	}

	err = fmt.Errorf("%w: %w", ErrAdoptionPending, err)
	obs.New(f.logTo(), obs.LevelFromEnv()).Event(ctx, obs.LevelWarn, "snapshot_adoption_pending",
		"the first configuration is written, and the restore points its repository already holds are not adopted yet: "+ErrAdoptionPending.Error(),
		slog.String("backup_set", set.ID),
		slog.String("error", err.Error()),
	)

	return err
}
