package app

import (
	"context"
	"fmt"
	"os"

	"github.com/retnd/retnd/core/internal/backupengine/source"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/snapshotlifecycle"
	"github.com/retnd/retnd/core/internal/snapshotmemory"
	"github.com/retnd/retnd/core/internal/transport"
)

func (s *Service) warnWhenMemoryIsShort(
	ctx context.Context,
	catalog snapshotlifecycle.Catalog,
	adapter *source.Adapter,
	src transport.Source,
	bs config.BackupSet,
) string {
	root := s.MachineRoot
	if root == nil {
		root = os.DirFS("/")
	}

	limit, known := snapshotmemory.ReadLimit(root)
	if !known {
		return ""
	}

	fits := snapshotmemory.Capacity(limit.Bytes)
	if bs.MaxEntries > 0 && int64(bs.MaxEntries) <= fits {
		return ""
	}

	entries, recorded, err := lastRecordedEntries(ctx, catalog, bs)
	if err != nil {
		return ""
	}

	howMany := "about"
	if !recorded {
		howMany = "at least"
		if entries, err = adapter.CountEntries(ctx, src, fits); err != nil {
			return ""
		}
	}

	if entries <= fits {
		return ""
	}

	const mib = float64(1 << 20)
	estimate := snapshotmemory.Estimate(entries)
	warning := fmt.Sprintf(
		"this run may not fit in memory: the source holds %s %d files and directories, which needs about %.1f MiB, and %s allows %.1f MiB. The run starts anyway and the kernel may kill it. Raise the memory limit, leave directories out with exclude_paths, split the backup set, or set max_entries to stop a run that is too large",
		howMany, entries, float64(estimate)/mib, limit.Source, float64(limit.Bytes)/mib)
	s.logger().SnapshotMemoryWarning(ctx, bs.ID.String(), warning, entries, estimate, limit.Bytes, limit.Source)

	return warning
}

func lastRecordedEntries(ctx context.Context, catalog snapshotlifecycle.Catalog, bs config.BackupSet) (int64, bool, error) {
	runs, err := catalog.ListSnapshotRuns(ctx, snapshotLineage(bs), snapshotlifecycle.DefaultHistoryLimit)
	if err != nil {
		return 0, false, err //nolint:wrapcheck // the caller only asks whether there is a figure.
	}

	for _, run := range runs {
		if run.Files != nil && run.Directories != nil {
			return *run.Files + max(0, *run.Directories-1), true, nil
		}
	}

	return 0, false, nil
}
