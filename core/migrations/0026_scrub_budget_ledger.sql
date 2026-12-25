CREATE TABLE scrub_budget_ledger (
    bucket INTEGER PRIMARY KEY,
    bytes  INTEGER NOT NULL CHECK (bytes >= 0)
);
