CREATE TABLE local_content_checks (
    artifact_id         INTEGER NOT NULL REFERENCES artifacts (id) ON DELETE CASCADE,
    path                TEXT NOT NULL,

    dev                 INTEGER NOT NULL DEFAULT 0,
    inode               INTEGER NOT NULL DEFAULT 0,
    size_bytes          INTEGER NOT NULL,
    mtime_ns            INTEGER NOT NULL,
    ctime_ns            INTEGER NOT NULL DEFAULT 0,

    hash_alg            TEXT NOT NULL DEFAULT '',
    hash                TEXT NOT NULL DEFAULT '',
    content_verified_at TEXT,

    generation          INTEGER NOT NULL DEFAULT 1,
    changed_at          TEXT,

    cursor_offset       INTEGER NOT NULL DEFAULT 0,
    cursor_state        BLOB,
    cursor_dev          INTEGER,
    cursor_inode        INTEGER,
    cursor_size_bytes   INTEGER,
    cursor_mtime_ns     INTEGER,
    cursor_ctime_ns     INTEGER,

    PRIMARY KEY (artifact_id, path)
);

CREATE INDEX idx_local_content_checks_changed ON local_content_checks (changed_at) WHERE changed_at IS NOT NULL;
