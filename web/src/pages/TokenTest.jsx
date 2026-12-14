import React, { useEffect, useMemo, useState } from "react";
import { Alert, Input, Select } from "antd";
import { useLocation } from "react-router-dom";
import { api } from "../api";
import { CopyButton } from "./ApiReference";

const protocols = [
  { key: "chat", title: "OpenAI Chat Completions", path: "/v1/chat/completions" },
  { key: "responses", title: "OpenAI Responses", path: "/v1/responses" },
  { key: "messages", title: "Anthropic Messages", path: "/v1/messages" },
];

function shellQuote(value) {
  return `'${String(value).replace(/'/g, `'\\''`)}'`;
}

function pyQuote(value) {
  return JSON.stringify(String(value));
}

function curlSample(base, key, model, protocol) {
  const url = `${base}${protocol.path}`;
  if (protocol.key === "messages") {
    return [
      `curl ${url} \\`,
      `  -H ${shellQuote("x-api-key: " + key)} \\`,
      `  -H "anthropic-version: 2023-06-01" \\`,
      `  -H "Content-Type: application/json" \\`,
      `  -d ${shellQuote(JSON.stringify({ model, max_tokens: 64, messages: [{ role: "user", content: "你好" }] }))}`,
    ].join("\n");
  }
  const body = protocol.key === "responses"
    ? { model, input: "你好" }
    : { model, messages: [{ role: "user", content: "你好" }] };
  return [
    `curl ${url} \\`,
    `  -H ${shellQuote("Authorization: Bearer " + key)} \\`,
    `  -H "Content-Type: application/json" \\`,
    `  -d ${shellQuote(JSON.stringify(body))}`,
  ].join("\n");
}

function pythonSample(base, key, model, protocol) {
  const url = `${base}${protocol.path}`;
  const headers = protocol.key === "messages"
    ? { "x-api-key": key, "anthropic-version": "2023-06-01", "Content-Type": "application/json" }
    : { Authorization: "Bearer " + key, "Content-Type": "application/json" };
  const body = protocol.key === "responses"
    ? { model, input: "你好" }
    : protocol.key === "messages"
      ? { model, max_tokens: 64, messages: [{ role: "user", content: "你好" }] }
      : { model, messages: [{ role: "user", content: "你好" }] };
  return [
    "import json",
    "import urllib.error",
    "import urllib.request",
    "",
    `url = ${pyQuote(url)}`,
    `body = json.dumps(${JSON.stringify(body)}, ensure_ascii=False).encode()`,
    "req = urllib.request.Request(",
    "    url,",
    "    data=body,",
    "    method=\"POST\",",
    `    headers=${JSON.stringify(headers, null, 4).replace(/\n/g, "\n    ")},`,
    ")",
    "try:",
    "    with urllib.request.urlopen(req) as resp:",
    "        print(resp.status)",
    "        print(resp.read().decode())",
    "except urllib.error.HTTPError as err:",
    "    print(err.code)",
    "    print(err.read().decode())",
  ].join("\n");
}

function CodeBlock({ title, code }) {
  return (
    <div className="api-code">
      <div className="api-code-head">
        <span>{title}</span>
        <CopyButton text={code} />
      </div>
      <pre>{code}</pre>
    </div>
  );
}

async function loadModels() {
  const items = [];
  let page = 1;
  for (;;) {
    const data = await api("/catalog/models", { query: { status: "available", page, page_size: 100 } });
    items.push(...(data.items || []));
    if (items.length >= (data.total || 0) || !(data.items || []).length) break;
    page += 1;
  }
  return items;
}

export default function TokenTest() {
  const location = useLocation();
  const [base, setBase] = useState("");
  const [models, setModels] = useState([]);
  const [key, setKey] = useState(location.state?.key || "");
  const [picked, setPicked] = useState({});
  const [err, setErr] = useState("");

  useEffect(() => {
    api("/gateway-endpoint").then((d) => setBase((d.base_url || "").replace(/\/$/, ""))).catch((e) => {
      if (e.status !== 401) setErr(e.message);
    });
    loadModels().then(setModels).catch((e) => {
      if (e.status !== 401) setErr(e.message);
    });
  }, []);

  const shownBase = base || "https://<网关地址>";
  const shownKey = key.trim() || "<API Key>";

  const sections = useMemo(() => protocols.map((protocol) => {
    const choices = models.filter((row) => (row.endpoints || []).includes(protocol.key));
    const model = picked[protocol.key] || choices[0]?.public_id || "<模型ID>";
    return { protocol, choices, model };
  }), [models, picked]);

  return (
    <article className="doc-article">
      <h1>用令牌测试接口</h1>
      <p className="doc-lead">
        新建令牌后，用下面的 curl 或 Python 直接调用。三种协议都要换成该模型已经开放的对外 ID。Python 示例只用标准库，不用先安装 SDK。
      </p>
      {err ? <Alert type="error" showIcon message={err} style={{ marginBottom: 12 }} /> : null}
      <p>接入地址：<code>{shownBase}</code>。模型 ID 在模型广场查看。令牌明文只在创建时显示一次，粘贴到下面后，示例会带上这枚令牌。</p>
      <Input.Password
        placeholder="粘贴刚创建的 API Key"
        value={key}
        onChange={(e) => setKey(e.target.value)}
        style={{ maxWidth: 520, marginBottom: 16 }}
      />
      {sections.map(({ protocol, choices, model }) => (
        <section key={protocol.key} style={{ marginBottom: 28 }}>
          <h2>{protocol.title}</h2>
          <p><code>POST {protocol.path}</code></p>
          {models.length && !choices.length ? (
            <Alert type="warning" showIcon message="当前没有开放这个协议的可用模型。" style={{ marginBottom: 12 }} />
          ) : (
            <Select
              showSearch
              placeholder="选择模型"
              style={{ width: 360, marginBottom: 12 }}
              value={choices.some((row) => row.public_id === model) ? model : undefined}
              options={choices.map((row) => ({ value: row.public_id, label: row.public_id }))}
              onChange={(value) => setPicked((prev) => ({ ...prev, [protocol.key]: value }))}
            />
          )}
          <CodeBlock title="curl" code={curlSample(shownBase, shownKey, model, protocol)} />
          <div style={{ height: 12 }} />
          <CodeBlock title="python" code={pythonSample(shownBase, shownKey, model, protocol)} />
        </section>
      ))}
      <p className="hint">成功时返回 JSON。模型没有开放对应协议时，返回 protocol_not_supported_for_model。Anthropic 接口也可以改用 Authorization: Bearer。</p>
    </article>
  );
}
