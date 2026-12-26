package e2eproduction_test

import "testing"

func TestEpicWBaseline(t *testing.T) {
	for _, w := range epicWWorkloads() {
		t.Run(w.name, func(t *testing.T) {
			res := runEpicW(t, w)

			assertEpicWCountersAddUp(t, res)
			assertEpicWSecondRunReusesContent(t, res)
			assertEpicWRetentionMaintenanceAndRestore(t, res)

			finishEpicWRecord(t, res)
		})
	}
}

func assertEpicWCountersAddUp(t *testing.T, res epicWResult) {
	t.Helper()

	w := res.workload

	for label, c := range map[string]epicWRunCounters{"first": res.first, "second": res.second} {
		if c.Files != int64(w.files()) {
			t.Errorf("the %s run stored %d files; the workload holds %d", label, c.Files, w.files())
		}

		if c.Directories != int64(w.directories()) {
			t.Errorf("the %s run stored %d directories; the workload holds %d", label, c.Directories, w.directories())
		}

		if c.Entries != c.Files {
			t.Errorf("the %s run scanned %d entries but stored %d files, and nothing was skipped", label, c.Entries, c.Files)
		}

		if c.LogicalBytes != w.logicalBytes() {
			t.Errorf("the %s run reports a logical size of %d; the tree holds %d", label, c.LogicalBytes, w.logicalBytes())
		}

		if c.SourceBytesRead != c.LogicalBytes {
			t.Errorf("the %s run read %d bytes off a %d byte tree; every run reads all of it", label, c.SourceBytesRead, c.LogicalBytes)
		}
	}

	if res.first.RepositoryBytesWritten <= 0 {
		t.Errorf("the first run wrote %d bytes into an empty repository", res.first.RepositoryBytesWritten)
	}
}

func assertEpicWSecondRunReusesContent(t *testing.T, res epicWResult) {
	t.Helper()

	w := res.workload

	if res.changedFiles != w.changedFiles() {
		t.Errorf("%d files were changed between the runs; the workload says %d", res.changedFiles, w.changedFiles())
	}

	if res.second.ContentReusedBytes <= 0 {
		t.Errorf("the second run reports %d bytes of reuse over a tree where %d of %d files changed", res.second.ContentReusedBytes, res.changedFiles, w.files())
	}

	unchanged := int64(w.files()-res.changedFiles) * int64(w.fileBytes)
	if res.second.ContentReusedBytes < unchanged/2 {
		t.Errorf("the second run reused %d bytes; the %d unchanged files hold %d", res.second.ContentReusedBytes, w.files()-res.changedFiles, unchanged)
	}

	if res.second.RepositoryBytesWritten*2 >= res.first.RepositoryBytesWritten {
		t.Errorf("the second run wrote %d bytes against the first run's %d after a one per cent change", res.second.RepositoryBytesWritten, res.first.RepositoryBytesWritten)
	}

	if grew := res.repositoryBytesAfterSecond - res.repositoryBytesAfterFirst; grew*2 >= res.repositoryBytesAfterFirst {
		t.Errorf("the repository grew by %d bytes over the second run, from %d", grew, res.repositoryBytesAfterFirst)
	}
}

func assertEpicWRetentionMaintenanceAndRestore(t *testing.T, res epicWResult) {
	t.Helper()

	w := res.workload

	deleted, kept, certain := epicWExpectedRetention(res.firstRun, res.secondRun)

	switch {
	case certain && (res.retentionDeleted != deleted || res.retentionKept != kept):
		t.Errorf("retention over two runs that landed on %s deleted %d and kept %d, want %d and %d", epicWLandedOn(res), res.retentionDeleted, res.retentionKept, deleted, kept)
	case !certain && res.retentionDeleted+res.retentionKept != 2:
		t.Errorf("retention over two runs deleted %d and kept %d, which is not two verdicts", res.retentionDeleted, res.retentionKept)
	}

	if !res.maintenanceAttempted {
		t.Error("the maintenance window was never attempted")
	}

	if res.restoredFiles != w.files() {
		t.Errorf("the restore produced %d files; the workload holds %d", res.restoredFiles, w.files())
	}

	if res.restoredBytes != w.logicalBytes() {
		t.Errorf("the restore produced %d bytes; the workload holds %d", res.restoredBytes, w.logicalBytes())
	}
}
