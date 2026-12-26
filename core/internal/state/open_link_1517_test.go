package state

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestOpenWorksWhenTheStateFolderIsReachedThroughALinkInAParent_1517(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "otherdisk", "state")
	if err := os.MkdirAll(real, 0o700); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(base, "state")
	if err := os.Symlink(real, linked); err != nil {
		t.Fatal(err)
	}
	j, err := Open(context.Background(), filepath.Join(linked, "state.db"))
	if err != nil {
		t.Fatalf("a state folder behind a link in a parent: %v", err)
	}
	_ = j.Close()
}

func TestOpenWorksWhenTheDatabaseFileIsALinkTheRunningUserMade_1517(t *testing.T) {
	base := t.TempDir()
	disk := filepath.Join(base, "otherdisk")
	if err := os.MkdirAll(disk, 0o700); err != nil {
		t.Fatal(err)
	}
	first, err := Open(context.Background(), filepath.Join(disk, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	_ = first.Close()
	stateDir := filepath.Join(base, "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(stateDir, "state.db")
	if err := os.Symlink(filepath.Join(disk, "state.db"), link); err != nil {
		t.Fatal(err)
	}
	j, err := Open(context.Background(), link)
	if err != nil {
		t.Fatalf("a database linked on purpose by the running user: %v", err)
	}
	_ = j.Close()
}

func TestAnOpenBesideAnotherProcessHoldingTheDatabaseSaysSo_1517(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	first, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	_ = first.Close()
	holder, err := sql.Open(driverName, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Close() }()
	holder.SetMaxOpenConns(1)
	if _, err := holder.Exec("PRAGMA locking_mode = EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	if _, err := holder.Exec("BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	_, err = Open(context.Background(), path)
	if !errors.Is(err, ErrHeldByAnotherProcess) {
		t.Fatalf("opening beside a holder = %v, want ErrHeldByAnotherProcess", err)
	}
}

func TestALaterWriteBesideAnotherProcessHoldingTheDatabaseSaysSo_1517(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	j, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = j.Close() }()
	if _, err := j.db.Exec("PRAGMA busy_timeout = 50"); err != nil {
		t.Fatal(err)
	}
	holder, err := sql.Open(driverName, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Close() }()
	holder.SetMaxOpenConns(1)
	if _, err := holder.Exec("BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	_, err = j.db.Exec("CREATE TABLE IF NOT EXISTS held_probe (x INTEGER)")
	if !errors.Is(err, ErrHeldByAnotherProcess) {
		t.Fatalf("a write beside a holder = %v, want ErrHeldByAnotherProcess", err)
	}
	if _, err := PendingMigration(context.Background(), path); err != nil && !errors.Is(err, ErrHeldByAnotherProcess) {
		t.Fatalf("the pending-migrations check beside a holder = %v", err)
	}
}

func TestAPlainTimeoutIsNotCalledAnotherProcess_1517(t *testing.T) {
	if errors.Is(translateBusy(context.DeadlineExceeded), ErrHeldByAnotherProcess) {
		t.Fatal("a deadline was reported as another process holding the database")
	}
}
