# 面试讲解笔记

每个小节都是：代码在哪、它做什么、实际踩过的点。演示时可以按这个顺序讲。

## 三种协议的流式代理

位置：`internal/proxy/proxy.go` 的 `Serve` / `attempt`，`internal/proxy/stream.go` 的 `pipeStream`。协议差异在 `internal/protocol/chat`、`responses`、`messages`。

`Serve` 按 `model_routes.priority` 生成计划。`attempt` 组上游请求并调用。流式时 `pipeStream` 起一个只负责 `Body.Read` 的协程，主循环从 channel 取块，写给客户端后立刻 `Flush`。解析器吃的是同一块字节的副本，不改写出的内容。

同协议透传有一个例外。`chat.PrepareUpstream` 在客户端没有 `stream_options.include_usage` 时注入 `include_usage: true`。`pipeStream` 在 `strip` 模式下按 SSE 事件转发 `ev.Raw`，遇到 `chat.IsInjectedUsageOnly` 就跳过。客户端自己要了 usage 时 `strip` 为 false，整段原样转发。

Responses 的 usage 在 `response.completed` 的 `response.usage`。Anthropic 的 `input_tokens` 在 `message_start.message.usage`，`output_tokens` 在 `message_delta.usage`，后来的值覆盖先前的。`message_start` 里那个很小的 `output_tokens` 只在还没有任何 output 时记下，避免把初始值当成最终值。

阶段二在 `internal/protocol/convert/responses_chat.go`。Responses 客户端打到不支持 Responses 的 OpenAI 上游时，请求改成 Chat，响应里的文本增量改写成 `response.output_text.delta`，结束时补 `response.completed`。转换路径在拿到文本增量之前不写客户端，这样首包前仍能切换上游。带工具或非文本内容直接 `protocol_conversion_unsupported`。

踩过的点：

- 一开始想按读到的 buffer 原样写，就无法只丢掉 usage chunk。改成事件级转发后，必须用解析器保存的 `Raw`，里面带着原来的换行，不能重新序列化。
- `Parser.Finish` 会补一个换行方便观察最后一个残缺事件，那份 `Raw` 不能转发给客户端。透传结束时用 `Pending()` 里的原始尾巴。
- 保活是注释行 `: keepalive\n\n`。如果在写出第一字节之前发，客户端已经收到字节，故障切换就做不了。所以 `out.Written` 之前不发。
- 转换出来的 Responses 流不是字节透传。讲解时要主动说清楚，避免被问到“你说原样转发，为什么这里改了”。

## TTFT

位置：`stream.go` 的 `writeToClient`、`pipeStream` 里第一次读到正文的分支，以及 `note`。

- 网关 TTFT：`writeToClient` 第一次把正文字节写成功时，`time.Since(in.Started)`。`in.Started` 在 `gateway.handle` 入口记下。
- 上游 TTFT：读到上游 body 的第一块，不是响应头。5xx 往往只有头，这种失败在写出客户端之前，可以换上游。
- 内容首 token：观察器从“没见过内容”变成“见过”的那一次读。Chat 的 role chunk 不会触发。

非流式在 `readBuffered`：全部读完才写客户端，所以失败仍可切换；写的那一下记网关 TTFT。

踩过的点：首包超时如果从响应头算，一个慢腾腾返回 500 的上游会占用首包预算，切换决策也不干净。定时器和“已经读到首字节”用 `firstByteWatch` 互斥，避免定时器触发之后又把迟到的字节写给客户端。

## usage 聚合与费用

位置：三种 `Observer.Observe` / `ExtractJSON`，`internal/usage/record.go` 的 `Cost`，`internal/usage/recorder.go`，`internal/store/pg.go` 的 `InsertUsage`。

热路径只 `Enqueue`。队列满时 `select/default` 丢掉并记数。`Shutdown` 先关 channel，循环把剩余批次写完。`Enqueue` 持锁并用 `select/default`，关闭之后不会阻塞，也不会往已关闭的 channel 发送。

费用是写入时的价格快照。`CurrentPrice` 取 `effective_at <= now` 的最新一条。任一端 token 为 nil，`Cost` 返回 nil。

踩过的点：

- pgx 的 `CopyFrom` 遇到 `*int64` 的 nil 指针会当成要编码的值。`ni` / `nf` 把 nil 指针换成无类型的 `nil`。
- `SUM(bigint)` 在 PostgreSQL 里是 `numeric`，直接 Scan 进 `int64` 会失败。总览 SQL 把 SUM 转成 `::bigint`，平均和分位转成 `::float8`。
- 批量写入失败会再试一次，还失败就丢这批并打日志。演示时如果用量少了一截，先看这条日志，而不是怀疑请求没进来。

## 三种超时

位置：`proxy.attempt` 的 `time.AfterFunc` 首包定时器，`pipeStream` 的 idle 定时器，`context.WithTimeout(parent, total)`。

取消原因用 `context.WithCancelCause`：`errFirstByte`、`errIdle`、父 context 超时。`fillClassify` 按原因填错误码。首包超时且还没写客户端时 `Retryable=true`。空闲超时和总超时已经在流中间，不再切换。

错误码分别是 `upstream_timeout_first_byte`、`upstream_timeout_idle`、`upstream_timeout_total`，HTTP 都是 504。

踩过的点：空闲定时器要在第一块正文之后才武装。如果一上来就计时，慢首包会被算成空闲超时，错误码就错了。

## 限流释放

位置：`internal/ratelimit/limiter.go`。获取是一段 Lua：滑动窗口 RPM（ZSET）、TPM 计数、并发 `INCR`。任一条件失败就在同一脚本里回滚已经加上的计数。

网关在 `handle` 里用 `defer` 调 `lease.Release()`。注册顺序是先登记 Release，再登记记账，所以返回时先记账、后释放。正常结束、上游错误、超时、客户端断开、panic 都会走到这个 defer。Release 自己有 2 秒超时，不占用已经取消的请求 context。

并发 key 带 TTL。请求活着时另起协程按 TTL/3 续期，`Release` 里 `close(stop)` 停掉它。释放脚本：key 不存在就不动；`DECR` 后小于等于 0 就 `DEL`。

Redis 报错时 `Acquire` 返回一个 `degraded` 的 lease，请求继续。`Release` 对这种 lease 直接返回。

TPM 结算：`SetActual` 记下真实 token，`Release` 把差额补进窗口。窗口 key 没了就跳过，避免把过期窗口写回来。

踩过的点：测试里如果客户端一拿到响应头就 `Body.Close()`，流式请求会立刻断开，并发还没被第二个请求观察到就已经释放了。正确的测试是先让上游写出一块并 Flush，客户端持续读 body，再取消 context，然后等上游的 `r.Context()` 结束、并发回到 0。

## 熔断

位置：`internal/breaker/breaker.go`。状态在 `aigw:cb:{providerID}`，Lua 里做 closed → open → half-open → closed。

连续失败达到阈值进入 open，并写下 `open_until`。冷却结束后下一次 `Allow` 把状态改成 half-open，并设置 `probe_until`。探测成功进 closed；探测失败再进 open。half-open 期间其他请求看到 `probe_until` 未过期就拒绝。探测锁有 TTL，进程在探测中崩溃不会把状态卡死。状态 key 本身也有 TTL，转换时续期。

`isProviderFault` 只把 `upstream_error` 和三种超时记为失败。客户端断开、4xx、协议不匹配不计入。Redis 失败时 `Allow` 放行。

踩过的点：如果客户端断开也记失败，用户刷新页面就能把供应商熔断打开。

## 错误码标准化

位置：`internal/apierr/apierr.go`。

`Status` 是唯一的 HTTP 映射，README 的表和它一致。`Write` 按协议选 JSON。`WriteStream` 在已经开始的流上追加事件：OpenAI 是 `data: {"error":...}`，Anthropic 是 `event: error`。错误事件后面不补 `[DONE]`。

上游 4xx 和最终 5xx 都映射成内部码 `upstream_error`（502），消息里带上游状态码。这样对外一种码只有一个状态，调用方不用猜。

## Request-Id 透传

位置：`internal/auth/tokens.go` 的 `RequestID`，`gateway.handle` 开头写响应头，`proxy.applyHeaders` 写上游 `X-Request-Id`，`apierr` 写进错误体，`usage.Record.RequestID` 和 `slog` 的 `request_id` 字段。

客户端的值优先。空、超过 128、含空格或不可打印字符时改用 UUID。日志从 `handle` 起就带这个字段，所以认证失败也能对上。

## 客户端断开

位置：`pipeStream` 的 `parent.Done()` 分支，`fillClassify` 把父 context 取消记成 `client_disconnected`。父 context 就是 `http.Request` 的 context。Go 的 HTTP/1 服务器在读完请求体后会后台再读一个字节，客户端关连接时取消这个 context。网关在进代理之前已经 `io.ReadAll` 了 body，所以这条路径是通的。

取消会传到上游请求的 context。`net/http` 的 Transport 在 context 结束时关掉连接。`pipeStream` 返回前 `upCancel` 并等待读协程退出，避免泄漏。

踩过的点：上游处理函数如果既不读 body 也不写响应，HTTP/1 服务器可能观察不到对端关闭，`r.Context()` 会一直阻塞。这是服务端的行为，不是网关没关连接。Mock 和测试都先把请求体读完，并在需要观察断开时至少写出响应头。

## 管理后台深链

位置：`internal/webui/spa.go`。

没有对应文件、路径里也没有点号时，直接把 `index.html` 写回去，状态码 200。不要把请求改成 `/index.html` 再交给 `http.FileServer`：它会 301 到 `./`，浏览器访问 `/projects` 时会被送回 `/`。

## 价格版本和令牌范围

位置：`internal/usage/bill.go`，`internal/store/pg.go` 的 `CurrentPrice`，`internal/gateway/server.go` 在认证之后的检查。

价格每次保存都是新行。请求开始时按 `effective_from` / `effective_until` 锁定版本。缓存读取和推理只有在价格和上游字段同时存在时，才替换输入或输出里的那一段。过期令牌和白名单外的模型返回 `invalid_api_key`，不返回“模型不存在”。目录缓存大约 5 秒，所以保存后新请求最多约 5 秒生效。
