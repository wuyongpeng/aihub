-- 思考模型流式输出时，第一个思考 token 和第一个正文 token 的到达时间分开记录。
ALTER TABLE usage_records ADD COLUMN IF NOT EXISTS upstream_reasoning_first_ms BIGINT;
