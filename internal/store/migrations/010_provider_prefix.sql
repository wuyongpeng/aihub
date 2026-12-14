-- 供应商接口前缀。不同厂商的 OpenAI 兼容接口前缀不同，例如方舟是 /api/v3，千帆是 /v2。
ALTER TABLE providers ADD COLUMN IF NOT EXISTS path_prefix TEXT NOT NULL DEFAULT '/v1';
