-- 运行在 narrative_hunter 数据库中
\c narrative_hunter

ALTER TABLE token_summary_snapshots
  DROP CONSTRAINT IF EXISTS token_summary_snapshots_token_ref_fetched_at_key;

ALTER TABLE token_summary_snapshots
  ADD COLUMN IF NOT EXISTS created_at TIMESTAMPTZ NOT NULL DEFAULT NOW();

ALTER TABLE token_summary_snapshots
  ALTER COLUMN fetched_at SET DEFAULT NOW();

ALTER TABLE token_summary_snapshots
  ADD CONSTRAINT token_summary_snapshots_token_ref_key UNIQUE (token_ref);

DROP INDEX IF EXISTS idx_token_summary_snapshots_token_time;

CREATE INDEX IF NOT EXISTS idx_token_summary_snapshots_token_ref
  ON token_summary_snapshots (token_ref);
