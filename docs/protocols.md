# 协议与用量

三种客户端协议：

| 协议 | 路径 | 上游协议族 |
| --- | --- | --- |
| chat | `POST /v1/chat/completions` | openai，端点 `chat` |
| responses | `POST /v1/responses` | openai，端点 `responses`；上游没有该端点时，纯文本可以转成 Chat |
| messages | `POST /v1/messages` | anthropic，端点 `messages` |

供应商的 `supported_endpoints` 决定它接受哪些端点。OpenAI 协议族默认只有 `chat`；只有原来 `supports_responses` 为真时才补上 `responses`。Anthropic 默认只有 `messages`。路由在数组非空时用它判断 Responses，否则回退到旧的 `supports_responses` 列。

## 用量字段从哪来

缺的键保持空，不写成 0，也不从别的字段推断。

| 记录字段 | Chat | Responses | Messages |
| --- | --- | --- | --- |
| input_tokens | `usage.prompt_tokens` | `usage.input_tokens` | `message_start.message.usage.input_tokens` |
| output_tokens | `usage.completion_tokens` | `usage.output_tokens` | `message_delta.usage.output_tokens` |
| cached_input_tokens | `prompt_tokens_details.cached_tokens` | `input_tokens_details.cached_tokens` | `cache_read_input_tokens` |
| cache_write_tokens | 无 | 无 | `cache_creation_input_tokens` |
| reasoning_tokens | `completion_tokens_details.reasoning_tokens` | `output_tokens_details.reasoning_tokens` | 无 |

流式事件里后出现的 usage 对象会合并进先出现的对象，所以 Anthropic `message_start` 里的缓存字段不会被 `message_delta` 覆盖掉。原始 usage JSON 存在 `usage_raw`。

SSE 转发仍然按事件原样写出。观察器只读副本。Chat 在客户端没要 usage 时注入 `include_usage`，并把只含 usage 的事件从转发里去掉。

## 费用

价格单位是人民币元 / 100 万 token。美元报价按 1 美元 = 7.2 人民币换算。请求开始时锁定 `price_version_id`。

- 基础费用仍是输入 token × 输入价 + 输出 token × 输出价。任一端 token 为空，整笔费用为空。
- 缓存读取价、推理价只有在该价格版本配置了对应价格，且上游返回了对应 token 时才参与。它们替换输入或输出里的那一段，避免和基础价重复计算。
- 缓存写入价在同样条件下额外加上，不从输入里扣。
- 历史行的费用不回写。

目录缓存大约 5 秒。保存价格后，新请求最多约 5 秒才读到新版本。写穿失效留到后续。

## 本轮新增接口

| 协议 | 路径 | 说明 |
| --- | --- | --- |
| embeddings | POST /v1/embeddings | OpenAI 兼容，同协议透传 |
| rerank | POST /v1/rerank | Cohere 兼容的重排接口，同协议透传 |
| decisions | POST /v1/decisions（别名 /v1/systemone） | 非流式原样转发 |
| Eva 网关语音协议 | GET /v1/passthrough/aigc/websocket?type=...&model_id=... | WebSocket；上游也是网关语音协议时直通，为豆包官方时转换 |
| OpenAI TTS | POST /v1/audio/speech | HTTP -> 上游实时 TTS WebSocket -> HTTP 音频 |
| OpenAI ASR | POST /v1/audio/transcriptions | HTTP 上传音频 -> 上游实时 ASR WebSocket -> JSON 文本 |

## SSE 与分块传输

流式内容是 SSE（text/event-stream）。HTTP 层的分块传输（Transfer-Encoding: chunked）由服务器自动完成。TokenFlux 不另做一条 Chunked 业务路径。

## 协议转换展示

控制台「网关能力」页列出客户端协议、上游协议、直通或转换，以及已实现 / 本轮新增 / 尚未实现。Trace 在发生转换时记录 conversion 字段。
