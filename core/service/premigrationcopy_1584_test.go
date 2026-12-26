// Issue #1584: a migration that succeeds leaves the journal as it was before
// it on disk, in a sibling directory, so an operator who upgraded by pulling
// an image (no installer, so no archive) still has a way back.
//
// These drive OpenConfigAndJournal, the real start, against real SQLite files.
// What they pin is the safety envelope as much as the happy path: the copy is
// private, it never costs a migration its success, it is capped and pruned
// oldest first without ever touching the newest copy or one the engine did not
// make, and a start that migrates nothing leaves nothing behind.
package service

import (
	"bytes"
	"context"
	"database/sql"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"

	"github.com/retnd/retnd/core/internal/state"
)

var retainedCopyName = regexp.MustCompile(`^pre-migration-\d{8}T\d{6}Z-schema(\d+)(-\d+)?$`)

// seedJournalBeforeMigration23 builds a journal at the schema the last release
// shipped: a fully migrated one with migration 0023 un-applied, which is the
// shape of a real upgrade (0023 rebuilds artifacts and is safe to run again
// over a table that already admits RETIRED). It returns the db path.
func seedJournalBeforeMigration23(t *testing.T, dir string) string {
	t.Helper()
	dbPath := filepath.Join(dir, "state.db")
	journal, err := state.Open(context.Background(), dbPath)
	if err != nil {
		t.Fatalf("state.Open (seed): %v", err)
	}
	if err := journal.Close(); err != nil {
		t.Fatalf("close seed journal: %v", err)
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open %s: %v", dbPath, err)
	}
	defer db.Close()
	for _, stmt := range []string{
		"DROP TABLE retention_deletions",
		"DROP TABLE snapshot_reads",
		"DROP TABLE drive_readings",
		"DROP TABLE local_content_checks",
		"DELETE FROM schema_migrations WHERE version = 24",
		"DROP TABLE artifact_retirements",
		"DROP TABLE scrub_budget_ledger",
		"DROP TABLE IF EXISTS move_destination_claims",
		"DELETE FROM schema_migrations WHERE version >= 23",
		"PRAGMA wal_checkpoint(TRUNCATE)",
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("rewind to before 0023 (%s): %v", stmt, err)
		}
	}
	return dbPath
}

func startAndClose(t *testing.T, dir, dbPath string) error {
	t.Helper()
	_, journal, release, err := OpenConfigAndJournal(context.Background(), writeConfigFileFor(t, dir, dbPath))
	if err != nil {
		return err
	}
	_ = journal.Close()
	_ = release()
	return nil
}

func retainedCopies(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir %s: %v", dir, err)
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && (strings.HasPrefix(e.Name(), "pre-migration-") || strings.HasPrefix(e.Name(), ".pre-migration-")) {
			out = append(out, e.Name())
		}
	}
	return out
}

// seedRetainedCopy plants a copy the way the engine writes one: a directory
// named for when and from which schema, holding a MANIFEST and the journal.
func seedRetainedCopy(t *testing.T, dir, name string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.Mkdir(p, 0o700); err != nil {
		t.Fatalf("Mkdir %s: %v", p, err)
	}
	for _, f := range []string{"MANIFEST", "state.db"} {
		if err := os.WriteFile(filepath.Join(p, f), []byte("old "+name), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
	}
}

func containsString(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func TestIssue1584_SuccessfulMigrationKeepsAPrivateCopyOfTheOldJournal(t *testing.T) {
	dir := t.TempDir()
	dbPath := seedJournalBeforeMigration23(t, dir)
	before, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatalf("read before: %v", err)
	}
	oldUmask := syscall.Umask(0)
	defer syscall.Umask(oldUmask)
	logs := captureLog(t)

	if err := startAndClose(t, dir, dbPath); err != nil {
		t.Fatalf("start that migrates: %v", err)
	}

	copies := retainedCopies(t, dir)
	if len(copies) != 1 || !retainedCopyName.MatchString(copies[0]) {
		t.Fatalf("retained copies = %v, want exactly one named pre-migration-<UTC time>-schema<N>", copies)
	}
	if m := retainedCopyName.FindStringSubmatch(copies[0]); m[1] != "22" {
		t.Errorf("copy is named for schema %s, want 22 (the schema it holds)", m[1])
	}
	cdir := filepath.Join(dir, copies[0])
	if fi, err := os.Stat(cdir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("copy directory mode = %v (err %v), want 0700", fi.Mode().Perm(), err)
	}
	got, err := os.ReadFile(filepath.Join(cdir, "state.db"))
	if err != nil {
		t.Fatalf("copy has no state.db: %v", err)
	}
	if !bytes.Equal(got, before) {
		t.Error("the copied state.db differs from the journal as it was before the migration")
	}
	entries, _ := os.ReadDir(cdir)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
		if fi, _ := e.Info(); fi.Mode().Perm() != 0o600 {
			t.Errorf("%s mode = %v, want 0600", e.Name(), fi.Mode().Perm())
		}
		if e.Name() == "state.db-shm" {
			t.Error("the copy carries -shm, which is derived and which restore never writes back")
		}
	}
	if !containsString(names, "MANIFEST") {
		t.Errorf("copy holds %v, want a MANIFEST saying what it is and how to put it back", names)
	}
	if !strings.Contains(logs.String(), copies[0]) {
		t.Errorf("the log never says where the copy went (%s):\n%s", copies[0], logs.String())
	}

	// A human restores this by hand, so it has to be a real journal at the old schema.
	scratch := filepath.Join(t.TempDir(), "state.db")
	if err := os.WriteFile(scratch, got, 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", scratch)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var v int
	if err := db.QueryRow("SELECT MAX(version) FROM schema_migrations").Scan(&v); err != nil || v != 22 {
		t.Errorf("copied journal max schema = %d (err %v), want 22", v, err)
	}
}

func TestIssue1584_NothingMigratedMeansNothingKept(t *testing.T) {
	t.Run("fresh deployment", func(t *testing.T) {
		dir := t.TempDir()
		if err := startAndClose(t, dir, filepath.Join(dir, "state.db")); err != nil {
			t.Fatal(err)
		}
		if c := retainedCopies(t, dir); len(c) != 0 {
			t.Errorf("a first-ever start kept %v: there was no journal to keep", c)
		}
	})
	t.Run("ordinary restart", func(t *testing.T) {
		dir := t.TempDir()
		dbPath := filepath.Join(dir, "state.db")
		if err := startAndClose(t, dir, dbPath); err != nil {
			t.Fatal(err)
		}
		if err := startAndClose(t, dir, dbPath); err != nil {
			t.Fatal(err)
		}
		if c := retainedCopies(t, dir); len(c) != 0 {
			t.Errorf("a start with nothing pending kept %v", c)
		}
	})
	t.Run("refusal", func(t *testing.T) {
		dir := t.TempDir()
		dbPath := seedJournalBeforeMigration23(t, dir)
		seedFutureSchemaVersion(t, dbPath)
		if err := startAndClose(t, dir, dbPath); err == nil {
			t.Fatal("a journal from a newer build started")
		}
		if c := retainedCopies(t, dir); len(c) != 0 {
			t.Errorf("a refused start kept %v: nothing was migrated", c)
		}
	})
}

func TestIssue1584_ADiskTooSmallForTheCopyRefusesTheMigration(t *testing.T) {
	dir := t.TempDir()
	dbPath := seedJournalBeforeMigration23(t, dir)
	defer func(prev func(string) (uint64, bool)) { premigrationFreeBytes = prev }(premigrationFreeBytes)
	premigrationFreeBytes = func(string) (uint64, bool) { return 1, true }
	logs := captureLog(t)

	err := startAndClose(t, dir, dbPath)
	if err == nil || !strings.Contains(err.Error(), "not migrating") {
		t.Fatalf("a disk with no room for the copy let the migration go ahead, or failed another way: %v", err)
	}
	if c := retainedCopies(t, dir); len(c) != 0 {
		t.Errorf("left %v behind on a disk that had no room (a half copy is worse than none)", c)
	}
	if !strings.Contains(logs.String(), "pre-migration") || !strings.Contains(strings.ToLower(logs.String()), "warn") {
		t.Errorf("no warning that the copy was skipped:\n%s", logs.String())
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var v int
	if err := db.QueryRow("SELECT MAX(version) FROM schema_migrations").Scan(&v); err != nil || v >= 23 {
		t.Errorf("journal max schema = %d (err %v), want it left where it was", v, err)
	}
}

func TestIssue1584_TheCapPrunesOldestFirstAndOnlyWhatItMade(t *testing.T) {
	dir := t.TempDir()
	dbPath := seedJournalBeforeMigration23(t, dir)
	old := []string{
		"pre-migration-20250101T000000Z-schema10",
		"pre-migration-20250102T000000Z-schema10",
		"pre-migration-20250103T000000Z-schema10",
		"pre-migration-20250104T000000Z-schema10",
		"pre-migration-20250105T000000Z-schema10",
		"pre-migration-20250106T000000Z-schema10",
	}
	for _, n := range old {
		seedRetainedCopy(t, dir, n)
	}
	// Copies a newer build made (schema above anything this binary knows), a
	// directory with the right name and no MANIFEST, and unrelated neighbours.
	newer := "pre-migration-20240101T000000Z-schema9999"
	seedRetainedCopy(t, dir, newer)
	noManifest := "pre-migration-20230101T000000Z-schema5"
	if err := os.Mkdir(filepath.Join(dir, noManifest), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "pre-migration-notes"), 0o700); err != nil {
		t.Fatal(err)
	}
	logs := captureLog(t)

	if err := startAndClose(t, dir, dbPath); err != nil {
		t.Fatal(err)
	}

	mine := 0
	for _, n := range retainedCopies(t, dir) {
		if n == newer || n == noManifest || n == "pre-migration-notes" {
			continue
		}
		mine++
	}
	if mine != 5 {
		t.Errorf("engine-made copies kept = %d, want the cap of 5 (the new one plus the four newest older ones): %v", mine, retainedCopies(t, dir))
	}
	for _, gone := range old[:2] {
		if _, err := os.Stat(filepath.Join(dir, gone)); err == nil {
			t.Errorf("%s survived: oldest copies go first", gone)
		}
	}
	for _, kept := range append(old[2:], newer, noManifest, "pre-migration-notes") {
		if _, err := os.Stat(filepath.Join(dir, kept)); err != nil {
			t.Errorf("%s was removed (%v): only the oldest copies past the cap may go", kept, err)
		}
	}
	for _, gone := range old[:2] {
		if !strings.Contains(logs.String(), gone) {
			t.Errorf("pruning %s was not logged:\n%s", gone, logs.String())
		}
	}
}

func TestIssue1584_TheNewestCopyIsNeverThePrunedOne(t *testing.T) {
	dir := t.TempDir()
	dbPath := seedJournalBeforeMigration23(t, dir)
	// Five existing copies that all sort AFTER the new one (a clock that went
	// backwards, or a restored directory): the cap is still met by removing
	// the oldest of these, never by removing what was just written.
	for i := 1; i <= 5; i++ {
		seedRetainedCopy(t, dir, "pre-migration-2099010"+string(rune('0'+i))+"T000000Z-schema22")
	}
	if err := startAndClose(t, dir, dbPath); err != nil {
		t.Fatal(err)
	}
	var fresh []string
	for _, n := range retainedCopies(t, dir) {
		if !strings.HasPrefix(n, "pre-migration-2099") {
			fresh = append(fresh, n)
		}
	}
	if len(fresh) != 1 {
		t.Fatalf("the copy just written was pruned: %v", retainedCopies(t, dir))
	}
}

func TestIssue1584_AnInterruptedStartsHalfCopyIsSweptAndOnlyThat(t *testing.T) {
	dir := t.TempDir()
	dbPath := seedJournalBeforeMigration23(t, dir)
	stale := filepath.Join(dir, ".pre-migration-123456789")
	if err := os.Mkdir(stale, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stale, "state.db"), []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(dir, ".pre-migration-notes")
	if err := os.Mkdir(foreign, 0o700); err != nil {
		t.Fatal(err)
	}
	logs := captureLog(t)

	if err := startAndClose(t, dir, dbPath); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); err == nil {
		t.Error("the half-written copy from an interrupted start is still there")
	}
	if _, err := os.Stat(foreign); err != nil {
		t.Errorf("a dot-directory that is not the engine's name was removed: %v", err)
	}
	if !strings.Contains(logs.String(), stale) {
		t.Errorf("the sweep did not log the path it removed:\n%s", logs.String())
	}
	if c := retainedCopies(t, dir); len(c) != 2 { // the new copy and the foreign directory
		t.Errorf("entries = %v, want the new copy and the foreign directory only", c)
	}
}

func TestIssue1584_ASymlinkNamedLikeACopyIsNeitherFollowedNorPruned(t *testing.T) {
	dir := t.TempDir()
	dbPath := seedJournalBeforeMigration23(t, dir)
	target := t.TempDir()
	if err := os.WriteFile(filepath.Join(target, "MANIFEST"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "keep.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "pre-migration-20200101T000000Z-schema1")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	// Enough real, older copies to force pruning past the cap.
	for i := 1; i <= 5; i++ {
		seedRetainedCopy(t, dir, "pre-migration-2025010"+string(rune('0'+i))+"T000000Z-schema10")
	}
	if err := startAndClose(t, dir, dbPath); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(link); err != nil {
		t.Errorf("the symlink was removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "keep.txt")); err != nil {
		t.Errorf("pruning followed the symlink into its target: %v", err)
	}
}

// A journal left with committed rows still in its -wal (a process that died, or
// a crash image) must come out as a faithful copy: db plus -wal, no -shm, that
// passes integrity_check and holds the rows.
func TestIssue1584_AJournalWithAnUncheckpointedWALIsCopiedFaithfully(t *testing.T) {
	src := t.TempDir()
	seedJournalBeforeMigration23(t, src)
	srcDB := filepath.Join(src, "state.db")
	live, err := sql.Open("sqlite", srcDB)
	if err != nil {
		t.Fatal(err)
	}
	live.SetMaxOpenConns(1)
	for _, stmt := range []string{
		"PRAGMA journal_mode=WAL", "PRAGMA wal_autocheckpoint=0",
		"CREATE TABLE crash_marker (n INTEGER)", "INSERT INTO crash_marker VALUES (42)",
	} {
		if _, err := live.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	dir := t.TempDir()
	for _, f := range []string{"state.db", "state.db-wal"} {
		b, err := os.ReadFile(filepath.Join(src, f))
		if err != nil {
			t.Fatalf("crash image needs %s: %v", f, err)
		}
		if err := os.WriteFile(filepath.Join(dir, f), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	_ = live.Close()
	if fi, _ := os.Stat(filepath.Join(dir, "state.db-wal")); fi == nil || fi.Size() == 0 {
		t.Fatal("the crash image has no WAL content, so this test proves nothing")
	}

	if err := startAndClose(t, dir, filepath.Join(dir, "state.db")); err != nil {
		t.Fatal(err)
	}
	copies := retainedCopies(t, dir)
	if len(copies) != 1 {
		t.Fatalf("copies = %v, want one", copies)
	}
	cdir := filepath.Join(dir, copies[0])
	if _, err := os.Stat(filepath.Join(cdir, "state.db-shm")); err == nil {
		t.Error("the copy carries -shm")
	}
	scratch := t.TempDir()
	for _, f := range []string{"state.db", "state.db-wal"} {
		if b, err := os.ReadFile(filepath.Join(cdir, f)); err == nil {
			if err := os.WriteFile(filepath.Join(scratch, f), b, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	db, err := sql.Open("sqlite", filepath.Join(scratch, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var ok string
	var n, v int
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&ok); err != nil || ok != "ok" {
		t.Errorf("integrity_check = %q (%v)", ok, err)
	}
	if err := db.QueryRow("SELECT n FROM crash_marker").Scan(&n); err != nil || n != 42 {
		t.Errorf("the row that lived only in the WAL = %d (%v), want 42: the copy lost committed data", n, err)
	}
	if err := db.QueryRow("SELECT MAX(version) FROM schema_migrations").Scan(&v); err != nil || v != 22 {
		t.Errorf("copied schema = %d (%v), want 22", v, err)
	}
}

func TestIssue1584_RoomForTheCopyButNotForTwiceRefusesTheMigrationAndLogsIt(t *testing.T) {
	dir := t.TempDir()
	dbPath := seedJournalBeforeMigration23(t, dir)
	// A journal well over the 1 MiB floor, so "twice over" and "plus 1 MiB"
	// give different answers.
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		"CREATE TABLE pad (b BLOB)", "INSERT INTO pad VALUES (zeroblob(3000000))", "PRAGMA wal_checkpoint(TRUNCATE)",
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	_ = db.Close()
	fi, err := os.Stat(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	// Room for the copy plus the 1 MiB floor, but not for the copy twice.
	defer func(prev func(string) (uint64, bool)) { premigrationFreeBytes = prev }(premigrationFreeBytes)
	premigrationFreeBytes = func(string) (uint64, bool) { return uint64(fi.Size())*2 - 1, true }
	logs := captureLog(t)

	if err := startAndClose(t, dir, dbPath); err == nil || !strings.Contains(err.Error(), "not migrating") {
		t.Fatalf("a tight disk let the migration go ahead, or failed another way: %v", err)
	}
	if c := retainedCopies(t, dir); len(c) != 0 {
		t.Errorf("kept %v on a disk without room for the copy twice over", c)
	}
	if !strings.Contains(logs.String(), "migration is refused") {
		t.Errorf("the refusal was not logged:\n%s", logs.String())
	}
}
