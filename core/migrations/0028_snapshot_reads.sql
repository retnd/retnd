CREATE TABLE snapshot_reads (
    id             INTEGER PRIMARY KEY,
    run_id         TEXT NOT NULL REFERENCES snapshot_runs (run_id),
    outcome        TEXT NOT NULL CHECK (outcome IN ('good', 'bad', 'incomplete')),
    level          TEXT NOT NULL DEFAULT '',
    started_at_ns  INTEGER NOT NULL,
    finished_at_ns INTEGER NOT NULL,
    bytes_read     INTEGER NOT NULL DEFAULT 0 CHECK (bytes_read >= 0),
    files_read     INTEGER NOT NULL DEFAULT 0 CHECK (files_read >= 0),
    reason         TEXT NOT NULL DEFAULT ''
);

CREATE INDEX idx_snapshot_reads_run ON snapshot_reads (run_id, outcome, finished_at_ns);
