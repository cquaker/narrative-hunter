-- 在 narrative_hunter 数据库上下文中执行
\c narrative_hunter

DROP INDEX IF EXISTS idx_token_smart_money_holders_token_ref;

ALTER TABLE token_smart_money_holders
  DROP COLUMN IF EXISTS token_ref,
  DROP COLUMN IF EXISTS raw_payload,
  DROP COLUMN IF EXISTS fetched_at;

ALTER TABLE token_smart_money_holders
  ADD COLUMN IF NOT EXISTS updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW();

ALTER TABLE token_smart_money_holders
  ALTER COLUMN chain SET NOT NULL,
  ALTER COLUMN holder SET NOT NULL,
  ALTER COLUMN new_tags SET DEFAULT '[]'::jsonb;

ALTER TABLE token_smart_money_holders
  DROP CONSTRAINT IF EXISTS token_smart_money_holders_token_ref_holder_key;

ALTER TABLE token_smart_money_holders
  ADD CONSTRAINT token_smart_money_holders_chain_holder_key UNIQUE (chain, holder);

CREATE INDEX IF NOT EXISTS idx_token_smart_money_holders_chain
  ON token_smart_money_holders (chain);
