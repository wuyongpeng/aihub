# 指标

调用指标来自 `usage_records`，不是估算样例。

总览 `GET /admin/api/overview`：

- `range` 为 `today` 或 `7d`。今天按小时分桶，近 7 天按天分桶。没有记录时 `trend` 是空数组。
- 汇总含调用量、成功数、输入/输出/合计 token、费用、平均和 P95 首包。
- 分布：按项目、模型、协议、错误码。
- 活跃项目数是这段时间内有调用的项目。可用模型、可用供应商按当前 `active` 状态计数。
- `recent` 和 `recent_errors` 各最多 8 条。

单条记录额外保留 `token_id`、`model_id`、`provider_id`、`price_version_id`、缓存和推理 token、分项费用、`usage_raw`。旧记录这些列为空。

令牌的 `last_used_at` 在用量落库时更新。限流计数在 Redis，键前缀来自配置 `redis.prefix`。
