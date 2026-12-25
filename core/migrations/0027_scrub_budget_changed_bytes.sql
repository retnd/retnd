ALTER TABLE scrub_budget_ledger ADD COLUMN changed_bytes INTEGER NOT NULL DEFAULT 0 CHECK (changed_bytes >= 0);
