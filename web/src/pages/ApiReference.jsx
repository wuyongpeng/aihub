import React, { useEffect, useMemo, useState } from "react";
import { Alert, Button, Select, Table, Tabs, Tag, message } from "antd";
import { Link, useNavigate, useParams } from "react-router-dom";
import { api } from "../api";
import { endpoints, errorCodes, groups, rateLimitHeaders, sampleModel } from "../apiReference";

const methodColor = { POST: "blue", GET: "green" };

function CopyButton({ text, size = "small" }) {
  return (
    <Button
      size={size}
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(text);
          message.success("已复制");
        } catch {
          message.error("复制失败，请手动选择文本");
        }
      }}
    >
      复制
    </Button>
  );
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

const typeText = { string: "string", number: "number", integer: "integer", boolean: "boolean", object: "object", file: "file" };

function ParamTable({ rows }) {
  const columns = [
    { title: "参数", dataIndex: "name", width: 200, render: (v, row) => <code className="api-param">{row.nested ? "└ " : ""}{v}</code> },
    { title: "类型", dataIndex: "type", width: 170, render: (v) => <span className="api-type">{typeText[v] || v}</span> },
    { title: "必填", dataIndex: "required", width: 80, render: (v) => (v === "是" ? <Tag color="red">必填</Tag> : (v === "条件必填" ? <Tag color="orange">条件必填</Tag> : <span className="hint">否</span>)) },
    {
      title: "说明",
      render: (_, row) => (
        <div className="api-desc">
          <div>{row.desc}</div>
          {row.default ? <div className="api-meta">默认 <code>{row.default}</code></div> : null}
          {row.example ? <div className="api-meta">示例 <code>{row.example}</code></div> : null}
        </div>
      ),
    },
  ];
  const data = [];
  for (const row of rows) {
    data.push(row);
    for (const item of row.items || []) data.push({ ...item, nested: true });
  }
  return (
    <Table
      className="api-table"
      size="small"
      rowKey={(row) => (row.nested ? "nested-" : "") + row.name}
      pagination={false}
      dataSource={data}
      columns={columns}
    />
  );
}

function Section({ title, extra, children }) {
  return (
    <section className="api-section">
      <div className="api-section-head">
        <h2>{title}</h2>
        {extra}
      </div>
      {children}
    </section>
  );
}

export default function ApiReference() {
  const { id } = useParams();
  const navigate = useNavigate();
  const endpoint = endpoints[id] || endpoints.chat;
  const [base, setBase] = useState("");
  const [baseSource, setBaseSource] = useState("");
  const [models, setModels] = useState([]);
  const [model, setModel] = useState();
  const [err, setErr] = useState("");

  useEffect(() => {
    api("/gateway-endpoint")
      .then((d) => { setBase(d.base_url || ""); setBaseSource(d.source || ""); })
      .catch((e) => setErr(e.message));
    api("/models", { query: { page_size: 100 } })
      .then((d) => {
        const items = (d.items || []).filter((m) => m.status === "active").map((m) => m.public_id || m.alias);
        setModels(items);
        setModel(items[0]);
      })
      .catch(() => {});
  }, []);

  const shownBase = base || "https://<网关地址>";
  const shownModel = model || "<模型ID>";
  const samples = useMemo(() => sampleModel(endpoint, shownBase, shownModel), [endpoint, shownBase, shownModel]);
  const url = shownBase + endpoint.path;

  const authText = {
    bearer: { header: "Authorization: Bearer <API Key>", note: "在请求头里携带令牌页签发的 API Key。" },
    either: { header: "x-api-key: <API Key>  或  Authorization: Bearer <API Key>", note: "两种鉴权方式任选一种，令牌在令牌页签发。" },
  }[endpoint.auth];

  return (
    <div className="page api-page">
      <div className="page-head">
        <div>
          <h1>接口手册</h1>
          <p>数据面接口的参数、响应、错误码和调用示例。接入地址取自当前网关配置，示例里的模型可以切换。</p>
        </div>
        <Link to="/playground"><Button>去游乐场调试</Button></Link>
      </div>
      {err ? <Alert type="error" showIcon message={err} style={{ marginBottom: 12 }} /> : null}
      <div className="api-layout">
        <aside className="api-toc">
          {groups.map((group) => (
            <div className="api-toc-group" key={group.title}>
              <div className="api-toc-label">{group.title}</div>
              {group.items.map((key) => (
                <button
                  key={key}
                  type="button"
                  className={"api-toc-item" + (endpoints[key].id === endpoint.id ? " active" : "")}
                  onClick={() => navigate("/api-reference/" + key)}
                >
                  <Tag color={methodColor[endpoints[key].method]} className="api-toc-method">{endpoints[key].method}</Tag>
                  <span>{endpoints[key].nav}</span>
                </button>
              ))}
            </div>
          ))}
        </aside>
        <main className="api-main">
          <div className="api-title">
            <h2>{endpoint.title}</h2>
            <p>{endpoint.summary}</p>
          </div>
          <div className="api-endpoint">
            <Tag color={methodColor[endpoint.method]} className="api-method">{endpoint.method}</Tag>
            <code className="api-path">{endpoint.path}</code>
            <CopyButton text={url} />
          </div>
          <div className="api-base">
            <span className="hint">接入地址</span>
            <code>{shownBase}</code>
            {baseSource === "config" ? <span className="hint">来自 server.public_base_url</span> : (baseSource ? <span className="hint">来自当前请求的 Host</span> : null)}
            <CopyButton text={shownBase} />
          </div>

          <Section title="鉴权">
            <CodeBlock title="请求头" code={authText.header} />
            <p className="hint" style={{ margin: "8px 0 0" }}>{authText.note} 模型不在令牌白名单内时，同样返回 invalid_api_key。</p>
          </Section>

          <Section title="请求头参数">
            <ParamTable rows={endpoint.headers} />
          </Section>

          {endpoint.body.length ? (
            <Section title={endpoint.method === "GET" ? "查询参数" : "请求体"}>
              <ParamTable rows={endpoint.body} />
            </Section>
          ) : null}

          <Section title="响应">
            {endpoint.response.json || endpoint.response.stream || endpoint.response.binary ? (
              endpoint.response.stream ? (
                <Tabs
                  size="small"
                  items={[
                    { key: "json", label: "非流式", children: <CodeBlock title="JSON" code={endpoint.response.json} /> },
                    { key: "stream", label: "流式 SSE", children: <CodeBlock title="text/event-stream" code={endpoint.response.stream} /> },
                  ]}
                />
              ) : endpoint.response.binary ? (
                <p className="api-binary">{endpoint.response.binary}</p>
              ) : (
                <CodeBlock title="JSON" code={endpoint.response.json} />
              )
            ) : null}
            {endpoint.response.notes ? (
              <ul className="api-notes">
                {endpoint.response.notes.map((note) => <li key={note}>{note}</li>)}
              </ul>
            ) : null}
          </Section>

          <Section title="限流响应头" extra={<span className="hint">只在账号配置了对应上限时返回</span>}>
            <Table
              className="api-table"
              size="small"
              rowKey="key"
              pagination={false}
              dataSource={rateLimitHeaders.map((row) => ({ key: row[0], name: row[0], desc: row[1] }))}
              columns={[
                { title: "响应头", dataIndex: "name", width: 360, render: (v) => <code className="api-param">{v}</code> },
                { title: "说明", dataIndex: "desc" },
              ]}
            />
          </Section>

          <Section title="错误码" extra={<span className="hint">一种错误码只对应一个 HTTP 状态</span>}>
            <p className="hint" style={{ marginTop: 0 }}>
              Chat、Responses 等接口的错误体是 {"{ \"error\": { \"message\", \"type\", \"code\", \"request_id\" } }"}，
              Messages 接口是 {"{ \"type\": \"error\", \"error\": { \"type\", \"message\" }, \"request_id\" }"}。
              流式响应已经开始后，错误以 SSE 事件追加，HTTP 状态保持 200。
            </p>
            <Table
              className="api-table"
              size="small"
              rowKey="key"
              pagination={false}
              dataSource={errorCodes.map((row) => ({ key: row[0], code: row[0], status: row[1], desc: row[2] }))}
              columns={[
                { title: "错误码", dataIndex: "code", width: 260, render: (v) => <code className="api-param">{v}</code> },
                { title: "HTTP", dataIndex: "status", width: 80 },
                { title: "说明", dataIndex: "desc" },
              ]}
            />
          </Section>

          <Section
            title="代码示例"
            extra={models.length ? (
              <span className="api-sample-model">
                <span className="hint">示例模型</span>
                <Select size="small" style={{ width: 260 }} value={model} options={models.map((m) => ({ value: m, label: m }))} onChange={setModel} />
              </span>
            ) : null}
          >
            <Tabs
              size="small"
              items={["curl", "python", "node"].map((key) => ({
                key,
                label: { curl: "cURL", python: "Python", node: "Node.js" }[key],
                children: <CodeBlock title={{ curl: "bash", python: "python", node: "javascript" }[key]} code={samples[key]} />,
              }))}
            />
          </Section>
        </main>
      </div>
    </div>
  );
}

