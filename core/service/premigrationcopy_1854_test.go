package service

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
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

func TestIssue1707_AFailedMigrationPutsTheJournalBackAndDropsTheCopy(t *testing.T) {
	dir := t.TempDir()
	dbPath := seedJournalBeforeMigration23(t, dir)
	before, _ := os.ReadFile(dbPath)
	defer func(prev func(context.Context, string) (*state.Journal, error)) { openJournal = prev }(openJournal)
	openJournal = func(ctx context.Context, path string) (*state.Journal, error) {
		if err := os.WriteFile(path, []byte("half a migration"), 0o600); err != nil {
			t.Fatal(err)
		}
		return nil, errors.New("migration 23 broke")
	}

	if err := startAndClose(t, dir, dbPath); err == nil {
		t.Fatal("the start reported success")
	}
	after, _ := os.ReadFile(dbPath)
	if !bytes.Equal(before, after) {
		t.Error("the journal was not put back as it was")
	}
	if copies := retainedCopies(t, dir); len(copies) != 0 {
		t.Errorf("a migration that did not happen left %v", copies)
	}
}

func TestIssue1707_AFailedRestoreKeepsTheCopy(t *testing.T) {
	dir := t.TempDir()
	dbPath := seedJournalBeforeMigration23(t, dir)
	defer func(prev func(context.Context, string) (*state.Journal, error)) { openJournal = prev }(openJournal)
	openJournal = func(ctx context.Context, path string) (*state.Journal, error) {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
		return nil, errors.New("migration 23 broke")
	}

	err := startAndClose(t, dir, dbPath)
	if err == nil || !strings.Contains(err.Error(), "restoring the pre-migration snapshot also failed") {
		t.Fatalf("err = %v, want the failed restore named", err)
	}
	copies := retainedCopies(t, dir)
	if len(copies) != 1 {
		t.Fatalf("copies = %v, want the one copy kept because the restore failed", copies)
	}
	if _, err := os.Stat(filepath.Join(dir, copies[0], "state.db")); err != nil {
		t.Errorf("the kept copy has no journal: %v", err)
	}
}

func TestIssue1707_AStopBetweenTheRestoreAndTheDiscardLeavesTheOldJournal(t *testing.T) {
	dir := t.TempDir()
	dbPath := seedJournalBeforeMigration23(t, dir)
	before, err := state.AppliedSchemaVersion(context.Background(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func(prev func(context.Context, string) (*state.Journal, error)) { openJournal = prev }(openJournal)
	openJournal = func(ctx context.Context, path string) (*state.Journal, error) {
		if err := os.WriteFile(path, []byte("half a migration"), 0o600); err != nil {
			t.Fatal(err)
		}
		return nil, errors.New("migration 23 broke")
	}
	defer func(prev func(string) error) { removeCopy = prev }(removeCopy)
	removeCopy = func(string) error { panic("stopped between the restore and the discard") }

	func() {
		defer func() { _ = recover() }()
		_ = startAndClose(t, dir, dbPath)
	}()

	after, err := state.AppliedSchemaVersion(context.Background(), dbPath)
	if err != nil {
		t.Fatalf("the journal does not open after the stop: %v", err)
	}
	if after != before {
		t.Errorf("the journal is at schema %d after the stop, want %d", after, before)
	}
}

func TestIssue1707_ACrashLoopKeepsTheOldestSchemaCopyAndStaysUnderTheCap(t *testing.T) {
	dir := t.TempDir()
	seedRetainedCopy(t, dir, "pre-migration-20260101T000000Z-schema21")
	for i := 1; i <= 8; i++ {
		seedRetainedCopy(t, dir, fmt.Sprintf("pre-migration-20260201T0000%02dZ-schema23", i))
	}
	pruneRetainedCopies(context.Background(), dir, "pre-migration-20260201T000008Z-schema23")

	got := retainedCopies(t, dir)
	if len(got) != retainedCopyCap {
		t.Errorf("copies = %v, want %d", got, retainedCopyCap)
	}
	if !slices.Contains(got, "pre-migration-20260101T000000Z-schema21") {
		t.Errorf("the only copy of schema 21 was pushed out: %v", got)
	}
	if !slices.Contains(got, "pre-migration-20260201T000008Z-schema23") {
		t.Errorf("the newest copy was pruned: %v", got)
	}
}

func TestIssue1707_ACopyThatDoesNotOpenIsNotKept(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "state.db")
	if err := os.WriteFile(dbPath, bytes.Repeat([]byte("not a journal "), 400), 0o600); err != nil {
		t.Fatal(err)
	}
	snap, err := snapshotSQLite(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	kept := retainPreMigrationCopy(context.Background(), dbPath, 22, snap)
	if kept.Problem == "" {
		t.Fatalf("kept %s, a copy that does not open", kept.Path)
	}
	if copies := retainedCopies(t, dir); len(copies) != 0 {
		t.Errorf("left %v behind", copies)
	}
}

func TestIssue1707_CheckRefusesAJournalWhoseMigrationChecksumIsWrong(t *testing.T) {
	dir := t.TempDir()
	dbPath := seedJournalBeforeMigration23(t, dir)
	configPath := writeConfigFileFor(t, dir, dbPath)
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE schema_migrations SET checksum = 'wrong' WHERE version = 1"); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	_, err = app.Check(context.Background(), configPath)
	if !errors.Is(err, state.ErrSchemaDrift) {
		t.Fatalf("Check = %v, want a schema drift refusal", err)
	}
}

func TestIssue1707_ARefusedMigrationSaysItWasRefused(t *testing.T) {
	defer func(prev func(string) (uint64, bool)) { premigrationFreeBytes = prev }(premigrationFreeBytes)
	premigrationFreeBytes = func(string) (uint64, bool) { return 1, true }
	dir := t.TempDir()
	dbPath := seedJournalBeforeMigration23(t, dir)
	logs := captureLog(t)

	if err := startAndClose(t, dir, dbPath); err == nil {
		t.Fatal("the start migrated a journal it could not keep a copy of")
	}
	if strings.Contains(logs.String(), "succeeded") || !strings.Contains(logs.String(), "migration is refused") {
		t.Errorf("the log does not say the migration was refused:\n%s", logs.String())
	}
}

func TestIssue1707_CheckingTheCopyLeavesTheCopyAsItWasWritten(t *testing.T) {
	dir := t.TempDir()
	dbPath := seedJournalBeforeMigration23(t, dir)
	snap, err := snapshotSQLite(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	kept := retainPreMigrationCopy(context.Background(), dbPath, 22, snap)
	if kept.Problem != "" {
		t.Fatal(kept.Problem)
	}
	entries, err := os.ReadDir(kept.Path)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(kept.Path, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if want, ok := snap.content[filepath.Join(dir, e.Name())]; ok && !bytes.Equal(raw, want) {
			t.Errorf("%s in the copy differs from the journal it was taken from", e.Name())
		}
		if strings.HasSuffix(e.Name(), "-shm") {
			t.Errorf("the check left %s in the copy", e.Name())
		}
	}
	if leftovers, _ := filepath.Glob(filepath.Join(dir, ".pre-migration-*")); len(leftovers) != 0 {
		t.Errorf("the check left %v behind", leftovers)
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
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || allowed[rel] {
			return nil
		}
		if opensTheJournal(t, path) {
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

func opensTheJournal(t *testing.T, path string) bool {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	alias := ""
	for _, imp := range file.Imports {
		if strings.Trim(imp.Path.Value, "\"") != "github.com/retnd/retnd/core/internal/state" {
			continue
		}
		alias = "state"
		if imp.Name != nil {
			alias = imp.Name.Name
		}
	}
	if alias == "" {
		return false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return regexp.MustCompile(`\b` + regexp.QuoteMeta(alias) + `\s*\.\s*Open\b`).Match(raw)
}

func TestIssue1707_TheGuardSeesAnAliasedImport(t *testing.T) {
	dir := t.TempDir()
	src := "package x\n\nimport st \"github.com/retnd/retnd/core/internal/state\"\n\nvar _ = st.Open\n"
	if err := os.WriteFile(filepath.Join(dir, "x.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	if !opensTheJournal(t, filepath.Join(dir, "x.go")) {
		t.Fatal("the guard does not see st.Open")
	}
}
