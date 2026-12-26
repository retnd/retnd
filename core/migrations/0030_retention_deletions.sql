CREATE TABLE retention_deletions (
    id           INTEGER PRIMARY KEY,
    artifact_id  INTEGER NOT NULL REFERENCES artifacts (id),
    medium       TEXT NOT NULL,
    location     TEXT NOT NULL,
    operation_id TEXT NOT NULL DEFAULT '',
    decided_at   TEXT NOT NULL,
    removed_at   TEXT
);

CREATE INDEX idx_retention_deletions_copy ON retention_deletions (artifact_id, medium, id);
