ALTER TABLE admin_users ADD COLUMN IF NOT EXISTS tpd_limit INT NOT NULL DEFAULT 0;

CREATE TABLE IF NOT EXISTS request_traces (
    request_id TEXT PRIMARY KEY,
    user_id BIGINT REFERENCES admin_users(id) ON DELETE SET NULL,
    token_id BIGINT,
    status TEXT NOT NULL,
    error_code TEXT NOT NULL DEFAULT '',
    provider TEXT NOT NULL DEFAULT '',
    upstream_model TEXT NOT NULL DEFAULT '',
    stages JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_request_traces_created ON request_traces(created_at);
CREATE INDEX IF NOT EXISTS idx_request_traces_user ON request_traces(user_id, created_at DESC);
