// 接口手册的内容。页面只负责渲染，字段含义以网关实际实现为准。
export const errorCodes = [
  ["invalid_api_key", "401", "密钥无效、已吊销、已停用、已过期，或不在该模型的白名单内。出于安全考虑不区分具体原因。"],
  ["model_not_found", "404", "模型不存在或未启用。"],
  ["invalid_request", "400", "JSON 不合法、缺少 model，或请求头参数超长。"],
  ["protocol_not_supported_for_model", "400", "该模型没有开放这个协议，或没有能处理该协议的上游。"],
  ["protocol_conversion_unsupported", "400", "协议转换只支持纯文本，请求里带了 tools 或非文本内容。"],
  ["rate_limit_exceeded", "429", "账号的 RPM、TPM 或每日 token 额度已用完，响应头带 Retry-After。"],
  ["concurrency_exceeded", "429", "账号的并发数已达上限。"],
  ["upstream_error", "502", "上游返回错误，或流式请求的上游没有返回 SSE 正文。"],
  ["upstream_timeout_first_byte", "504", "等待上游首字节超时。"],
  ["upstream_timeout_idle", "504", "流式过程中上游超过空闲时限没有新数据。"],
  ["upstream_timeout_total", "504", "请求超过总时长上限。"],
  ["provider_circuit_open", "503", "该供应商已熔断，等待冷却后自动试探恢复。"],
  ["internal_error", "500", "网关内部错误，可凭 request_id 查看调用过程。"],
];

export const commonHeaders = [
  { name: "X-Request-Id", type: "string", desc: "请求 ID。会原样写到响应头 X-Request-Id、错误体的 request_id、用量记录和调用链。不传时由网关生成 UUID。最长 128 个可见字符，不合法时改用网关生成的值。" },
  { name: "X-End-User-Id", type: "string", desc: "终端用户的外部 ID。同一个 ID 在不同账号下分开统计，最长 128 个字符。" },
  { name: "X-Session-Id", type: "string", desc: "会话 ID，用于按会话查看调用记录，最长 128 个字符。" },
];

export const rateLimitHeaders = [
  ["X-RateLimit-Limit-Requests", "账号的 RPM 上限，只在配置了 RPM 时返回。"],
  ["X-RateLimit-Remaining-Requests", "当前窗口剩余的请求数。"],
  ["X-RateLimit-Reset-Requests", "当前窗口剩余秒数。"],
  ["X-RateLimit-Limit-Tokens / Remaining-Tokens / Reset-Tokens", "TPM 的上限、剩余量和重置秒数。"],
  ["X-RateLimit-Limit-Tokens-Day / Remaining-Tokens-Day / Reset-Tokens-Day", "每日 token 额度的上限、剩余量和重置秒数。"],
  ["X-RateLimit-Limit-Concurrency / Remaining-Concurrency", "并发上限和剩余并发数。"],
  ["Retry-After", "触发限流时建议等待的秒数。"],
];

const chatResponse = `{
  "id": "chatcmpl-123",
  "object": "chat.completion",
  "created": 1700000000,
  "model": "deepseek/deepseek-chat",
  "choices": [
    {
      "index": 0,
      "message": { "role": "assistant", "content": "你好，有什么可以帮你？" },
      "finish_reason": "stop"
    }
  ],
  "usage": { "prompt_tokens": 12, "completion_tokens": 9, "total_tokens": 21 }
}`;

const chatStream = `data: {"id":"chatcmpl-123","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant"},"finish_reason":null}]}

data: {"id":"chatcmpl-123","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"你好"},"finish_reason":null}]}

data: {"id":"chatcmpl-123","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}

data: {"id":"chatcmpl-123","object":"chat.completion.chunk","choices":[],"usage":{"prompt_tokens":12,"completion_tokens":9,"total_tokens":21}}

data: [DONE]
`;

function chatSamples(base, model) {
  return {
    curl: [
      `curl -N ${base}/v1/chat/completions \\ `,
      `  -H "Authorization: Bearer $TOKENFLUX_API_KEY" \\ `,
      `  -H "Content-Type: application/json" \\ `,
      "  -d '{",
      `    "model": "${model}",`,
      `    "messages": [{ "role": "user", "content": "你好" }],`,
      `    "stream": true`,
      "  }'",
    ].join("\n"),
    python: [
      "from openai import OpenAI",
      "",
      `client = OpenAI(base_url="${base}/v1", api_key="<API Key>")`,
      "",
      "stream = client.chat.completions.create(",
      `    model="${model}",`,
      `    messages=[{"role": "user", "content": "你好"}],`,
      "    stream=True,",
      ")",
      "for chunk in stream:",
      "    if chunk.choices and chunk.choices[0].delta.content:",
      "        print(chunk.choices[0].delta.content, end=\"\")",
    ].join("\n"),
    node: [
      `const res = await fetch("${base}/v1/chat/completions", {`,
      '  method: "POST",',
      '  headers: { "Content-Type": "application/json", Authorization: "Bearer <API Key>" },',
      "  body: JSON.stringify({",
      `    model: "${model}",`,
      '    messages: [{ role: "user", content: "你好" }],',
      "    stream: true,",
      "  }),",
      "});",
      "const reader = res.body.getReader();",
      "const decoder = new TextDecoder();",
      "let buffer = '';",
      "while (true) {",
      "  const { value, done } = await reader.read();",
      "  if (done) break;",
      "  buffer += decoder.decode(value, { stream: true });",
      "  const frames = buffer.split('\n\n');",
      "  buffer = frames.pop();",
      "  for (const frame of frames) {",
      "    const line = frame.split('\n').find((l) => l.startsWith('data:'));",
      "    if (!line) continue;",
      "    const data = line.slice(5).trim();",
      "    if (data === '[DONE]') continue;",
      "    const chunk = JSON.parse(data);",
      "    process.stdout.write(chunk.choices?.[0]?.delta?.content ?? '');",
      "  }",
      "}",
    ].join("\n"),
  };
}

export const groups = [
  { title: "对话", items: ["chat", "responses", "messages"] },
  { title: "向量与重排", items: ["embeddings", "rerank"] },
  { title: "决策", items: ["decisions"] },
  { title: "语音", items: ["speech", "transcriptions"] },
  { title: "平台", items: ["models"] },
];

export const endpoints = {
  chat: {
    id: "chat",
    title: "创建对话补全",
    nav: "Chat Completions",
    summary: "为一段对话生成模型回复。接口与 OpenAI Chat Completions 兼容，可以直接使用 OpenAI SDK，把 base_url 换成网关地址。",
    method: "POST",
    path: "/v1/chat/completions",
    auth: "bearer",
    headers: commonHeaders,
    body: [
      { name: "model", type: "string", required: "条件必填", desc: "模型的对外 ID，在模型广场里查看。账号配置了默认模型的路由策略时可以留空。", example: `"deepseek/deepseek-chat"` },
      {
        name: "messages", type: "array<object>", required: "是", desc: "按顺序排列的对话消息。网关原样转发给上游。",
        items: [
          { name: "role", type: "string", required: "是", desc: "消息角色。", example: `"system" | "user" | "assistant" | "tool"` },
          { name: "content", type: "string | array", required: "是", desc: "消息内容。多模态内容按上游的格式传，网关不做转换。", example: `"你好"` },
          { name: "tool_calls", type: "array<object>", required: "否", desc: "assistant 消息里的工具调用记录，同协议直通时透传。" },
        ],
      },
      { name: "stream", type: "boolean", required: "否", default: "false", desc: "为 true 时以 SSE 返回，每个事件到达后立刻推送，以 data: [DONE] 结束。" },
      {
        name: "stream_options", type: "object", required: "否", desc: "流式参数。",
        items: [{ name: "include_usage", type: "boolean", required: "否", desc: "为 true 时最后一个 chunk 带 usage。客户端没有要求 usage 时，网关仍会向上游索取用量用于记账，但不会把这个 chunk 转给客户端。" }],
      },
      { name: "max_tokens", type: "integer", required: "否", desc: "生成 token 的上限，透传给上游。" },
      { name: "temperature", type: "number", required: "否", example: "0.7", desc: "采样温度，透传给上游。" },
      { name: "top_p", type: "number", required: "否", example: "0.7", desc: "核采样阈值，透传给上游。" },
      { name: "stop", type: "string | array<string>", required: "否", desc: "遇到这些序列时停止生成，透传给上游。" },
      { name: "tools", type: "array<object>", required: "否", desc: "工具定义。同协议直通时透传给上游。" },
      { name: "tool_choice", type: "string | object", required: "否", desc: "工具选择策略，透传给上游。" },
      { name: "response_format", type: "object", required: "否", desc: "输出格式，例如 JSON 模式，透传给上游。" },
    ],
    response: {
      json: chatResponse,
      stream: chatStream,
      notes: [
        "流式响应的 Content-Type 是 text/event-stream。网关发出首段正文后，如果上游长时间没有新数据，会发送 SSE 注释 : keepalive 保持连接。",
        "流已经开始后如果上游出错，HTTP 状态保持 200，网关追加一个 data: {\"error\": {...}} 事件。",
      ],
    },
    samples: chatSamples,
  },
  responses: {
    id: "responses",
    title: "创建 Response",
    nav: "Responses",
    summary: "OpenAI Responses 接口。上游支持 Responses 时直通；上游只支持 Chat Completions 时，纯文本请求会被转成 Chat 调用，再把结果转回 Responses 事件。",
    method: "POST",
    path: "/v1/responses",
    auth: "bearer",
    headers: commonHeaders,
    body: [
      { name: "model", type: "string", required: "条件必填", desc: "模型的对外 ID，含义同对话接口。", example: `"deepseek/deepseek-chat"` },
      { name: "input", type: "string | array", required: "是", desc: "输入内容。可以是字符串，也可以是带 role 的消息数组。", example: `"你好"` },
      { name: "instructions", type: "string", required: "否", desc: "系统指令，转换路径下作为 system 消息发送。" },
      { name: "stream", type: "boolean", required: "否", default: "false", desc: "为 true 时返回 Responses 事件流，以 response.completed 结束。" },
      { name: "max_output_tokens", type: "integer", required: "否", desc: "输出 token 上限。" },
      { name: "temperature", type: "number", required: "否", desc: "采样温度。" },
      { name: "tools", type: "array<object>", required: "否", desc: "工具定义。只有上游原生支持 Responses 时可用，走转换路径时返回 400 protocol_conversion_unsupported。" },
    ],
    response: {
      json: `{
  "id": "resp_123",
  "object": "response",
  "status": "completed",
  "model": "deepseek/deepseek-chat",
  "output": [
    {
      "id": "msg_123",
      "type": "message",
      "role": "assistant",
      "status": "completed",
      "content": [{ "type": "output_text", "text": "你好，有什么可以帮你？", "annotations": [] }]
    }
  ],
  "usage": { "input_tokens": 12, "output_tokens": 9, "total_tokens": 21 }
}`,
      stream: `event: response.created
data: {"type":"response.created","response":{"id":"resp_123","status":"in_progress"}}

event: response.output_text.delta
data: {"type":"response.output_text.delta","delta":"你好"}

event: response.completed
data: {"type":"response.completed","response":{"id":"resp_123","status":"completed","usage":{"input_tokens":12,"output_tokens":9,"total_tokens":21}}}`,
      notes: ["直通路径下事件与上游一致。转换路径下网关合成 response.output_text.delta 和 response.completed 两类事件，目前不含工具调用。"],
    },
    samples: (base, model) => ({
      curl: [`curl ${base}/v1/responses \\ `, `  -H "Authorization: Bearer $TOKENFLUX_API_KEY" \\ `, `  -H "Content-Type: application/json" \\ `, "  -d '{", `    "model": "${model}",`, `    "input": "你好"`, "  }'"].join("\n"),
      python: ["from openai import OpenAI", "", `client = OpenAI(base_url="${base}/v1", api_key="<API Key>")`, "", "response = client.responses.create(", `    model="${model}",`, `    input="你好",`, ")", "print(response.output_text)"].join("\n"),
      node: [`const res = await fetch("${base}/v1/responses", {`, `  method: "POST",`, `  headers: { "Content-Type": "application/json", Authorization: "Bearer <API Key>" },`, "  body: JSON.stringify({", `    model: "${model}",`, `    input: "你好",`, "  }),", "});", "console.log((await res.json()).output_text);"].join("\n"),
    }),
  },
  messages: {
    id: "messages",
    title: "创建 Message",
    nav: "Messages (Anthropic)",
    summary: "Anthropic Messages 接口。可以使用 x-api-key 或 Authorization: Bearer 两种鉴权方式，请求原样转发给 Anthropic 兼容的上游。",
    method: "POST",
    path: "/v1/messages",
    auth: "either",
    headers: [{ name: "anthropic-version", type: "string", required: "否", desc: "Anthropic 协议版本，默认 2023-06-01。", example: `"2023-06-01"` }, ...commonHeaders],
    body: [
      { name: "model", type: "string", required: "条件必填", desc: "模型的对外 ID。", example: `"anthropic/claude-sonnet-4"` },
      { name: "max_tokens", type: "integer", required: "是", desc: "输出 token 上限，Anthropic 协议要求必填。", example: "1024" },
      { name: "messages", type: "array<object>", required: "是", desc: "对话消息，格式同 Anthropic Messages。", example: `[{ "role": "user", "content": "你好" }]` },
      { name: "system", type: "string", required: "否", desc: "系统提示。" },
      { name: "stream", type: "boolean", required: "否", default: "false", desc: "为 true 时返回 Anthropic 事件流，以 message_stop 结束。" },
      { name: "temperature", type: "number", required: "否", desc: "采样温度。" },
      { name: "tools", type: "array<object>", required: "否", desc: "工具定义，透传给上游。" },
    ],
    response: {
      json: `{
  "id": "msg_123",
  "type": "message",
  "role": "assistant",
  "model": "anthropic/claude-sonnet-4",
  "content": [{ "type": "text", "text": "你好，有什么可以帮你？" }],
  "stop_reason": "end_turn",
  "usage": { "input_tokens": 12, "output_tokens": 9 }
}`,
      stream: `event: message_start
data: {"type":"message_start","message":{"id":"msg_123","usage":{"input_tokens":12,"output_tokens":1}}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"你好"}}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":9}}

event: message_stop
data: {"type":"message_stop"}`,
      notes: ["输入 token 来自 message_start，输出 token 来自 message_delta，网关把两处 usage 合并后记账。"],
    },
    samples: (base, model) => ({
      curl: [`curl ${base}/v1/messages \\ `, `  -H "x-api-key: $TOKENFLUX_API_KEY" \\ `, `  -H "anthropic-version: 2023-06-01" \\ `, `  -H "Content-Type: application/json" \\ `, "  -d '{", `    "model": "${model}",`, `    "max_tokens": 1024,`, `    "messages": [{ "role": "user", "content": "你好" }]`, "  }'"].join("\n"),
      python: ["import anthropic", "", `client = anthropic.Anthropic(base_url="${base}", api_key="<API Key>")`, "", "message = client.messages.create(", `    model="${model}",`, "    max_tokens=1024,", `    messages=[{"role": "user", "content": "你好"}],`, ")", "print(message.content[0].text)"].join("\n"),
      node: [`const res = await fetch("${base}/v1/messages", {`, `  method: "POST",`, `  headers: { "Content-Type": "application/json", "x-api-key": "<API Key>", "anthropic-version": "2023-06-01" },`, "  body: JSON.stringify({", `    model: "${model}",`, "    max_tokens: 1024,", `    messages: [{ role: "user", content: "你好" }],`, "  }),", "});", "console.log((await res.json()).content[0].text);"].join("\n"),
    }),
  },
  embeddings: {
    id: "embeddings",
    title: "创建 Embedding",
    nav: "Embeddings",
    summary: "把文本转成向量，与 OpenAI Embeddings 接口兼容。模型需要启用 embeddings 协议。",
    method: "POST",
    path: "/v1/embeddings",
    auth: "bearer",
    headers: commonHeaders,
    body: [
      { name: "model", type: "string", required: "是", desc: "模型的对外 ID。", example: `"bge/bge-m3"` },
      { name: "input", type: "string | array<string> | array<integer>", required: "是", desc: "要转向量的文本，可以是字符串或字符串数组。", example: `"你好"` },
      { name: "encoding_format", type: "string", required: "否", desc: "向量编码格式，float 或 base64，透传给上游。", example: `"float"` },
      { name: "dimensions", type: "integer", required: "否", desc: "输出维度，是否支持取决于上游。" },
    ],
    response: { json: `{
  "object": "list",
  "model": "bge/bge-m3",
  "data": [{ "object": "embedding", "index": 0, "embedding": [0.1, 0.2, "..."] }],
  "usage": { "prompt_tokens": 2, "total_tokens": 2 }
}` },
    samples: (base, model) => ({
      curl: [`curl ${base}/v1/embeddings \\ `, `  -H "Authorization: Bearer $TOKENFLUX_API_KEY" \\ `, `  -H "Content-Type: application/json" \\ `, "  -d '{", `    "model": "${model}",`, `    "input": "你好"`, "  }'"].join("\n"),
      python: ["from openai import OpenAI", "", `client = OpenAI(base_url="${base}/v1", api_key="<API Key>")`, "", "embedding = client.embeddings.create(", `    model="${model}",`, `    input="你好",`, ")", "print(len(embedding.data[0].embedding))"].join("\n"),
      node: [`const res = await fetch("${base}/v1/embeddings", {`, `  method: "POST",`, `  headers: { "Content-Type": "application/json", Authorization: "Bearer <API Key>" },`, "  body: JSON.stringify({", `    model: "${model}",`, `    input: "你好",`, "  }),", "});", "console.log((await res.json()).data[0].embedding.length);"].join("\n"),
    }),
  },
  rerank: {
    id: "rerank",
    title: "重排文档",
    nav: "Rerank",
    summary: "对一组文档按和查询的相关度重新排序，与 Cohere Rerank 接口兼容，SiliconFlow、Jina、DashScope 等厂商的重排接口也是这个格式。网关原样转发，模型需要开放 rerank 协议。",
    method: "POST",
    path: "/v1/rerank",
    auth: "bearer",
    headers: commonHeaders,
    body: [
      { name: "model", type: "string", required: "是", desc: "重排模型的对外 ID。", example: `"bge/bge-reranker-v2-m3"` },
      { name: "query", type: "string", required: "是", desc: "用来比较相关度的查询文本。", example: `"什么是流式输出"` },
      { name: "documents", type: "array<string>", required: "是", desc: "待排序的文档，通常是召回阶段取回的候选。", example: `["文档一", "文档二"]` },
      { name: "top_n", type: "integer", required: "否", desc: "只返回得分最高的前 n 个结果。", example: "3" },
      { name: "return_documents", type: "boolean", required: "否", desc: "是否在结果里带原文，默认 false。", example: "false" },
    ],
    response: {
      json: `{
  "results": [
    { "index": 1, "relevance_score": 0.98 },
    { "index": 0, "relevance_score": 0.42 }
  ],
  "meta": { "tokens": { "input_tokens": 128, "output_tokens": 0 } }
}`,
      notes: [
        "results 按 relevance_score 从高到低排列，index 是文档在请求里的下标。",
        "响应结构以上游为准，网关不改写。部分厂商把 token 用量放在 usage 而不是 meta.tokens，两种写法都会计入用量记录。",
      ],
    },
    samples: (base, model) => ({
      curl: [`curl ${base}/v1/rerank \\\\ `, `  -H "Authorization: Bearer $TOKENFLUX_API_KEY" \\\\ `, `  -H "Content-Type: application/json" \\\\ `, "  -d '{", `    "model": "${model}",`, `    "query": "什么是流式输出",`, `    "documents": ["服务端按事件逐步推送", "今天天气晴"],`, `    "top_n": 3`, "  }'"].join("\n"),
      python: ["import requests", "", `res = requests.post(`, `    "${base}/v1/rerank",`, `    headers={"Authorization": "Bearer <API Key>"},`, `    json={`, `        "model": "${model}",`, `        "query": "什么是流式输出",`, `        "documents": ["服务端按事件逐步推送", "今天天气晴"],`, "    },", ")", "print(res.json()['results'][0]['index'])"].join("\n"),
      node: [`const res = await fetch("${base}/v1/rerank", {`, `  method: "POST",`, `  headers: { "Content-Type": "application/json", Authorization: "Bearer <API Key>" },`, "  body: JSON.stringify({", `    model: "${model}",`, `    query: "什么是流式输出",`, `    documents: ["服务端按事件逐步推送", "今天天气晴"],`, "  }),", "});", "console.log((await res.json()).results[0].index);"].join("\n"),
    }),
  },
  decisions: {
    id: "decisions",
    title: "决策",
    nav: "Decisions",
    summary: "决策接口，别名 /v1/systemone。请求体必须包含 model，其余字段按决策上游的接口定义，网关原样转发，不解析也不改写业务字段。",
    method: "POST",
    path: "/v1/decisions",
    auth: "either",
    headers: commonHeaders,
    body: [
      { name: "model", type: "string", required: "是", desc: "决策模型的对外 ID。", example: `"eva/decision"` },
      { name: "其他字段", type: "object", required: "按上游", desc: "决策上游定义的输入，例如待判断的选项和上下文。网关只替换 model，其余字段原样转发。", example: `{ ... }` },
    ],
    response: { json: `{ "error": "示例取决于上游" }`, notes: ["响应由决策上游返回，网关原样转发。上游返回非 2xx 时，对外是 502 upstream_error。"] },
    samples: (base, model) => ({
      curl: [`curl ${base}/v1/decisions \\\\ `, `  -H "Authorization: Bearer $TOKENFLUX_API_KEY" \\\\ `, `  -H "Content-Type: application/json" \\\\ `, "  -d '{", `    "model": "${model}",`, `    "...": "按决策上游的接口定义填写"`, "  }'"].join("\n"),
      python: ["import requests", "", `res = requests.post(`, `    "${base}/v1/decisions",`, `    headers={"Authorization": "Bearer <API Key>"},`, `    json={"model": "${model}", ...},`, ")", "print(res.json())"].join("\n"),
      node: [`const res = await fetch("${base}/v1/decisions", {`, `  method: "POST",`, `  headers: { "Content-Type": "application/json", Authorization: "Bearer <API Key>" },`, `  body: JSON.stringify({ model: "${model}", ... }),`, "});", "console.log(await res.json());"].join("\n"),
    }),
  },
  speech: {
    id: "speech",
    title: "生成语音",
    nav: "Speech (TTS)",
    summary: "把文本合成语音，与 OpenAI Audio Speech 接口兼容。网关会根据供应商配置直通网关语音协议，或转换成豆包官方的实时 TTS。",
    method: "POST",
    path: "/v1/audio/speech",
    auth: "bearer",
    headers: commonHeaders,
    body: [
      { name: "model", type: "string", required: "是", desc: "TTS 模型的对外 ID。", example: `"doubao/seed-tts"` },
      { name: "input", type: "string", required: "是", desc: "要合成的文本。", example: `"你好，欢迎使用 TokenFlux。"` },
      { name: "voice", type: "string", required: "否", desc: "音色，默认 zh_female_vv_uranus_bigtts。可选值取决于上游。", example: `"zh_female_vv_uranus_bigtts"` },
      { name: "response_format", type: "string", required: "否", default: "mp3", desc: "音频格式，默认 mp3，可选值取决于上游。" },
    ],
    response: { binary: "响应正文是音频二进制，Content-Type 按实际格式返回，例如 audio/mpeg。会话结束但没有拿到音频时返回 502 upstream_error。" },
    samples: (base, model) => ({
      curl: [`curl ${base}/v1/audio/speech \\ `, `  -H "Authorization: Bearer $TOKENFLUX_API_KEY" \\ `, `  -H "Content-Type: application/json" \\ `, "  -d '{", `    "model": "${model}",`, `    "input": "你好，欢迎使用 TokenFlux。",`, `    "voice": "zh_female_vv_uranus_bigtts"`, "  }' \\", `  -o speech.mp3`].join("\n"),
      python: ["from openai import OpenAI", "", `client = OpenAI(base_url="${base}/v1", api_key="<API Key>")`, "", "with client.audio.speech.with_streaming_response.create(", `    model="${model}",`, `    voice="zh_female_vv_uranus_bigtts",`, `    input="你好，欢迎使用 TokenFlux。",`, ") as response:", "    response.stream_to_file('speech.mp3')"].join("\n"),
      node: [`const res = await fetch("${base}/v1/audio/speech", {`, `  method: "POST",`, `  headers: { "Content-Type": "application/json", Authorization: "Bearer <API Key>" },`, "  body: JSON.stringify({", `    model: "${model}",`, `    input: "你好，欢迎使用 TokenFlux。",`, "  }),", "});", "await fs.writeFile('speech.mp3', Buffer.from(await res.arrayBuffer()));"].join("\n"),
    }),
  },
  transcriptions: {
    id: "transcriptions",
    title: "语音转文字",
    nav: "Transcriptions (ASR)",
    summary: "上传音频并转成文字，与 OpenAI Audio Transcriptions 接口兼容。请求用 multipart/form-data。",
    method: "POST",
    path: "/v1/audio/transcriptions",
    auth: "bearer",
    headers: commonHeaders,
    body: [
      { name: "file", type: "file", required: "是", desc: "音频文件。网关按 PCM 发给上游实时识别。" },
      { name: "model", type: "string", required: "是", desc: "ASR 模型的对外 ID。", example: `"doubao/seed-asr"` },
    ],
    response: { json: `{ "text": "你好，欢迎使用 TokenFlux。" }` },
    samples: (base, model) => ({
      curl: [`curl ${base}/v1/audio/transcriptions \\ `, `  -H "Authorization: Bearer $TOKENFLUX_API_KEY" \\ `, `  -F "model=${model}" \\ `, `  -F "file=@audio.wav"`].join("\n"),
      python: ["from openai import OpenAI", "", `client = OpenAI(base_url="${base}/v1", api_key="<API Key>")`, "", "with open(\"audio.wav\", \"rb\") as audio:", "    transcription = client.audio.transcriptions.create(", `        model="${model}",`, "        file=audio,", "    )", "print(transcription.text)"].join("\n"),
      node: [`const form = new FormData();`, `form.append("model", "${model}");`, `form.append("file", new Blob([await fs.readFile('audio.wav')]), 'audio.wav');`, "", `const res = await fetch("${base}/v1/audio/transcriptions", {`, `  method: "POST",`, `  headers: { Authorization: "Bearer <API Key>" },`, "  body: form,", "});", "console.log((await res.json()).text);"].join("\n"),
    }),
  },
  models: {
    id: "models",
    title: "列出模型",
    nav: "Models",
    summary: "列出当前令牌可以调用的模型。令牌设置了白名单时，只返回白名单内的模型。",
    method: "GET",
    path: "/v1/models",
    auth: "bearer",
    headers: commonHeaders,
    body: [],
    response: { json: `{
  "object": "list",
  "data": [
    { "id": "deepseek/deepseek-chat", "object": "model", "owned_by": "aihub" },
    { "id": "anthropic/claude-sonnet-4", "object": "model", "owned_by": "aihub" }
  ]
}` },
    samples: (base) => ({
      curl: [`curl ${base}/v1/models \\ `, `  -H "Authorization: Bearer $TOKENFLUX_API_KEY"`].join("\n"),
      python: ["from openai import OpenAI", "", `client = OpenAI(base_url="${base}/v1", api_key="<API Key>")`, "", "for model in client.models.list().data:", "    print(model.id)"].join("\n"),
      node: [`const res = await fetch("${base}/v1/models", {`, `  headers: { Authorization: "Bearer <API Key>" },`, "});", "console.log((await res.json()).data.map((m) => m.id));"].join("\n"),
    }),
  },
};

export function sampleModel(endpoint, base, model) {
  return endpoint.samples(base, model);
}

