package service

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/retnd/retnd/core/internal/app"
	"github.com/retnd/retnd/core/internal/state"
)

func TestIssue1707_CheckFirstThenTheStartStillKeepsTheCopy(t *testing.T) {
	dir := t.TempDir()
	dbPath := seedJournalBeforeMigration23(t, dir)
	configPath := writeConfigFileFor(t, dir, dbPath)
	before, err := state.AppliedSchemaVersion(context.Background(), dbPath)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := app.Check(context.Background(), configPath); err != nil {
		t.Fatalf("Check: %v", err)
	}
	after, err := state.AppliedSchemaVersion(context.Background(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Fatalf("Check migrated the journal from schema %d to %d and kept no copy of it", before, after)
	}

	if err := startAndClose(t, dir, dbPath); err != nil {
		t.Fatalf("the start after Check: %v", err)
	}
	copies := retainedCopies(t, dir)
	if len(copies) != 1 {
		t.Fatalf("copies after Check and then a start = %v, want exactly one", copies)
	}
	if m := retainedCopyName.FindStringSubmatch(copies[0]); m == nil || m[1] != strconv.Itoa(before) {
		t.Errorf("copy %q is not named for schema %d", copies[0], before)
	}
}

func TestIssue1707_TwoStartsAtOnceKeepOneCopy(t *testing.T) {
	dir := t.TempDir()
	dbPath := seedJournalBeforeMigration23(t, dir)
	configPath := writeConfigFileFor(t, dir, dbPath)

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, journal, release, err := OpenConfigAndJournal(context.Background(), configPath)
			if err != nil {
				errs[i] = err
				return
			}
			_ = journal.Close()
			_ = release()
		}()
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Errorf("start %d: %v", i, err)
		}
	}
	if copies := retainedCopies(t, dir); len(copies) != 1 {
		t.Errorf("two starts at once left %v, want exactly one copy", copies)
	}
}

func TestIssue1707_ARefusedMigrationLeavesTheJournalAndNoCopy(t *testing.T) {
	defer func(prev func(string) (uint64, bool)) { premigrationFreeBytes = prev }(premigrationFreeBytes)
	premigrationFreeBytes = func(string) (uint64, bool) { return 1, true }
	dir := t.TempDir()
	dbPath := seedJournalBeforeMigration23(t, dir)
	before, err := state.AppliedSchemaVersion(context.Background(), dbPath)
	if err != nil {
		t.Fatal(err)
	}

	if err := startAndClose(t, dir, dbPath); err == nil {
		t.Fatal("the start migrated a journal it could not keep a copy of")
	}
	after, err := state.AppliedSchemaVersion(context.Background(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Errorf("the journal went from schema %d to %d on a refused migration", before, after)
	}
	if copies := retainedCopies(t, dir); len(copies) != 0 {
		t.Errorf("a refused migration left %v behind", copies)
	}
}

func TestIssue1707_OnlyTheStartupSequenceAndCheckOpenTheJournal(t *testing.T) {
	allowed := map[string]bool{
		filepath.Join("service", "startup.go"):       true,
		filepath.Join("internal", "app", "check.go"): true,
	}
	var found []string
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel("..", path)
		if d.IsDir() && (rel == "tests" || d.Name() == "node_modules") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(raw), "state.Open(") && !allowed[rel] {
			found = append(found, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 0 {
		t.Errorf("%v call state.Open, which migrates a journal without keeping the pre-migration copy first; go through runStartupSequence", found)
	}
}
