package e2eproduction_test

import (
	"testing"

	"github.com/retnd/retnd/core/internal/snapshotlifecycle"
)

type epicWRunCounters struct {
	Entries                int64 `json:"entries_scanned"`
	Files                  int64 `json:"files"`
	Directories            int64 `json:"directories"`
	LogicalBytes           int64 `json:"logical_bytes"`
	SourceBytesRead        int64 `json:"source_bytes_read"`
	RepositoryBytesWritten int64 `json:"repository_bytes_written"`
	ContentReusedBytes     int64 `json:"content_reused_bytes"`
}

type epicWResult struct {
	workload                        epicWWorkload
	first                           epicWRunCounters
	second                          epicWRunCounters
	changedFiles                    int
	repositoryBytesAfterFirst       int64
	repositoryBytesAfterSecond      int64
	repositoryBytesAfterMaintenance int64
	retentionDeleted                int
	retentionKept                   int
	maintenanceAttempted            bool
	maintenanceReclaimed            int64
	restoredFiles                   int
	restoredBytes                   int64
}

func countersOf(r snapshotlifecycle.RunResult) epicWRunCounters {
	return epicWRunCounters{
		Entries:                r.Entries,
		Files:                  r.Files,
		Directories:            r.Directories,
		LogicalBytes:           r.LogicalBytes,
		SourceBytesRead:        r.SourceBytesRead,
		RepositoryBytesWritten: r.RepositoryBytesWritten,
		ContentReusedBytes:     r.ContentReusedBytes,
	}
}

func runEpicW(t *testing.T, w epicWWorkload) epicWResult {
	t.Helper()

	return epicWResult{workload: w}
}
