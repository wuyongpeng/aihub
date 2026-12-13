-- 在 0.5 命名之后追加列和表。不删除旧列，不回写历史费用。

ALTER TABLE tokens
    ADD COLUMN IF NOT EXISTS expires_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS model_scope_mode TEXT NOT NULL DEFAULT 'all',
    ADD COLUMN IF NOT EXISTS allowed_models TEXT[] NOT NULL DEFAULT '{}',
    ADD COLUMN IF NOT EXISTS last_used_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS rpm_limit INT,
    ADD COLUMN IF NOT EXISTS tpm_limit INT,
    ADD COLUMN IF NOT EXISTS quota_limit BIGINT;

ALTER TABLE tokens DROP CONSTRAINT IF EXISTS tokens_scope_mode;
ALTER TABLE tokens
    ADD CONSTRAINT tokens_scope_mode CHECK (model_scope_mode IN ('all', 'allowlist'));

ALTER TABLE providers
    ADD COLUMN IF NOT EXISTS supported_endpoints TEXT[] NOT NULL DEFAULT '{}';

-- OpenAI 协议族默认只有 chat；supports_responses 为真才加入 responses。
-- Anthropic 协议族默认只有 messages。不因为协议族同时打开 chat 和 responses。
UPDATE providers
SET supported_endpoints = CASE
    WHEN protocol_family = 'anthropic' THEN ARRAY['messages']::text[]
    WHEN supports_responses THEN ARRAY['chat', 'responses']::text[]
    ELSE ARRAY['chat']::text[]
END
WHERE cardinality(supported_endpoints) = 0;

ALTER TABLE model_prices
    ADD COLUMN IF NOT EXISTS cached_input_price NUMERIC,
    ADD COLUMN IF NOT EXISTS cache_write_price NUMERIC,
    ADD COLUMN IF NOT EXISTS reasoning_price NUMERIC,
    ADD COLUMN IF NOT EXISTS currency TEXT NOT NULL DEFAULT 'USD',
    ADD COLUMN IF NOT EXISTS effective_until TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS created_by TEXT;

ALTER TABLE usage_records
    ADD COLUMN IF NOT EXISTS token_id BIGINT,
    ADD COLUMN IF NOT EXISTS model_id BIGINT,
    ADD COLUMN IF NOT EXISTS provider_id BIGINT,
    ADD COLUMN IF NOT EXISTS price_version_id BIGINT,
    ADD COLUMN IF NOT EXISTS cached_input_tokens BIGINT,
    ADD COLUMN IF NOT EXISTS cache_write_tokens BIGINT,
    ADD COLUMN IF NOT EXISTS reasoning_tokens BIGINT,
    ADD COLUMN IF NOT EXISTS cached_input_cost NUMERIC,
    ADD COLUMN IF NOT EXISTS cache_write_cost NUMERIC,
    ADD COLUMN IF NOT EXISTS reasoning_cost NUMERIC,
    ADD COLUMN IF NOT EXISTS usage_raw JSONB;

CREATE TABLE IF NOT EXISTS audit_logs (
    id BIGSERIAL PRIMARY KEY,
    admin_username TEXT NOT NULL,
    action TEXT NOT NULL,
    object_type TEXT NOT NULL,
    object_id TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    before_summary JSONB,
    after_summary JSONB,
    result TEXT NOT NULL,
    error_message TEXT
);

CREATE INDEX IF NOT EXISTS idx_audit_created ON audit_logs (created_at DESC);
