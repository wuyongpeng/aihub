-- 模型成本参考补充缓存命中价和币种。source 为 catalog 表示取自内置价格目录，upstream 表示来自上游模型列表。
ALTER TABLE model_upstream_costs ADD COLUMN IF NOT EXISTS cached_input_cost DOUBLE PRECISION;
ALTER TABLE model_upstream_costs ADD COLUMN IF NOT EXISTS currency TEXT NOT NULL DEFAULT '';
