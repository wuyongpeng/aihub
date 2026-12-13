-- AI Gateway 初始表结构。
-- tenant_id 仅预留，本轮不实现租户配额与计费。

CREATE TABLE IF NOT EXISTS schema_migrations (
    version TEXT PRIMARY KEY,
    applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS admin_users (
    id BIGSERIAL PRIMARY KEY,
    username TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS applications (
    id BIGSERIAL PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    description TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'active',
    rpm_limit INT NOT NULL DEFAULT 60,
    tpm_limit INT NOT NULL DEFAULT 100000,
    concurrency_limit INT NOT NULL DEFAULT 10,
    tenant_id TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS api_keys (
    id BIGSERIAL PRIMARY KEY,
    application_id BIGINT NOT NULL REFERENCES applications(id) ON DELETE CASCADE,
    key_hash TEXT NOT NULL UNIQUE,
    key_prefix TEXT NOT NULL,
    name TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'active',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    revoked_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_api_keys_app ON api_keys(application_id);

CREATE TABLE IF NOT EXISTS end_users (
    id BIGSERIAL PRIMARY KEY,
    application_id BIGINT NOT NULL REFERENCES applications(id) ON DELETE CASCADE,
    external_user_id TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (application_id, external_user_id)
);

CREATE TABLE IF NOT EXISTS sessions (
    id BIGSERIAL PRIMARY KEY,
    application_id BIGINT NOT NULL REFERENCES applications(id) ON DELETE CASCADE,
    end_user_id BIGINT REFERENCES end_users(id) ON DELETE SET NULL,
    external_session_id TEXT NOT NULL,
    first_seen_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (application_id, external_session_id)
);

CREATE INDEX IF NOT EXISTS idx_sessions_user ON sessions(end_user_id);

CREATE TABLE IF NOT EXISTS model_providers (
    id BIGSERIAL PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    protocol_family TEXT NOT NULL,
    supports_responses BOOLEAN NOT NULL DEFAULT false,
    base_url TEXT NOT NULL,
    api_key_enc BYTEA NOT NULL,
    timeout_first_byte_ms INT NOT NULL DEFAULT 30000,
    timeout_idle_ms INT NOT NULL DEFAULT 60000,
    timeout_total_ms INT NOT NULL DEFAULT 300000,
    status TEXT NOT NULL DEFAULT 'active',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT model_providers_family CHECK (protocol_family IN ('openai', 'anthropic'))
);

CREATE TABLE IF NOT EXISTS models (
    id BIGSERIAL PRIMARY KEY,
    alias TEXT NOT NULL UNIQUE,
    client_protocols TEXT[] NOT NULL,
    status TEXT NOT NULL DEFAULT 'active',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 同一别名可挂多条上游，priority 越小越优先。写出首字节前可按此顺序切换。
CREATE TABLE IF NOT EXISTS model_routes (
    id BIGSERIAL PRIMARY KEY,
    model_id BIGINT NOT NULL REFERENCES models(id) ON DELETE CASCADE,
    provider_id BIGINT NOT NULL REFERENCES model_providers(id),
    upstream_model TEXT NOT NULL,
    priority INT NOT NULL DEFAULT 100,
    status TEXT NOT NULL DEFAULT 'active'
);

CREATE INDEX IF NOT EXISTS idx_model_routes_model ON model_routes(model_id, priority);

-- 价格单位：美元 / 100 万 token。取 effective_at <= 请求时刻的最新一条。
CREATE TABLE IF NOT EXISTS model_prices (
    id BIGSERIAL PRIMARY KEY,
    model_id BIGINT NOT NULL REFERENCES models(id) ON DELETE CASCADE,
    input_price DOUBLE PRECISION NOT NULL,
    output_price DOUBLE PRECISION NOT NULL,
    effective_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_model_prices_lookup ON model_prices(model_id, effective_at DESC);

CREATE TABLE IF NOT EXISTS usage_records (
    id BIGSERIAL PRIMARY KEY,
    request_id TEXT NOT NULL,
    protocol TEXT NOT NULL,
    application_id BIGINT REFERENCES applications(id) ON DELETE SET NULL,
    end_user_id BIGINT REFERENCES end_users(id) ON DELETE SET NULL,
    session_id TEXT,
    model_alias TEXT NOT NULL DEFAULT '',
    provider TEXT,
    upstream_model TEXT,
    upstream_request_id TEXT,
    is_stream BOOLEAN NOT NULL DEFAULT false,
    status TEXT NOT NULL,
    error_code TEXT,
    http_status INT,
    client_disconnected BOOLEAN NOT NULL DEFAULT false,
    retry_count INT NOT NULL DEFAULT 0,
    finish_reason TEXT,
    input_tokens BIGINT,
    output_tokens BIGINT,
    total_tokens BIGINT,
    gateway_ttft_ms BIGINT,
    upstream_ttft_ms BIGINT,
    upstream_first_content_ms BIGINT,
    total_duration_ms BIGINT,
    chunk_gap_avg_ms BIGINT,
    chunk_gap_max_ms BIGINT,
    input_price DOUBLE PRECISION,
    output_price DOUBLE PRECISION,
    cost DOUBLE PRECISION,
    tenant_id TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_usage_created ON usage_records(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_usage_app_created ON usage_records(application_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_usage_model_created ON usage_records(model_alias, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_usage_user ON usage_records(end_user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_usage_request ON usage_records(request_id);
CREATE INDEX IF NOT EXISTS idx_usage_session ON usage_records(application_id, session_id);
