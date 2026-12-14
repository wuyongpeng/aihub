# TokenFlux（AI 网关）

产品品牌 TokenFlux，仓库名 aihub。

一个单进程的轻量 AI 网关。登录账号用自己的令牌调用三种主流 LLM 协议，网关负责认证、限流、熔断、流式转发和用量记账。管理后台和网关在同一个二进制里。

## 架构

```mermaid
flowchart LR
  subgraph clients [账号]
    User[普通用户]
    Admin[管理员]
  end
  subgraph proc [gateway 进程]
    HTTP[net/http + chi]
    Proxy[流式代理]
    Queue[用量 channel]
    UI[嵌入的管理后台]
  end
  User --> HTTP
  Admin --> HTTP
  HTTP --> Proxy
  Proxy --> Up1[OpenAI 兼容上游]
  Proxy --> Up2[Anthropic 兼容上游]
  HTTP --> Redis[(Redis 限流 / 并发 / 熔断)]
  Queue --> PG[(PostgreSQL)]
  HTTP --> PG
  UI --> HTTP
```

热路径不写数据库。每次调用把一条 `usage.Record` 放进进程内 channel，后台协程按条数或时间批量 `COPY` 进 PostgreSQL。Redis 只保存会过期的计数和熔断状态，键都带 `aigw:` 前缀，DB 编号可配置。

## 协议兼容范围

| 客户端 | 路径 | 认证 | 阶段一：同协议直通 | 阶段二：纯文本转换 |
|---|---|---|---|---|
| OpenAI Chat Completions | `POST /v1/chat/completions` | `Authorization: Bearer` | 上游协议族 `openai` | 未做。打到 Anthropic 上游返回 `protocol_not_supported_for_model` |
| OpenAI Responses | `POST /v1/responses` | `Authorization: Bearer` | 上游声明 `supports_responses` | 上游是 openai 但不支持 Responses 时，纯文本请求转成 Chat，再把文本增量转回 Responses 事件 |
| Anthropic Messages | `POST /v1/messages` | `x-api-key` 或 Bearer，透传 `anthropic-version` | 上游协议族 `anthropic` | 未做 |

转换只覆盖纯文本、没有工具调用的请求。请求里带 `tools`、`tool_choice` 或非文本内容时返回 `400 protocol_conversion_unsupported`。

同协议流式是字节透传：上游 SSE 原样写给客户端，每个事件后立刻 Flush。旁路解析只用来取 usage 和延迟。唯一会改字节的同协议情况是 Chat 流：客户端没要 usage 时，网关向上游注入 `stream_options.include_usage=true`，转发前剥掉那个只有 usage 的 chunk。

辅助接口：

- `GET /v1/models`：需要账号令牌，返回当前可用的模型别名。令牌设了白名单时只列出白名单内的模型。
- `POST /v1/embeddings`：OpenAI 兼容 embeddings，同协议透传。
- `POST /v1/rerank`：重排接口，Cohere 兼容格式，非流式原样转发。
- `POST /v1/decisions` / `POST /v1/systemone`：决策接口，非流式原样转发。
- `GET /v1/passthrough/aigc/websocket`：Eva 网关语音协议（ASR/TTS）。上游为豆包官方协议时做帧转换。
- `POST /v1/audio/speech`、`POST /v1/audio/transcriptions`：OpenAI 兼容语音 HTTP，内部转实时 WebSocket.
- `GET /healthz`：数据库不通返回 503。数据库通、Redis 不通返回 200，`status=degraded`。网关不因为 Redis 故障停服。

流式内容是 SSE。HTTP 分块传输由服务器完成，不另做 Chunked 业务路径。流式请求如果上游返回的不是 SSE 正文（例如 200 加 JSON 错误体），网关按 `upstream_error` 处理，写出首字节之前仍可切换上游。限流响应带 Retry-After 与 X-RateLimit-*（只填写账号实际配置的维度）。

调用方可以带这些头：

- `X-End-User-Id`：按 `(user_id, external_user_id)` 创建或关联终端用户。同一个外部 ID 在不同账号下分开记录。
- `X-Session-Id`：会话维度统计。
- `X-Request-Id`：可选。网关会回写响应头、错误体、上游请求头、用量记录和日志。不合法时改用 UUID。

## 指标口径

时间都从对应的起点量到事件发生，单位毫秒。

| 字段 | 起点 | 终点 |
|---|---|---|
| `gateway_ttft_ms` | 网关开始处理该请求 | 第一个响应字节写给客户端 |
| `upstream_ttft_ms` | 向上游发出请求 | 读到上游响应体的第一个字节（响应头不算） |
| `upstream_first_content_ms` | 向上游发出请求 | 协议定义的内容首 token |
| `total_duration_ms` | 网关开始处理 | 处理函数返回 |
| `chunk_gap_*_ms` | 相邻两次读到上游正文的间隔 | 平均与最大 |

内容首 token：

- Chat：第一个带非空 `delta.content` 的 chunk。只有 `role` 的 chunk 不算。
- Responses：第一个 `response.output_text.delta`。
- Anthropic：第一个 `content_block_delta` 且 `delta.type` 为 `text_delta`。

非流式：网关 TTFT 是整段正文写给客户端的时刻；上游 TTFT 是读到正文第一块的时刻；正文里有内容时，内容首 token 记在整段正文读完的时刻。

Token 上游没给就保持 NULL。费用按写入当时的价格快照计算，单位是人民币元 / 100 万 token。已有美元售价和历史费用在迁移时按 1 美元 = 7.2 人民币换算：`(input_tokens * input_price + output_tokens * output_price) / 1e6`。任一端 token 未知时费用也是 NULL。

## Redis 降级

限流、并发、熔断的 Redis 调用失败时放行，并打告警日志。已经加上的并发计数仍会在 `defer` 里释放；释放脚本发现 key 已过期就不会把它减成负数再写回去。并发 key 带 TTL，请求还活着时按 TTL/3 续期，进程崩溃后计数会自己消失。

TPM 在请求前按正文长度估算预占（rune 数 / 4，至少 1）。请求结束后如果拿到了实际 token，按实际值多退少补；窗口 key 已经过期就不再补记。实际 usage 未知时保留预占。

## 错误码

一种内部错误码只对应一个 HTTP 状态。流式过程中如果已经写出了 200，后续错误改成该协议的 SSE 错误事件，HTTP 状态保持 200。

| 内部错误码 | HTTP |
|---|---|
| `invalid_api_key` | 401 |
| `model_not_found` | 404 |
| `invalid_request` | 400 |
| `protocol_not_supported_for_model` | 400 |
| `protocol_conversion_unsupported` | 400 |
| `rate_limit_exceeded` | 429 |
| `concurrency_exceeded` | 429 |
| `upstream_error` | 502 |
| `upstream_timeout_first_byte` | 504 |
| `upstream_timeout_idle` | 504 |
| `upstream_timeout_total` | 504 |
| `provider_circuit_open` | 503 |
| `client_disconnected` | 499 |
| `internal_error` | 500 |

`invalid_request` 是本轮额外加上的，用来表示 JSON 不合法或缺少 model。OpenAI 错误体是 `{"error":{"message","type","code","request_id"}}`。Anthropic 错误体是 `{"type":"error","error":{"type","message"},"request_id"}`，`error.type` 放内部错误码。

上游 4xx 和最终的 5xx 都记成 `upstream_error`。5xx、连接失败、首包超时在写出第一个字节之前可以换同一别名的下一条上游。已经写出内容之后不再切换，只补一条协议格式的错误事件。上游 429 不切换。客户端断开不记成供应商失败，避免把熔断打开。

## 设计决策

- 一个模型别名可以挂多条 `model_routes`，按 `priority` 升序尝试。动态选路留在 Roadmap。
- 令牌只存 SHA-256。供应商上游密钥用 AES-GCM 加密，主密钥来自 `AIGW_MASTER_KEY`（32 字节的 hex、base64 或原始字节）。
- 管理员会话是 HMAC cookie `aigw_session`，没有服务端 session 表。
- 停用的账号和吊销的令牌都表现为 `invalid_api_key`。
- 终端用户或会话写入失败只记日志，调用继续。
- 接口路径由供应商的 `base_url` 和 `path_prefix` 拼成，前缀默认 `/v1`。豆包方舟是 `/api/v3`，智谱是 `/api/paas/v4`，千帆是 `/v2`。`base_url` 填完整接口地址（如 `.../api/v3/chat/completions`）或带路径的地址时，保存前会自动拆出前缀。控制台新建供应商可以先选厂商自动填写地址和前缀，并在弹窗里用填写的密钥测试连通性。
- `http.Server` 的 `WriteTimeout` 保持 0，长流式连接由三种业务超时控制。`ReadHeaderTimeout` 是 10 秒。请求正文的读取时限是 `server.body_read_timeout`，默认 30 秒，慢速发送正文的连接会被断开。
- `request_traces` 以 `request_id` 为主键。客户端传来的 ID 只能覆盖同一账号的记录，或认领还没有账号的失败记录，不能改写别的账号的调用链。
- 限流参数缓存是 `ratelimit.config_cache_ttl`（默认 5 秒）。模型路由和价格缓存是 `catalog_cache_ttl`（默认 5 秒）。
- 用量队列满了就丢弃并计数、打告警。进程收到 SIGTERM 后停止接收新请求，等待存量请求到 `shutdown_timeout`，再把队列刷进数据库。
- `store_content` 只保留配置项。本轮不存请求和响应正文。
- `tenant_id` 字段留在表上，本轮不参与配额和计费。
- 演示配置 `forward_mock_headers: true` 会把 `X-Mock-*` 转给上游。生产环境要改成 false。
- 0 表示该维度不限流。

## 启动

新环境用脚本部署。它不依赖 `make`，启动前会检查 Go、Node、密钥、PostgreSQL、Redis 和端口。没有可用的 Redis 时，部署会用 Docker 启动容器 `aihub-redis`。

```bash
scripts/deploy.sh --check
# 第一次会生成 .env。填入主密钥、登录密钥和管理员密码后再执行。验证码登录的 AIGW_SES_* 也写在 .env
scripts/deploy.sh --check
scripts/deploy.sh
```

本地演示仍然可以用 `make`：

```bash
make deps          # postgres:16 与 redis:7，端口 5432 / 6379
make mock          # 另开一个终端，:9090
make seed          # 管理员、普通用户、420 条调用记录
make run           # :8080。若本机已有 PostgreSQL 或 Redis 容器，自动改用它们
```

`make run` 会先执行 `scripts/detect-deps.sh`。发现 PostgreSQL 容器时，使用它映射出来的地址，并在需要时创建数据库 `aigw`。发现 Redis 容器时，使用它映射出来的地址和密码。已经设置的 `AIGW_DATABASE_DSN` 或 `AIGW_REDIS_ADDR` 保持不变。没有 Docker，或没有对应容器时，继续用 `config.yaml`。

`make seed` 和 `make run` 使用 Makefile 里的演示主密钥。自己跑时也可以导出：

```bash
export AIGW_MASTER_KEY=0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
export AIGW_COOKIE_SECRET=dev-cookie-secret-change-me
```

单独创建管理员：

```bash
go run ./cmd/gateway admin create-user -username admin -password 'your-password'
```

### 演示账号

- 后台：<http://127.0.0.1:8080>
- 用户名 `admin`，密码 `admin123`
- 普通用户 `user`，密码 `user123`
- 两个账号的令牌打印在 seed 的标准输出里，并写入 `dev/demo.env`（已 gitignore）

游乐场打开“流式”后走 `POST /admin/api/playground/stream`。它把数据面的 SSE 实时转成 `meta`、`delta`、`keepalive`、`done` 四种事件，页面边收边显示正文，并显示首段到达时间、包间隔和保活次数。

`make seed` 会重置演示账号的令牌和调用记录，也会把 admin 的密码设回 `admin123`。

演示模型：

| 别名 | 客户端协议 | 上游 |
|---|---|---|
| `eva-chat` | chat | mock OpenAI，`gpt-4o-mini` |
| `eva-pro` | chat、responses | mock OpenAI，支持 Responses，`gpt-4o` |
| `eva-legacy` | responses | 不支持 Responses 的 OpenAI 上游，走纯文本转换 |
| `mega-sonnet` | messages | mock Anthropic，`claude-3-5-sonnet` |
| `eva-failover` | chat | 主上游模型名 `fail-500`，备上游 `gpt-4o-mini` |

Mock 上游可用这些头：`X-Mock-First-Delay`、`X-Mock-Chunk-Delay`（毫秒）、`X-Mock-Tokens`、`X-Mock-Split`（字节数或 `random`）、`X-Mock-Error`（`500`、`disconnect`）。模型名 `fail-500`、`slow-first`、`slow-idle`、`disconnect` 自带对应故障。

## 测试

```bash
make test
```

覆盖：SSE 拆包与粘包、三种协议的 usage 和内容首 token、字节透传与 usage chunk 剥离、上游返回非 SSE 正文时的处理和切换、三种超时、首包前切换和首包后不切换、客户端断开取消上游、三种错误体、Redis 限流与并发释放、Redis 故障放行、熔断 open / half-open / closed、协议不兼容、费用计算、用量队列批量写入和丢弃、令牌白名单对模型列表的过滤、请求正文读取超时、Trace 覆盖保护、游乐场流式事件、豆包 TTS 的就绪等待、`req_params.text` 任务帧和空音频报错。限流和熔断测试使用 miniredis。

本机 `go test ./internal/...` 全部通过。代理测试约 4 秒，因为里面包含真实的超时等待。

## 压测

```bash
make mock
make run
make seed
make bench
```

`cmd/bench` 对三种协议各发 40 个流式请求，协议内并发 8。每个请求让 mock 延迟首包 20ms、包间隔 5ms、输出 8 个 token，用来看网关在固定上游延迟下的客户端 TTFT 和总耗时。分位用 nearest-rank。只统计 HTTP 200。

实测环境：darwin/arm64，网关和 mock 在本机，PostgreSQL 16.16 与 Redis 8.12 由 Homebrew 起在 127.0.0.1。120 个请求全部成功。TTFT 含 mock 的 20ms 首包延迟，所以网关自身大约只占几毫秒。

| 协议 | 成功 | 失败 | TTFT P50 | TTFT P95 | TTFT P99 | 总耗时 P50 | 总耗时 P95 | 总耗时 P99 |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| chat | 40 | 0 | 23.2 ms | 36.4 ms | 37.5 ms | 69.2 ms | 81.0 ms | 81.1 ms |
| responses | 40 | 0 | 23.8 ms | 24.8 ms | 29.6 ms | 70.5 ms | 70.8 ms | 75.0 ms |
| messages | 40 | 0 | 24.0 ms | 24.9 ms | 25.0 ms | 70.5 ms | 72.2 ms | 72.4 ms |

## Roadmap

这些只保留了扩展点，没有实现：

- Prometheus 指标和 Grafana
- 多实例之间除 Redis 共享状态以外的协调。本轮保证单实例正确
- Alertmanager
- 租户管理、租户配额和计费
- 账单、充值、余额
- 按延迟、成本、负载的动态路由（现在按 `model_routes.priority`）
- 请求和响应正文的存储与检索（`store_content` 已预留）
- 工具调用和多模态的协议转换
- HTTP/2 与 gRPC 流式
- 缓存感知路由和 PD 分离调度
