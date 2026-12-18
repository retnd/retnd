package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/retnd/retnd/core/internal/app"
	"github.com/retnd/retnd/core/internal/model"
)

var ErrAsideFileNotFound = errors.New("service: no such file in the backup set's aside directory")

type AsideFile struct {
	BackupSetID string
	Name        string
	Path        string
	Bytes       int64
	MovedAt     time.Time
}

func (b *BackupService) ListAsideFiles(ctx context.Context, setID string) ([]AsideFile, error) {
	set, err := model.ParseBackupSetID(setID)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrBackupSetNotFound, setID)
	}
	files, err := b.state.Load().inner.ListAsideFiles(ctx, set)
	if err != nil {
		return nil, asideError(err, setID)
	}
	out := make([]AsideFile, 0, len(files))
	for _, f := range files {
		out = append(out, AsideFile{BackupSetID: f.Set.String(), Name: f.Name, Path: f.Path, Bytes: f.Bytes, MovedAt: f.MovedAt})
	}
	return out, nil
}

func (b *BackupService) RemoveAsideFile(ctx context.Context, setID, name string) error {
	set, err := model.ParseBackupSetID(setID)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrBackupSetNotFound, setID)
	}
	return asideError(b.state.Load().inner.RemoveAsideFile(ctx, set, name), setID)
}

func asideError(err error, setID string) error {
	switch {
	case err == nil:
		return nil
	case isUnconfiguredSet(err):
		return fmt.Errorf("%w: %s", ErrBackupSetNotFound, setID)
	case errors.Is(err, app.ErrAsideFileNotFound):
		return fmt.Errorf("%w: %v", ErrAsideFileNotFound, err)
	case errors.Is(err, app.ErrInvalidAsideName):
		return fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}
	return fmt.Errorf("service: aside files of %s: %w", setID, err)
}
