CREATE TABLE move_destination_claims (
    move_id    INTEGER PRIMARY KEY REFERENCES placement_moves (id),
    claim_id   TEXT NOT NULL DEFAULT '',
    claimed_at TEXT NOT NULL
);

INSERT INTO move_destination_claims (move_id, claim_id, claimed_at)
SELECT id, '', updated_at
FROM placement_moves
WHERE phase IN ('COPYING', 'COPIED', 'VERIFYING', 'VERIFIED', 'SOURCE_DELETE_PENDING');
