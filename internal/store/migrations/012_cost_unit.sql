-- 成本参考的计费单位。文本模型按每百万 token，语音模型按音频时长或字符数。
ALTER TABLE model_upstream_costs ADD COLUMN IF NOT EXISTS unit TEXT NOT NULL DEFAULT 'per_million_tokens';
