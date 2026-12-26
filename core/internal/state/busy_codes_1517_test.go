package state

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	sqlitedriver "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

func TestOnlyAPlainBusyIsCalledAnotherConnectionOrProcess_1517(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "locked.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if _, err := conn.ExecContext(ctx, "CREATE TABLE t(x); INSERT INTO t VALUES (1)"); err != nil {
		t.Fatal(err)
	}
	rows, err := conn.QueryContext(ctx, "SELECT x FROM t")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	_, dropErr := conn.ExecContext(ctx, "DROP TABLE t")
	var sqliteErr *sqlitedriver.Error
	if !errors.As(dropErr, &sqliteErr) || sqliteErr.Code() != sqlite3.SQLITE_LOCKED {
		t.Fatalf("dropping a table under the connection's own open cursor = %v, want SQLITE_LOCKED", dropErr)
	}
	if errors.Is(translateBusy(dropErr), ErrHeldByAnotherProcess) {
		t.Fatal("a table locked by the connection's own cursor was reported as held by another process")
	}
}
