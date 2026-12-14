# 架构

网关进程同时提供数据面、管理 API 和内嵌的管理界面。

- 数据面：`GET /healthz`、`GET /v1/models`、`POST /v1/chat/completions`、`POST /v1/responses`、`POST /v1/messages`。
- 管理面：`/admin/api/*`，登录态是 HMAC cookie。游乐场 `POST /admin/api/playground` 用当前账号的令牌走数据面同一条路径，返回文本、原始响应，以及路由、兜底、用量和费用。`POST /admin/api/playground/stream` 是同一流程的流式版本，数据面的每个正文增量变成一个 `delta` 事件（带到达时刻和与上一段的间隔），网关发出的 SSE 保活注释变成 `keepalive` 事件，结束时 `done` 事件带上和前一个接口相同的结果。
- 界面：React 构建结果由 `internal/webui` 嵌入，刷新深链返回 `index.html`。

## 命名

控制台和表使用这些名字：Account `admin_users`，Token `tokens`，End User `end_users`，Session `sessions`，Provider `providers`，Model `models`，Model Endpoint `model_routes`，Price `model_prices`，Usage Log `usage_records`，Audit Log `audit_logs`。令牌、限流、路由覆盖、终端用户和用量都归到登录账号。

数据面请求头保持 `Authorization`、`x-api-key`、`X-End-User-Id`、`X-Session-Id`、`X-Request-Id`。外键列是 `user_id`、`token_id`、`provider_id`。供应商密钥在库里是 `upstream_key_enc`，接口字段是 `upstream_key`，界面标签仍写 API Key。

## 一次调用

1. 认证只接受账号和令牌都是 `active` 的密钥。过期、白名单不匹配，在认证之后返回和无效密钥相同的错误。
2. 解析模型名后先做范围检查，再解析路由，避免把“不允许”说成“模型不存在”。
3. 价格在请求开始时锁定。目录和限流配置有大约 5 秒缓存。
4. 限流按账号的 RPM、TPM、并发。同一账号的令牌共用这套上限。Redis 不可用时放行并记日志。
5. 代理按优先级尝试上游。首字节写出之前可以切换；写出之后不再切换。
6. 用量进入进程内队列，异步批量写入。`last_used_at` 在这次写入时更新，不放在热路径上。

## 管理面

成功响应是 `{"data": ...}`。列表是 `{"data":{"items","page","page_size","total"}}`。错误是 `{"error":{"code","message"}}`。数据面错误仍按各协议自己的形状返回。

审计只追加。写入失败只记日志，不让原来的管理操作失败。摘要里不放令牌明文和供应商密钥。
