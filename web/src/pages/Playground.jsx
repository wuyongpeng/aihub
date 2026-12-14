import React, { useEffect, useMemo, useRef, useState } from "react";
import { Alert, Button, Input, Select, Switch, message } from "antd";
import { api, streamApi } from "../api";

const protocols = [
  { value: "chat", label: "Chat Completions" },
  { value: "responses", label: "Responses" },
  { value: "messages", label: "Messages" },
];

function modelID(row) {
  return row.public_id || row.alias;
}

function buildBody(protocol, model, stream, prompt) {
  if (protocol === "responses") {
    const body = { input: prompt, stream };
    if (model) body.model = model;
    return body;
  }
  if (protocol === "messages") {
    const body = { max_tokens: 1024, messages: [{ role: "user", content: prompt }], stream };
    if (model) body.model = model;
    return body;
  }
  const body = { messages: [{ role: "user", content: prompt }], stream };
  if (model) body.model = model;
  return body;
}

function show(value, suffix = "") {
  if (value === null || value === undefined || value === "") return "—";
  return `${value}${suffix}`;
}

export default function Playground() {
  const [models, setModels] = useState([]);
  const [tokens, setTokens] = useState([]);
  const [protocol, setProtocol] = useState("chat");
  const [model, setModel] = useState();
  const [tokenID, setTokenID] = useState();
  const [stream, setStream] = useState(true);
  const [prompt, setPrompt] = useState("");
  const [busy, setBusy] = useState(false);
  // 打字机队列：上游一帧可能带一大段文字，先排队，再按均匀速度逐字显示。
  const queue = useRef({ text: "", reasoning: "" });
  const pendingText = useRef(0);
  const pendingReasoning = useRef(0);
  useEffect(() => {
    if (!busy) return;
    const timer = setInterval(() => {
      const q = queue.current;
      if (!q.text && !q.reasoning) return;
      // 积压越多每次显示越多，最多约 0.5 秒追上真实进度。
      const take = (str) => str.slice(0, Math.max(1, Math.ceil(str.length / 16)));
      const addText = take(q.text);
      const addReasoning = take(q.reasoning);
      q.text = q.text.slice(addText.length);
      q.reasoning = q.reasoning.slice(addReasoning.length);
      setLive((prev) => (prev ? { ...prev, text: prev.text + addText, reasoning: prev.reasoning + addReasoning } : prev));
    }, 30);
    return () => clearInterval(timer);
  }, [busy]);
  const [err, setErr] = useState("");
  const [result, setResult] = useState(null);
  // 流式请求的实时状态：边收边显示正文，并记录首段到达时间、包间隔和保活次数。
  const [live, setLive] = useState(null);

  useEffect(() => {
    Promise.all([api("/me"), api("/models"), api("/tokens", { query: { page_size: 100, status: "active" } })])
      .then(([me, m, t]) => {
        const active = (m.items || []).filter((row) => row.status === "active");
        setModels(active);
        // 默认选中第一个可用模型。
        if (active[0]) setModel(modelID(active[0]));
        // 只列出当前账号自己的令牌，管理员也一样。
        const items = (t.items || []).filter((row) => row.username === me.username);
        setTokens(items);
        if (items[0]) setTokenID(items[0].id);
      })
      .catch((e) => setErr(e.message));
  }, []);

  const modelOptions = useMemo(() => models.map((row) => ({
    value: modelID(row),
    label: `${row.display_name || modelID(row)} · ${modelID(row)}`,
  })), [models]);

  const send = async () => {
    if (!prompt.trim()) {
      message.error("先写一条要发给网关的内容");
      return;
    }
    setBusy(true);
    setErr("");
    setResult(null);
    try {
      const body = {
        protocol,
        token_id: tokenID || 0,
        body: buildBody(protocol, model, stream, prompt.trim()),
      };
      if (stream) {
        queue.current = { text: "", reasoning: "" };
        pendingText.current = 0;
        pendingReasoning.current = 0;
        setLive({ text: "", reasoning: "", deltas: 0, reasoningDeltas: 0, keepalives: 0, firstMs: null, reasoningFirstMs: null, contentFirstMs: null, lastGap: null, maxGap: 0 });
        const data = await streamApi("/playground/stream", body, {
          onDelta: (d) => {
            if (d.kind === "reasoning") {
              queue.current.reasoning += d.text;
              pendingReasoning.current += d.text.length;
            } else {
              queue.current.text += d.text;
              pendingText.current += d.text.length;
            }
            setLive((prev) => ({
              ...prev,
              deltas: prev.deltas + 1,
              reasoningDeltas: prev.reasoningDeltas + (d.kind === "reasoning" ? 1 : 0),
              firstMs: prev.firstMs ?? d.t,
              reasoningFirstMs: d.kind === "reasoning" ? (prev.reasoningFirstMs ?? d.t) : prev.reasoningFirstMs,
              contentFirstMs: d.kind === "reasoning" ? prev.contentFirstMs : (prev.contentFirstMs ?? d.t),
              lastGap: d.gap,
              maxGap: Math.max(prev.maxGap, d.gap || 0),
            }));
          },
          onKeepalive: () => setLive((prev) => ({ ...prev, keepalives: prev.keepalives + 1 })),
        });
        // 结束后把队列里剩下的文字一次放出。
        const rest = queue.current;
        queue.current = { text: "", reasoning: "" };
        setLive((prev) => (prev ? { ...prev, text: prev.text + rest.text, reasoning: prev.reasoning + rest.reasoning } : prev));
        setResult(data);
      } else {
        setLive(null);
        setResult(await api("/playground", { method: "POST", body }));
      }
    } catch (e) {
      setErr(e.message);
    } finally {
      setBusy(false);
    }
  };

  const debug = result?.debug || {};
  const checks = result ? [
    ["转发", debug.status === "success" ? "上游已返回" : (debug.error_code || "失败"), debug.status === "success"],
    ["路由", debug.provider ? `${debug.provider} / ${debug.upstream_model || "—"}` : "没有打到上游", Boolean(debug.provider)],
    ["兜底", debug.retry_count ? `切换了 ${debug.retry_count} 次` : "没有切换上游", true],
    ["计费", debug.cost === null || debug.cost === undefined ? "本次没有算出费用" : `$${Number(debug.cost).toFixed(6)}`, debug.cost !== null && debug.cost !== undefined],
    ["透传", `${result.protocol} · HTTP ${result.http_status}`, result.http_status < 500],
  ] : [];

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1>游乐场</h1>
          <p>网关调试控制台。请求走数据面同一条路径，用来核对转发、路由、兜底、计费和协议透传。</p>
        </div>
      </div>
      {err ? <Alert type="error" showIcon message={err} style={{ marginBottom: 12 }} /> : null}
      <div className="play-grid">
        <div className="panel play-form">
          <label>协议</label>
          <Select value={protocol} options={protocols} onChange={setProtocol} />
          <label>模型</label>
          <Select
            allowClear
            showSearch
            placeholder="留空则使用路由策略里的默认模型"
            value={model}
            options={modelOptions}
            onChange={setModel}
            optionFilterProp="label"
          />
          <label>令牌</label>
          <Select
            placeholder="使用当前账号的启用令牌"
            value={tokenID}
            options={tokens.map((row) => ({ value: row.id, label: `${row.name} · ${row.prefix}` }))}
            onChange={setTokenID}
          />
          <label className="play-switch">
            <span>流式</span>
            <Switch checked={stream} onChange={setStream} />
          </label>
          {!stream ? <p className="hint" style={{ margin: "0 0 8px" }}>流式已关闭，回答会在模型生成结束后一次性显示。</p> : null}
          <label>用户内容</label>
          <Input.TextArea rows={8} value={prompt} onChange={(e) => setPrompt(e.target.value)} placeholder="发给网关的内容" />
          <Button type="primary" loading={busy} onClick={send}>发送到网关</Button>
        </div>
        <div>
          <div className="panel">
            <h3>模型输出</h3>
            {live?.reasoning ? (
              <details className="play-reasoning" open>
                <summary>思考过程（模型输出，{live.reasoning.length} 字）</summary>
                <div>{live.reasoning}</div>
              </details>
            ) : null}
            <div className={"play-output" + (busy && live ? " streaming" : "")}>
              {live ? (live.text || (busy ? "等待首段…" : "这次没有解析出文本，请看原始响应。")) : (result ? (result.text || "这次没有解析出文本，请看原始响应。") : "发送后，这里显示网关返回的文本。")}
            </div>
          </div>
          {live ? (
            <div className="panel">
              <h3>流式过程</h3>
              <dl className="play-meta">
                <div><dt>首段到达</dt><dd>{show(live.firstMs, " ms")}</dd></div>
                <div><dt>思考首字</dt><dd>{show(live.reasoningFirstMs, " ms")}</dd></div>
                <div><dt>正文首字</dt><dd>{show(live.contentFirstMs, " ms")}</dd></div>
                <div><dt>最近包间隔</dt><dd>{show(live.lastGap, " ms")}</dd></div>
                <div><dt>最大包间隔</dt><dd>{show(live.maxGap, " ms")}</dd></div>
                <div><dt>已收到</dt><dd>{live.deltas} 段，其中思考 {live.reasoningDeltas || 0} 段</dd></div>
                <div><dt>待显示</dt><dd>{pendingText.current && queue.current.text ? "正在逐字显示" : "—"}</dd></div>
                <div><dt>保活注释</dt><dd>{live.keepalives} 次</dd></div>
                <div><dt>状态</dt><dd>{busy ? "接收中" : "已结束"}</dd></div>
              </dl>
            </div>
          ) : null}
          <div className="panel">
            <h3>网关核对</h3>
            {result ? checks.map(([name, detail, ok]) => (
              <div key={name} className="play-check">
                <span>{name}</span>
                <strong className={ok ? "ok" : "bad"}>{detail}</strong>
              </div>
            )) : <p className="hint">还没有请求。</p>}
            {result ? (
              <dl className="play-meta">
                <div><dt>请求 ID</dt><dd>{show(result.request_id)}</dd></div>
                <div><dt>请求模型</dt><dd>{show(debug.requested_model || "默认模型")}</dd></div>
                <div><dt>对外模型</dt><dd>{show(debug.public_id || debug.model)}</dd></div>
                <div><dt>排序</dt><dd>{show(debug.sort_strategy)}</dd></div>
                <div><dt>输入 / 输出</dt><dd>{show(debug.input_tokens)} / {show(debug.output_tokens)}</dd></div>
                <div><dt>售价</dt><dd>{show(debug.input_price)} / {show(debug.output_price)}</dd></div>
                <div><dt>耗时</dt><dd>{show(debug.duration_ms, " ms")}</dd></div>
                <div><dt>首字</dt><dd>{show(debug.gateway_ttft_ms, " ms")}</dd></div>
                <div><dt>结束原因</dt><dd>{show(debug.finish_reason)}</dd></div>
                <div><dt>令牌</dt><dd>{show(result.token_name)}</dd></div>
              </dl>
            ) : null}
          </div>
          <div className="panel">
            <h3>原始响应</h3>
            <pre className="play-raw">{result ? result.raw : ""}</pre>
          </div>
        </div>
      </div>
    </div>
  );
}
