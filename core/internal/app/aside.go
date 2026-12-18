package app

import (
	"context"
	"errors"
	"time"

	"github.com/retnd/retnd/core/internal/model"
)

type RetryOptions struct {
	MoveCopyAside bool
}

const AckMoveCopyAside = "move_copy_aside"

const AsideDirName = ".aside"

var ErrAsideFileNotFound = errors.New("app: no such file in the backup set's aside directory")

type AsideFile struct {
	Set     model.BackupSetID
	Name    string
	Path    string
	Bytes   int64
	MovedAt time.Time
}

func (s *Service) ListAsideFiles(ctx context.Context, set model.BackupSetID) ([]AsideFile, error) {
	return nil, nil
}

func (s *Service) RemoveAsideFile(ctx context.Context, set model.BackupSetID, name string) error {
	return nil
}
