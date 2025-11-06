-- 在 narrative_hunter 数据库上下文中执行
\c narrative_hunter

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
