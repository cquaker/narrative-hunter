-- 请在 narrative_hunter 数据库上下文中执行
\c narrative_hunter

CREATE TABLE IF NOT EXISTS tokens (
  id         BIGSERIAL PRIMARY KEY,
  token_id   TEXT        NOT NULL,
  chain      TEXT        NOT NULL,
  symbol     TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE (token_id, chain)
);

CREATE INDEX IF NOT EXISTS idx_tokens_chain
  ON tokens (chain);

CREATE TABLE IF NOT EXISTS token_summary_snapshots (
  id          BIGSERIAL PRIMARY KEY,
  token_ref   BIGINT      NOT NULL REFERENCES tokens(id) ON DELETE CASCADE,
  status      INTEGER     NOT NULL,
  msg         TEXT,
  headline    TEXT,
  summary     TEXT,
  raw_payload JSONB       NOT NULL,
  fetched_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE (token_ref)
);

CREATE INDEX IF NOT EXISTS idx_token_summary_snapshots_token_ref
  ON token_summary_snapshots (token_ref);

CREATE INDEX IF NOT EXISTS idx_token_summary_snapshots_payload_gin
  ON token_summary_snapshots USING GIN (raw_payload);

CREATE TABLE IF NOT EXISTS token_smart_money_holders (
  id          BIGSERIAL PRIMARY KEY,
  chain       TEXT        NOT NULL,
  holder      TEXT        NOT NULL,
  remark      TEXT,
  new_tags    JSONB       NOT NULL DEFAULT '[]'::jsonb,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE (chain, holder)
);

CREATE INDEX IF NOT EXISTS idx_token_smart_money_holders_chain
  ON token_smart_money_holders (chain);

CREATE INDEX IF NOT EXISTS idx_token_smart_money_holders_holder
  ON token_smart_money_holders (holder);

CREATE INDEX IF NOT EXISTS idx_token_smart_money_holders_new_tags_gin
  ON token_smart_money_holders USING GIN (new_tags);
