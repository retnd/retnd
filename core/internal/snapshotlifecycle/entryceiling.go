package snapshotlifecycle

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"

	"github.com/retnd/retnd/core/internal/backupengine"
)

var ErrEntryCeilingExceeded = errors.New("SNAPSHOT_ENTRY_CEILING_EXCEEDED")

type entryCeiling struct {
	limit int64
	seen  atomic.Int64
}

func (c *entryCeiling) refusal() error {
	if c.limit == 0 || c.seen.Load() <= c.limit {
		return nil
	}

	return fmt.Errorf("%w: the source holds more than the %d files and directories max_entries allows, so this run stopped and stored no restore point; earlier restore points are unchanged",
		ErrEntryCeilingExceeded, c.limit)
}

func (c *entryCeiling) over(dir backupengine.SourceDir) backupengine.SourceDir {
	if c.limit == 0 {
		return dir
	}

	return countedDir{dir: dir, ceiling: c}
}

type countedDir struct {
	dir     backupengine.SourceDir
	ceiling *entryCeiling
}

func (d countedDir) Open(ctx context.Context) (backupengine.SourceDirIterator, error) {
	it, err := d.dir.Open(ctx)
	if err != nil {
		return nil, err //nolint:wrapcheck // the source's own refusal, unchanged.
	}

	return countedIterator{SourceDirIterator: it, ceiling: d.ceiling}, nil
}

type countedIterator struct {
	backupengine.SourceDirIterator
	ceiling *entryCeiling
}

func (it countedIterator) Next(ctx context.Context) (backupengine.SourceEntry, bool, error) {
	entry, ok, err := it.SourceDirIterator.Next(ctx)
	if err != nil || !ok {
		return entry, ok, err //nolint:wrapcheck // the source's own answer, unchanged.
	}

	it.ceiling.seen.Add(1)

	if err := it.ceiling.refusal(); err != nil {
		return backupengine.SourceEntry{}, false, err
	}

	if entry.Dir != nil {
		entry.Dir = it.ceiling.over(entry.Dir)
	}

	return entry, true, nil
}
