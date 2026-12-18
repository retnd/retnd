package kopia

import (
	"fmt"
	"path/filepath"

	"github.com/kopia/kopia/repo"

	"github.com/retnd/retnd/core/internal/backupengine"
)

func (a *Adapter) PlaceOf(loc backupengine.RepositoryLocation) (backupengine.StoragePlace, error) {
	switch loc.Kind {
	case backupengine.LocationLocal:
		dir, err := localDir(loc)
		if err != nil {
			return backupengine.StoragePlace{}, err
		}

		return backupengine.StoragePlace{Kind: backupengine.LocationLocal, Path: filepath.Clean(dir)}, nil
	case backupengine.LocationS3:
		conn, err := s3ConnectionFor(loc, "")
		if err != nil {
			return backupengine.StoragePlace{}, err
		}

		return s3Place(conn), nil
	default:
		return backupengine.StoragePlace{}, fmt.Errorf("kopia: unsupported repository kind %q", loc.Kind)
	}
}

func (a *Adapter) LastConnected(loc backupengine.RepositoryLocation) (backupengine.StoragePlace, bool) {
	dir, err := stateDir(loc)
	if err != nil {
		return backupengine.StoragePlace{}, false
	}

	lc, err := repo.LoadConfigFromFile(filepath.Join(dir, loc.Domain.String()+".config"))
	if err != nil || lc.Storage == nil {
		return backupengine.StoragePlace{}, false
	}

	if conn, ok := s3Identity(*lc.Storage); ok {
		return s3Place(conn), true
	}

	if path, ok := filesystemPath(*lc.Storage); ok {
		return backupengine.StoragePlace{Kind: backupengine.LocationLocal, Path: filepath.Clean(path)}, true
	}

	return backupengine.StoragePlace{}, false
}

func s3Place(conn s3Connection) backupengine.StoragePlace {
	return backupengine.StoragePlace{
		Kind:     backupengine.LocationS3,
		Endpoint: conn.Endpoint,
		Bucket:   conn.Bucket,
		Prefix:   conn.Prefix,
	}
}
