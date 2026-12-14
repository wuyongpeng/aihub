package admin

import "net/http"

// capabilities 返回网关能力说明与协议转换表，供控制台展示。
func (a *API) capabilities(w http.ResponseWriter, r *http.Request) {
	writeData(w, http.StatusOK, map[string]any{
		"product":  "TokenFlux",
		"category": "AI 网关",
		"core_capabilities": []map[string]any{
			{"id": "sse_proxy", "name": "SSE 流式代理", "summary": "上游 SSE 事件原样写出并立刻 Flush；分块传输由 HTTP 完成，不另做 Chunked 路径。", "trace_stages": []string{"stream", "first_byte"}},
			{"id": "latency", "name": "首包延迟和包间延迟", "summary": "记录 gateway_ttft、upstream_ttft 与 chunk_gap 平均/最大，Trace 里可看耗时分解和流式节奏。", "trace_stages": []string{"first_byte", "stream"}},
			{"id": "openai_compat", "name": "OpenAI 兼容协议", "summary": "支持 Chat Completions、Responses、Embeddings，OpenAI 风格的语音 HTTP 接口，以及 Cohere 兼容的 Rerank 和决策接口。", "trace_stages": []string{"receive", "route"}},
			{"id": "usage_agg", "name": "流式 usage 聚合", "summary": "旁路解析流式事件里的 usage，合并缓存与推理字段后异步记账。", "trace_stages": []string{"stream", "finish"}},
			{"id": "request_id", "name": "Request-Id 透传", "summary": "回写 X-Request-Id，并写入错误体、上游请求头、用量记录和 Trace。", "trace_stages": []string{"receive", "finish"}},
			{"id": "error_std", "name": "错误码标准化", "summary": "内部错误码映射到 OpenAI / Anthropic 错误体与唯一 HTTP 状态。", "trace_stages": []string{"finish"}},
			{"id": "keepalive", "name": "长连接超时和保活", "summary": "首包、空闲、总超时由业务控制；流式期间可发送 SSE 注释保活。", "trace_stages": []string{"connect", "stream"}},
			{"id": "limit_breaker", "name": "限流熔断", "summary": "RPM/TPM/TPD/并发限流；供应商熔断 closed / open / half-open，可在模型广场和供应商页查看。", "trace_stages": []string{"limit", "route"}},
		},
		"protocol_conversions": []map[string]any{
			{"client": "OpenAI Responses", "upstream": "OpenAI Chat Completions", "mode": "convert", "status": "implemented", "note": "纯文本；tools / 多模态未做"},
			{"client": "OpenAI Chat Completions", "upstream": "OpenAI Chat Completions", "mode": "direct", "status": "implemented"},
			{"client": "OpenAI Responses", "upstream": "OpenAI Responses", "mode": "direct", "status": "implemented"},
			{"client": "Anthropic Messages", "upstream": "Anthropic Messages", "mode": "direct", "status": "implemented"},
			{"client": "OpenAI Embeddings", "upstream": "OpenAI Embeddings", "mode": "direct", "status": "round1"},
			{"client": "Rerank（Cohere 兼容）", "upstream": "Rerank（Cohere 兼容）", "mode": "direct", "status": "round1", "note": "SiliconFlow、Jina、DashScope 等重排接口；格式不同的上游需要转换，尚未支持"},
			{"client": "Decisions / systemone", "upstream": "决策上游同协议", "mode": "direct", "status": "round1"},
			{"client": "Eva 网关语音协议 ASR/TTS", "upstream": "网关语音协议上游", "mode": "direct", "status": "round1"},
			{"client": "Eva 网关语音协议 ASR", "upstream": "豆包官方 ASR 二进制", "mode": "convert", "status": "round1"},
			{"client": "Eva 网关语音协议 TTS", "upstream": "豆包官方双向 TTS 二进制", "mode": "convert", "status": "round1"},
			{"client": "OpenAI audio/speech", "upstream": "豆包官方 TTS WebSocket", "mode": "convert", "status": "round1"},
			{"client": "OpenAI audio/transcriptions", "upstream": "豆包官方 ASR WebSocket", "mode": "convert", "status": "round1"},
			{"client": "OpenAI Chat Completions", "upstream": "Anthropic Messages", "mode": "convert", "status": "planned"},
			{"client": "Anthropic Messages", "upstream": "OpenAI Chat Completions", "mode": "convert", "status": "planned"},
			{"client": "OpenAI Responses", "upstream": "Anthropic Messages", "mode": "convert", "status": "planned"},
			{"client": "Anthropic Messages", "upstream": "OpenAI Responses", "mode": "convert", "status": "planned"},
			{"client": "OpenAI Chat Completions", "upstream": "OpenAI Responses", "mode": "convert", "status": "planned"},
			{"client": "Responses→Chat 工具/多模态", "upstream": "OpenAI Chat Completions", "mode": "convert", "status": "planned"},
			{"client": "Eva 网关语音协议 ASR/TTS", "upstream": "腾讯云实时语音", "mode": "convert", "status": "planned"},
			{"client": "Chat / Responses / Messages", "upstream": "Google Gemini", "mode": "convert", "status": "planned"},
		},
		"sse_note": "流式内容是 SSE（text/event-stream）。HTTP 层的分块传输（Transfer-Encoding: chunked）由服务器自动完成，TokenFlux 不另做一条 Chunked 业务路径。",
	})
}
