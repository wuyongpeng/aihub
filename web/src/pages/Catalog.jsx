import React, { useEffect, useMemo, useState } from "react";
import { Alert, Button, Drawer, Input, Select, Table, Tag, message } from "antd";
import { api } from "../api";

const endpointLabel = { chat: "Chat", responses: "Responses", messages: "Messages" };

function priceText(value, currency) {
  if (value === null || value === undefined || value === "") return "—";
  const unit = currency || "";
  return `${value} ${unit}`.trim();
}

function tokenState(token) {
  if (!token) return "";
  if (token.status === "disabled") return "已停用";
  if (token.status === "revoked") return "已吊销";
  if (token.expires_at && new Date(token.expires_at).getTime() <= Date.now()) return "已过期";
  if (token.status !== "active") return token.status;
  return "";
}

function usable(token) {
  return token && !tokenState(token);
}

async function copyText(value) {
  try {
    await navigator.clipboard.writeText(value);
    message.success("已复制");
  } catch {
    message.error("复制失败");
  }
}

function curlExample(endpoint, model) {
  if (!endpoint) return "";
  if (endpoint.name === "messages") {
    return `curl ${endpoint.url} \\
  -H "x-api-key: YOUR_TOKEN" \\
  -H "anthropic-version: 2023-06-01" \\
  -H "content-type: application/json" \\
  -d '{"model":"${model}","max_tokens":1024,"messages":[{"role":"user","content":"你好"}]}'`;
  }
  const body = endpoint.name === "responses"
    ? `{"model":"${model}","input":"你好"}`
    : `{"model":"${model}","messages":[{"role":"user","content":"你好"}]}`;
  return `curl ${endpoint.url} \\
  -H "Authorization: Bearer YOUR_TOKEN" \\
  -H "content-type: application/json" \\
  -d '${body}'`;
}

export default function Catalog() {
  const [admin, setAdmin] = useState(false);
  const [routing, setRouting] = useState(false);
  const [tokens, setTokens] = useState([]);
  const [tokenID, setTokenID] = useState();
  const [status, setStatus] = useState("available");
  const [author, setAuthor] = useState();
  const [endpoint, setEndpoint] = useState();
  const [q, setQ] = useState("");
  const [page, setPage] = useState(1);
  const [rows, setRows] = useState([]);
  const [authors, setAuthors] = useState([]);
  const [total, setTotal] = useState(0);
  const [base, setBase] = useState(null);
  const [detail, setDetail] = useState(null);
  const [err, setErr] = useState("");

  useEffect(() => {
    api("/me").then((me) => {
      setAdmin(me.role === "admin");
      setRouting(true);
    }).catch((e) => setErr(e.message));
    api("/tokens", { query: { page_size: 100 } }).then((d) => {
      const items = d.items || [];
      setTokens(items);
      const first = items.find(usable);
      if (first) setTokenID(first.id);
    }).catch((e) => setErr(e.message));
    api("/gateway-endpoint").then(setBase).catch((e) => setErr(e.message));
  }, []);

  const load = () => {
    api("/catalog/models", {
      query: {
        status,
        author,
        endpoint,
        q,
        page,
        page_size: 20,
        token_id: tokenID,
        preview_as_user: admin ? "1" : undefined,
      },
    }).then((d) => {
      setRows(d.items || []);
      setAuthors(d.authors || []);
      setTotal(d.total || 0);
    }).catch((e) => setErr(e.message));
  };
  useEffect(() => { load(); }, [status, author, endpoint, q, page, tokenID, admin]);

  const selected = tokens.find((item) => item.id === tokenID);
  const blocked = tokenState(selected);
  const protocols = useMemo(() => {
    const list = base?.protocols || [];
    return Object.fromEntries(list.map((item) => [item.name, item]));
  }, [base]);

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1>模型广场</h1>
          <p>
            模型 ID 带供应商前缀时，请求将固定使用该供应商。不带前缀的模型名由平台选择供应商，选择规则参考
            {routing ? <a href="/routing">路由策略</a> : "路由策略"}
            设置。
            {admin ? " 当前是用户看到的内容预览，只读。" : ""}
          </p>
        </div>
      </div>
      {err ? <Alert type="error" showIcon message={err} style={{ marginBottom: 12 }} /> : null}
      <div className="toolbar">
        <Select
          allowClear
          placeholder="选择令牌"
          style={{ width: 260 }}
          value={tokenID}
          onChange={(value) => { setTokenID(value); setPage(1); }}
          options={tokens.map((item) => ({
            value: item.id,
            label: tokenState(item) ? `${item.name}（${tokenState(item)}）` : item.name,
          }))}
        />
        <Select
          style={{ width: 120 }}
          value={status}
          onChange={(value) => { setStatus(value); setPage(1); }}
          options={[{ value: "available", label: "可用" }, { value: "all", label: "全部" }]}
        />
        <Select
          allowClear
          placeholder="作者"
          style={{ width: 160 }}
          value={author}
          onChange={(value) => { setAuthor(value); setPage(1); }}
          options={authors.map((name) => ({ value: name, label: name }))}
        />
        <Select
          allowClear
          placeholder="接口"
          style={{ width: 140 }}
          value={endpoint}
          onChange={(value) => { setEndpoint(value); setPage(1); }}
          options={[
            { value: "chat", label: "Chat" },
            { value: "responses", label: "Responses" },
            { value: "messages", label: "Messages" },
          ]}
        />
        <Input.Search
          allowClear
          placeholder="搜索对外 ID 或显示名称"
          style={{ width: 240 }}
          onSearch={(value) => { setQ(value); setPage(1); }}
        />
      </div>
      {blocked ? <Alert type="warning" showIcon style={{ marginBottom: 12 }} message={`当前令牌${blocked}，无法调用任何模型。`} /> : null}
      <Table
        className="compact-table"
        rowKey="id"
        size="small"
        dataSource={rows}
        pagination={{ current: page, pageSize: 20, total, onChange: setPage }}
        columns={[
          {
            title: "对外模型 ID",
            dataIndex: "public_id",
            render: (value) => (
              <span className="catalog-id">
                <span>{value}</span>
                <Button size="small" onClick={() => copyText(value)}>复制</Button>
              </span>
            ),
          },
          { title: "显示名称", dataIndex: "display_name" },
          { title: "状态", dataIndex: "status", width: 90, render: (value) => <Tag color={value === "available" ? "green" : "default"}>{value === "available" ? "可用" : "停用"}</Tag> },
          { title: "输入价格 / 百万 token", width: 160, render: (_, row) => priceText(row.input_price, row.currency) },
          { title: "输出价格 / 百万 token", width: 160, render: (_, row) => priceText(row.output_price, row.currency) },
          {
            title: "支持的接口",
            render: (_, row) => (row.endpoints || []).map((name) => <Tag key={name}>{endpointLabel[name] || name}</Tag>),
          },
          { title: "上下文长度", width: 110, render: () => "" },
          {
            title: "令牌",
            width: 130,
            render: (_, row) => (tokenID && row.available_for_token === false ? <Tag>此令牌不可用</Tag> : null),
          },
          {
            title: "",
            width: 80,
            render: (_, row) => <Button size="small" disabled={row.status !== "available"} onClick={() => setDetail(row)}>详情</Button>,
          },
        ]}
      />
      <Drawer title="模型详情" width={640} open={Boolean(detail)} onClose={() => setDetail(null)}>
        {detail ? (
          <div className="catalog-detail">
            <div className="catalog-id">
              <strong>{detail.public_id}</strong>
              <Button size="small" onClick={() => copyText(detail.public_id)}>复制</Button>
            </div>
            <p>{detail.display_name} · {detail.status === "available" ? "可用" : "停用"}</p>
            <p>输入价格：{priceText(detail.input_price, detail.currency)} / 百万 token</p>
            <p>输出价格：{priceText(detail.output_price, detail.currency)} / 百万 token</p>
            {detail.cached_input_price !== undefined ? <p>缓存价格：{priceText(detail.cached_input_price, detail.currency)} / 百万 token</p> : null}
            {detail.reasoning_price !== undefined ? <p>推理价格：{priceText(detail.reasoning_price, detail.currency)} / 百万 token</p> : null}
            <p>支持的接口：{(detail.endpoints || []).map((name) => endpointLabel[name] || name).join("、") || "—"}</p>
            {(detail.provider_prices || []).length ? (
              <div>
                <p>各供应商当前对外价格</p>
                {(detail.provider_prices || []).map((row) => (
                  <p key={row.provider}>
                    {row.provider}：输入 {priceText(row.input_price, row.currency)}，输出 {priceText(row.output_price, row.currency)} / 百万 token。
                    {row.requests ? ` 连接${row.state_text || "正常"}，近 24 小时错误率 ${Math.round((row.error_rate || 0) * 1000) / 10}%` : ` 连接${row.state_text || "正常"}，近 24 小时暂无调用`}
                    {row.avg_ttft_ms != null ? `，平均首包 ${Math.round(row.avg_ttft_ms)} 毫秒` : ""}
                  </p>
                ))}
              </div>
            ) : <p className="hint">暂无数据</p>}
            {(detail.endpoints || []).map((name) => (
              <div key={name} className="panel">
                <h3>{endpointLabel[name] || name}</h3>
                <pre className="play-raw">{curlExample(protocols[name], detail.public_id)}</pre>
              </div>
            ))}
          </div>
        ) : null}
      </Drawer>
    </div>
  );
}
