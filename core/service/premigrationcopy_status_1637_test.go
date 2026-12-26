package service

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func openAfterRewind(t *testing.T) (*BackupService, string) {
	t.Helper()
	dir := t.TempDir()
	dbPath := seedJournalBeforeMigration23(t, dir)
	svc, cleanup, err := Open(context.Background(), writeConfigFileFor(t, dir, dbPath))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = cleanup() })
	return svc, dir
}

func TestIssue1637_AKeptCopyIsReportedWithItsPath(t *testing.T) {
	svc, dir := openAfterRewind(t)

	report, err := svc.Health(context.Background())
	if err != nil {
		t.Fatalf("Health: %v", err)
	}
	copies := retainedCopies(t, dir)
	if len(copies) != 1 {
		t.Fatalf("copies on disk = %v, want exactly one", copies)
	}
	if want := filepath.Join(dir, copies[0]); report.PreMigrationCopyPath != want {
		t.Errorf("PreMigrationCopyPath = %q, want %q", report.PreMigrationCopyPath, want)
	}
	if report.PreMigrationCopyProblem != "" {
		t.Errorf("PreMigrationCopyProblem = %q, want empty for a copy that was kept", report.PreMigrationCopyProblem)
	}
}

func TestIssue1637_ACopyThatCannotBeKeptIsAReasonNotToMigrate(t *testing.T) {
	defer func(prev func(string) (uint64, bool)) { premigrationFreeBytes = prev }(premigrationFreeBytes)
	premigrationFreeBytes = func(string) (uint64, bool) { return 1, true }

	dir := t.TempDir()
	dbPath := seedJournalBeforeMigration23(t, dir)
	_, cleanup, err := Open(context.Background(), writeConfigFileFor(t, dir, dbPath))
	if err == nil {
		_ = cleanup()
		t.Fatal("Open migrated a journal it could not keep a copy of")
	}
	if !strings.Contains(err.Error(), "free space") {
		t.Errorf("the refusal = %q, want a sentence that says there was not enough free space", err)
	}
	if got := retainedCopies(t, dir); len(got) != 0 {
		t.Errorf("copies on disk = %v, want none when there was no room", got)
	}
}

func TestIssue1637_AStartThatMigratedNothingReportsNothing(t *testing.T) {
	dir := t.TempDir()
	dbPath := seedJournalBeforeMigration23(t, dir)
	configPath := writeConfigFileFor(t, dir, dbPath)
	_, cleanupFirst, err := Open(context.Background(), configPath)
	if err != nil {
		t.Fatalf("Open (migrating): %v", err)
	}
	if err := cleanupFirst(); err != nil {
		t.Fatalf("close: %v", err)
	}

	svc, cleanup, err := Open(context.Background(), configPath)
	if err != nil {
		t.Fatalf("Open (ordinary): %v", err)
	}
	defer func() { _ = cleanup() }()
	report, err := svc.Health(context.Background())
	if err != nil {
		t.Fatalf("Health: %v", err)
	}
	if report.PreMigrationCopyPath != "" || report.PreMigrationCopyProblem != "" {
		t.Errorf("an ordinary start reports path %q and problem %q, want neither", report.PreMigrationCopyPath, report.PreMigrationCopyProblem)
	}
}
