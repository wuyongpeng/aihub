-- 请求和响应正文。只在开启采集时写入，正文用主密钥加密，按保留天数清理。
CREATE TABLE IF NOT EXISTS request_payloads (
    request_id TEXT PRIMARY KEY,
    user_id BIGINT,
    request_enc BYTEA,
    response_enc BYTEA,
    request_truncated BOOLEAN NOT NULL DEFAULT false,
    response_truncated BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_request_payloads_created ON request_payloads(created_at);

-- 令牌级别是否允许记录正文。全局采集模式为 token 时，只有打开这个开关的令牌才会记录。
ALTER TABLE tokens ADD COLUMN IF NOT EXISTS capture_payload BOOLEAN NOT NULL DEFAULT false;
