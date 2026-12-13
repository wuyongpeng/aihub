# 错误

## 数据面

数据面保持协议自己的错误体。认证失败、账号停用、令牌吊销或停用、令牌过期、模型不在白名单，都使用同一种无效密钥错误，不说明具体原因。

| 场景 | Chat / Responses | Messages |
| --- | --- | --- |
| 无效密钥及上述范围、过期、停用 | 401 `invalid_api_key` | 401 `InvalidAPIKey` |
| 模型不存在 | 404 `model_not_found` | 同左的协议形状 |
| 协议未对该模型开放 | `protocol_not_supported_for_model` | 同左 |
| 限流 / 并发 | `rate_limit_exceeded` / `concurrency_exceeded` | 同左 |
| 上游失败 | `upstream_error` | 同左 |
| 客户端断开 | 记录 `client_disconnected`，不记成供应商故障 | 同左 |

响应头始终带 `X-Request-Id`。

## 管理面

失败体是：

```json
{"error":{"code":"bad_request","message":"..."}}
```

`code` 取 `bad_request`、`unauthorized`、`not_found`、`conflict`、`internal`。价格区间重叠是 409 `conflict`。供应商仍被模型路由引用时也是 409。

成功体是 `{"data": ...}`。列表带 `page`、`page_size`、`total`。默认第 1 页，每页 20 条，最大 100。
