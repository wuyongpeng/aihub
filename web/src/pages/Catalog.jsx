import React, { useEffect, useMemo, useState } from "react";
import { Alert, Button, Drawer, Input, Radio, Select, Table, Tag, message } from "antd";
import { api } from "../api";

const endpointLabel = { chat: "Chat", responses: "Responses", messages: "Messages", embeddings: "Embeddings", rerank: "Rerank", decisions: "Decisions" };
const categories = [
  { value: "", label: "全部" },
  { value: "text", label: "文本" },
  { value: "image", label: "图片" },
  { value: "audio", label: "语音" },
  { value: "embedding", label: "向量" },
  { value: "decision", label: "决策" },
];
const categoryLabel = Object.fromEntries(categories.filter((item) => item.value).map((item) => [item.value, item.label]));

function priceText(value, currency) {
  if (value === null || value === undefined || value === "") return "暂无数据";
  const amount = Number(value);
  const shown = Number.isNaN(amount) ? value : amount;
  return `¥${shown}`;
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

function day(value) {
  if (!value) return "暂无数据";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "暂无数据";
  return date.toLocaleDateString("zh-CN");
}

const familyLogos = [
  { key: "deepseek", src: "/logos/deepseek.svg", test: (text) => text.includes("deepseek") },
  { key: "glm", src: "/logos/glm.png", test: (text) => text.includes("glm") || text.includes("zhipu") || text.includes("chatglm") },
  { key: "minimax", src: "/logos/minimax.svg", test: (text) => text.includes("minimax") },
  { key: "kimi", src: "/logos/kimi.svg", test: (text) => text.includes("kimi") || text.includes("moonshot") },
  { key: "qwen", src: "/logos/qwen.svg", test: (text) => text.includes("qwen") || text.includes("tongyi") },
  { key: "hy", src: "/logos/hy.png", test: (text) => text.includes("hunyuan") || /(^|[^a-z0-9])hy([0-9-]|$|[^a-z0-9])/.test(text) },
  { key: "mimo", src: "/logos/mimo.png", test: (text) => text.includes("mimo") || text.includes("xiaomi") },
  { key: "doubao", src: "/logos/doubao.svg", test: (text) => text.includes("doubao") },
  { key: "longcat", src: "/logos/longcat.png", test: (text) => text.includes("longcat") || text.includes("meituan") },
];

function logoOf(row) {
  const text = [row?.author, row?.public_id, row?.display_name, row?.model_name].filter(Boolean).join(" ").toLowerCase();
  const hit = familyLogos.find((item) => item.test(text));
  return hit?.src || row?.logo_url || "";
}

function Mark({ row, name }) {
  const src = row ? logoOf(row) : logoOf({ author: name, display_name: name });
  const letter = (row?.author || row?.display_name || name || "?").slice(0, 1);
  return (
    <div className="plaza-mark">
      {src ? <img src={src} alt="" /> : letter}
    </div>
  );
}

function Tags({ row, tokenID }) {
  return (
    <div className="plaza-tags">
      <Tag color={row.status === "available" ? "green" : "default"}>{row.status === "available" ? "可用" : "停用"}</Tag>
      {row.category ? <Tag>{categoryLabel[row.category] || row.category}</Tag> : null}
      {(row.endpoints || []).map((name) => <Tag key={name}>{endpointLabel[name] || name}</Tag>)}
      {tokenID && row.available_for_token === false ? <Tag>此令牌不可用</Tag> : null}
    </div>
  );
}

function ModelCard({ row, tokenID, onOpen }) {
  return (
    <button type="button" className="plaza-card" onClick={() => onOpen(row)}>
      <Mark row={row} />
      <h3>{row.display_name}</h3>
      <p className="hint">{row.author || "未标注厂商"} · {row.public_id}</p>
      <p>输入 {priceText(row.input_price, row.currency)} · 输出 {priceText(row.output_price, row.currency)}</p>
      <Tags row={row} tokenID={tokenID} />
    </button>
  );
}

function buildBody(protocol, model, prompt) {
  if (protocol === "responses") return { model, input: prompt };
  if (protocol === "messages") return { model, max_tokens: 1024, messages: [{ role: "user", content: prompt }] };
  return { model, messages: [{ role: "user", content: prompt }] };
}

export default function Catalog() {
  const [admin, setAdmin] = useState(false);
  const [routing, setRouting] = useState(false);
  const [tokens, setTokens] = useState([]);
  const [tokenID, setTokenID] = useState();
  const [status, setStatus] = useState("available");
  const [author, setAuthor] = useState();
  const [endpoint, setEndpoint] = useState();
  const [category, setCategory] = useState("");
  const [view, setView] = useState("group");
  const [q, setQ] = useState("");
  const [page, setPage] = useState(1);
  const [rows, setRows] = useState([]);
  const [authors, setAuthors] = useState([]);
  const [total, setTotal] = useState(0);
  const [base, setBase] = useState(null);
  const [detail, setDetail] = useState(null);
  const [protocol, setProtocol] = useState("chat");
  const [prompt, setPrompt] = useState("");
  const [answer, setAnswer] = useState("");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const pageSize = view === "list" ? 20 : 100;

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
        category,
        q,
        page,
        page_size: pageSize,
        token_id: tokenID,
        preview_as_user: admin ? "1" : undefined,
      },
    }).then((d) => {
      setRows(d.items || []);
      setAuthors(d.authors || []);
      setTotal(d.total || 0);
    }).catch((e) => {
      // 选中的令牌已被删除或不属于当前账号时，去掉令牌筛选重新加载。
      if (e.status === 404 && tokenID) setTokenID(undefined);
      else setErr(e.message);
    });
  };
  useEffect(() => { load(); }, [status, author, endpoint, category, q, page, tokenID, admin, pageSize]);

  const selected = tokens.find((item) => item.id === tokenID);
  const blocked = tokenState(selected);
  const protocols = useMemo(() => {
    const list = base?.protocols || [];
    return Object.fromEntries(list.map((item) => [item.name, item]));
  }, [base]);
  const groups = useMemo(() => {
    const map = new Map();
    rows.forEach((row) => {
      const key = row.author || "未标注厂商";
      if (!map.has(key)) map.set(key, []);
      map.get(key).push(row);
    });
    return [...map.entries()];
  }, [rows]);

  const openDetail = (row) => {
    setDetail(row);
    setAnswer("");
    setPrompt("");
    setProtocol((row.endpoints || [])[0] || "chat");
  };

  const tryModel = async () => {
    if (!detail || !prompt.trim()) {
      message.error("先写一条要发送的内容");
      return;
    }
    setBusy(true);
    setErr("");
    try {
      const data = await api("/playground", {
        method: "POST",
        body: {
          protocol,
          token_id: tokenID || 0,
          body: buildBody(protocol, detail.public_id, prompt.trim()),
        },
      });
      setAnswer(data.text || data.raw || "这次没有返回文本。");
    } catch (e) {
      setErr(e.message);
    } finally {
      setBusy(false);
    }
  };

  const endpointInfo = protocols[protocol];
  const domain = base?.base_url || "";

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
        <Radio.Group value={view} onChange={(e) => { setView(e.target.value); setPage(1); }} optionType="button" options={[
          { label: "分组", value: "group" },
          { label: "卡片", value: "card" },
          { label: "列表", value: "list" },
        ]} />
      </div>
      {err ? <Alert type="error" showIcon message={err} style={{ marginBottom: 12 }} /> : null}
      <div className="plaza-chips">
        {categories.map((item) => (
          <button key={item.value || "all"} type="button" className={category === item.value ? "plaza-chip active" : "plaza-chip"} onClick={() => { setCategory(item.value); setPage(1); }}>
            {item.label}
          </button>
        ))}
      </div>
      <div className="plaza-toolbar">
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
          placeholder="厂商"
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
      {!rows.length ? <p className="hint">暂无数据</p> : null}
      {view === "group" ? groups.map(([name, items]) => (
        <section className="plaza-group" key={name}>
          <h2><Mark name={name} row={items[0]} />{name}</h2>
          <div className="plaza-grid">
            {items.map((row) => <ModelCard key={row.id} row={row} tokenID={tokenID} onOpen={openDetail} />)}
          </div>
        </section>
      )) : null}
      {view === "card" ? (
        <div className="plaza-grid">
          {rows.map((row) => <ModelCard key={row.id} row={row} tokenID={tokenID} onOpen={openDetail} />)}
        </div>
      ) : null}
      {view === "list" ? (
        <Table
          className="compact-table"
          rowKey="id"
          size="small"
          dataSource={rows}
          pagination={{ current: page, pageSize, total, onChange: setPage }}
          onRow={(row) => ({ onClick: () => openDetail(row) })}
          columns={[
            { title: "模型", dataIndex: "display_name", render: (value, row) => <span className="plaza-name"><Mark row={row} />{value}</span> },
            { title: "对外模型 ID", dataIndex: "public_id" },
            { title: "厂商", dataIndex: "author", render: (value) => value || "未标注厂商" },
            { title: "类型", dataIndex: "category", render: (value) => categoryLabel[value] || "暂无数据" },
            { title: "状态", dataIndex: "status", render: (value) => (value === "available" ? "可用" : "停用") },
            { title: "输入价格", render: (_, row) => priceText(row.input_price, row.currency) },
            { title: "输出价格", render: (_, row) => priceText(row.output_price, row.currency) },
            { title: "接口", render: (_, row) => (row.endpoints || []).map((name) => endpointLabel[name] || name).join("、") || "暂无数据" },
          ]}
        />
      ) : null}
      {view !== "list" && total > pageSize ? (
        <p className="hint">当前显示第 {page} 页，共 {total} 个模型。<Button size="small" disabled={page <= 1} onClick={() => setPage(page - 1)}>上一页</Button> <Button size="small" disabled={page * pageSize >= total} onClick={() => setPage(page + 1)}>下一页</Button></p>
      ) : null}
      <Drawer title={detail?.display_name || "模型详情"} width={720} open={Boolean(detail)} onClose={() => setDetail(null)}>
        {detail ? (
          <div className="catalog-detail">
            <div className="drawer-hero">
              <Mark row={detail} />
              <div>
                <h2>{detail.display_name}</h2>
                <p className="hint">{detail.author || "未标注厂商"}</p>
                <Tags row={detail} tokenID={tokenID} />
              </div>
            </div>
            <div className="drawer-card">
              <h3>模型介绍</h3>
              <p>{detail.description || "暂无数据"}</p>
              <p>发布日期：{day(detail.released_at)}</p>
              <p>接入日期：{day(detail.created_at)}</p>
              <p>模型状态：{detail.status === "available" ? "可用" : "停用"}</p>
              <p>厂商详情：{detail.vendor_url ? <a href={detail.vendor_url} target="_blank" rel="noreferrer">{detail.vendor_url}</a> : "暂无数据"}</p>
            </div>
            <div className="drawer-card">
              <h3>接入参数</h3>
              <div className="access-row"><span>API 域名</span><span>{domain || "暂无数据"}</span>{domain ? <Button size="small" onClick={() => copyText(domain)}>复制</Button> : null}</div>
              <div className="access-row"><span>API 路径</span><span>{endpointInfo?.path || "暂无数据"}</span>{endpointInfo?.path ? <Button size="small" onClick={() => copyText(endpointInfo.path)}>复制</Button> : null}</div>
              <div className="access-row"><span>API Key</span><span>{selected?.prefix ? `${selected.prefix}… 完整密钥只在创建令牌时显示一次` : "暂无数据"}</span></div>
              <div className="access-row"><span>模型 ID</span><span>{detail.public_id}</span><Button size="small" onClick={() => copyText(detail.public_id)}>复制</Button></div>
              <Select
                style={{ width: 180, marginTop: 8 }}
                value={protocol}
                onChange={setProtocol}
                options={(detail.endpoints || []).map((name) => ({ value: name, label: endpointLabel[name] || name }))}
              />
            </div>
            <div className="drawer-card">
              <h3>模型能力</h3>
              <p>调用协议：{(detail.endpoints || []).map((name) => endpointLabel[name] || name).join("、") || "暂无数据"}</p>
              <p>上下文窗口：{detail.context_window ? `${detail.context_window}` : "暂无数据"}</p>
              <p>能力：{(detail.capabilities || []).length ? detail.capabilities.join("、") : "暂无数据"}</p>
            </div>
            <div className="drawer-card">
              <h3>计费规则</h3>
              <p>价格按每百万 token 计。输入 {priceText(detail.input_price, detail.currency)}，输出 {priceText(detail.output_price, detail.currency)}。</p>
              {detail.cached_input_price !== undefined ? <p>缓存输入：{priceText(detail.cached_input_price, detail.currency)}</p> : null}
              {detail.reasoning_price !== undefined ? <p>推理：{priceText(detail.reasoning_price, detail.currency)}</p> : null}
              {(detail.provider_prices || []).length ? (detail.provider_prices || []).map((row) => (
                <p key={row.provider}>
                  {row.provider}：输入 {priceText(row.input_price, row.currency)}，输出 {priceText(row.output_price, row.currency)}。
                  {row.requests ? ` 熔断${row.state_text || "正常"}（${row.circuit_state || "closed"}），近 24 小时错误率 ${Math.round((row.error_rate || 0) * 1000) / 10}%` : ` 熔断${row.state_text || "正常"}（${row.circuit_state || "closed"}），近 24 小时暂无调用`}
                  {row.avg_ttft_ms != null ? `，平均首包 ${Math.round(row.avg_ttft_ms)} 毫秒` : ""}
                </p>
              )) : <p className="hint">暂无数据</p>}
            </div>
            <div className="drawer-card">
              <h3>在线体验</h3>
              <Input.TextArea rows={4} value={prompt} onChange={(e) => setPrompt(e.target.value)} placeholder="输入要发送的内容" />
              <Button style={{ marginTop: 8 }} loading={busy} disabled={Boolean(blocked) || detail.available_for_token === false || detail.status !== "available"} onClick={tryModel}>发送</Button>
              <div className="play-output" style={{ marginTop: 8 }}>{answer || "发送后，这里显示返回文本。"}</div>
            </div>
          </div>
        ) : null}
      </Drawer>
    </div>
  );
}
