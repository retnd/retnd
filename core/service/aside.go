package service

import (
	"context"
	"errors"
	"time"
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
	return nil, nil
}

func (b *BackupService) RemoveAsideFile(ctx context.Context, setID, name string) error {
	return nil
}
