import React, { useEffect, useState } from "react";
import { Alert, Button, Descriptions, Drawer, Select, Space, Table } from "antd";
import { api } from "../api";
import { money, ms, num, when } from "../format";
import { StatusTag } from "../ui";

const FLOW = [
  ["accept", "接收请求", "网关收到请求"],
  ["auth", "校验令牌", "确认令牌有效且未过期"],
  ["body", "读取请求", "解析 JSON 与是否流式"],
  ["model", "解析模型", "确定对外模型与协议"],
  ["limit", "限流", "检查 RPM、TPM 与并发"],
  ["upstream", "调用上游", "按排序策略请求供应商"],
  ["done", "返回结果", "写回客户端并记录用量"],
];

const FAIL_AT = {
  invalid_api_key: "auth",
  invalid_request: "body",
  model_not_found: "model",
  protocol_not_supported_for_model: "model",
  protocol_conversion_unsupported: "model",
  rate_limit_exceeded: "limit",
  concurrency_exceeded: "limit",
  upstream_error: "upstream",
  upstream_timeout_first_byte: "upstream",
  upstream_timeout_idle: "upstream",
  upstream_timeout_total: "upstream",
  provider_circuit_open: "upstream",
  client_disconnected: "upstream",
  internal_error: "upstream",
};

function flowSteps(detail) {
  const failed = detail.status === "success" ? -1 : FLOW.findIndex(([key]) => key === (FAIL_AT[detail.error_code] || "upstream"));
  return FLOW.map(([key, title, hint], i) => {
    if (failed < 0) return { key, title, hint, state: "ok" };
    if (i < failed) return { key, title, hint, state: "ok" };
    if (i === failed) return { key, title, hint: detail.error_code || "请求失败", state: "bad" };
    return { key, title, hint, state: "idle" };
  });
}

function RequestFlow({ detail }) {
  const steps = flowSteps(detail);
  return (
    <ol className="flow">
      {steps.map((step, i) => (
        <li className={`flow-step ${step.state}`} key={step.key} data-step={step.key}>
          <div className="flow-rail">
            <span className="flow-dot" />
            {i < steps.length - 1 ? <span className="flow-line" /> : null}
          </div>
          <div>
            <div className="flow-title">{step.title}</div>
            <p className="flow-hint">{step.hint}</p>
          </div>
        </li>
      ))}
    </ol>
  );
}

export default function Records({ bare = false }) {
  const [accounts, setAccounts] = useState([]);
  const [admin, setAdmin] = useState(false);
  const [models, setModels] = useState([]);
  const [filters, setFilters] = useState({ limit: 20, offset: 0 });
  const [rows, setRows] = useState([]);
  const [total, setTotal] = useState(0);
  const [err, setErr] = useState("");
  const [detail, setDetail] = useState(null);

  useEffect(() => {
    api("/me").then((me) => {
      const isAdmin = me.role === "admin";
      setAdmin(isAdmin);
      if (isAdmin) api("/accounts").then((d) => setAccounts(d.items || [])).catch(() => {});
    }).catch(() => {});
    api("/models").then((d) => setModels(d.items || [])).catch(() => {});
  }, []);

  const load = (f = filters) => {
    api("/usage-records", { query: f })
      .then((d) => { setRows(d.items || []); setTotal(d.total || 0); })
      .catch((e) => setErr(e.message));
  };
  useEffect(() => { load(filters); }, [filters.offset, filters.user_id, filters.protocol, filters.status, filters.model]);

  const set = (patch) => setFilters((f) => ({ ...f, ...patch, offset: 0 }));

  const body = (
    <>
      {err ? <Alert type="error" showIcon message={err} style={{ marginBottom: 12 }} /> : null}
      <p className="hint" style={{ marginTop: 0 }}>只存元数据。Token 未知时显示为破折号，不会被记成 0。</p>
      <Space className="toolbar" wrap>
        {admin ? <Select allowClear placeholder="账号" style={{ width: 140 }} options={accounts.map((a) => ({ value: a.id, label: a.username }))} onChange={(v) => set({ user_id: v })} /> : null}
        <Select allowClear placeholder="协议" style={{ width: 140 }} options={["chat", "responses", "messages"].map((v) => ({ value: v, label: v }))} onChange={(v) => set({ protocol: v })} />
        <Select allowClear placeholder="状态" style={{ width: 120 }} options={[{ value: "success", label: "成功" }, { value: "error", label: "失败" }]} onChange={(v) => set({ status: v })} />
        <Select allowClear placeholder="模型" style={{ width: 160 }} options={models.map((m) => ({ value: m.alias, label: m.alias }))} onChange={(v) => set({ model: v })} />
        <Button type="primary" onClick={() => load({ ...filters, offset: 0 })}>筛选</Button>
      </Space>
      <Table
        className="compact-table"
        size="small"
        rowKey="id"
        dataSource={rows}
        tableLayout="fixed"
        pagination={{
          current: Math.floor((filters.offset || 0) / 20) + 1,
          pageSize: 20,
          total,
          onChange: (page) => setFilters((f) => ({ ...f, offset: (page - 1) * 20 })),
        }}
        columns={[
          { title: "时间", dataIndex: "created_at", render: when, width: 170 },
          ...(admin ? [{ title: "账号", dataIndex: "username" }] : []),
          { title: "用户", dataIndex: "external_user_id", render: (v) => v || "—" },
          { title: "协议", dataIndex: "protocol" },
          { title: "模型", dataIndex: "model_alias" },
          { title: "状态", dataIndex: "status", width: 80, render: (v) => <StatusTag value={v} /> },
          { title: "Token", dataIndex: "total_tokens", render: num },
          { title: "TTFT", dataIndex: "gateway_ttft_ms", render: ms },
          { title: "费用", dataIndex: "cost", render: money },
          { title: "", render: (_, row) => <a onClick={async () => setDetail(await api(`/usage-records/${row.id}`))}>详情</a> },
        ]}
      />
      <Drawer title={detail?.request_id} width={720} open={!!detail} onClose={() => setDetail(null)}>
        {detail ? (
          <>
          <RequestFlow detail={detail} />
          <Descriptions column={1} size="small">
            <Descriptions.Item label="协议">{detail.protocol}</Descriptions.Item>
            <Descriptions.Item label="账号">{detail.username || "—"}</Descriptions.Item>
            <Descriptions.Item label="用户">{detail.external_user_id || "—"}</Descriptions.Item>
            <Descriptions.Item label="会话">{detail.session_id || "—"}</Descriptions.Item>
            <Descriptions.Item label="模型">{detail.model_alias}</Descriptions.Item>
            <Descriptions.Item label="排序策略">{detail.sort_strategy || "—"}</Descriptions.Item>
            <Descriptions.Item label="供应商">{detail.provider || "—"}</Descriptions.Item>
            <Descriptions.Item label="上游模型">{detail.upstream_model || "—"}</Descriptions.Item>
            <Descriptions.Item label="上游请求 ID">{detail.upstream_request_id || "—"}</Descriptions.Item>
            <Descriptions.Item label="流式">{detail.is_stream ? "是" : "否"}</Descriptions.Item>
            <Descriptions.Item label="状态">{detail.status}</Descriptions.Item>
            <Descriptions.Item label="HTTP">{detail.http_status ?? "—"}</Descriptions.Item>
            <Descriptions.Item label="错误码">{detail.error_code || "—"}</Descriptions.Item>
            <Descriptions.Item label="结束原因">{detail.finish_reason || "—"}</Descriptions.Item>
            <Descriptions.Item label="客户端断开">{detail.client_disconnected ? "是" : "否"}</Descriptions.Item>
            <Descriptions.Item label="重试">{detail.retry_count}</Descriptions.Item>
            <Descriptions.Item label="输入 / 输出 / 合计">{num(detail.input_tokens)} / {num(detail.output_tokens)} / {num(detail.total_tokens)}</Descriptions.Item>
            <Descriptions.Item label="缓存读 / 缓存写 / 推理">{num(detail.cached_input_tokens)} / {num(detail.cache_write_tokens)} / {num(detail.reasoning_tokens)}</Descriptions.Item>
            <Descriptions.Item label="价格版本">{detail.price_version_id ?? "—"}</Descriptions.Item>
            <Descriptions.Item label="网关 TTFT">{ms(detail.gateway_ttft_ms)}</Descriptions.Item>
            <Descriptions.Item label="上游 TTFT">{ms(detail.upstream_ttft_ms)}</Descriptions.Item>
            <Descriptions.Item label="内容首 token">{ms(detail.upstream_first_content_ms)}</Descriptions.Item>
            <Descriptions.Item label="总耗时">{ms(detail.total_duration_ms)}</Descriptions.Item>
            <Descriptions.Item label="包间隔 平均 / 最大">{ms(detail.chunk_gap_avg_ms)} / {ms(detail.chunk_gap_max_ms)}</Descriptions.Item>
            <Descriptions.Item label="价格快照">{detail.input_price ?? "—"} / {detail.output_price ?? "—"}</Descriptions.Item>
            <Descriptions.Item label="费用">{money(detail.cost)}</Descriptions.Item>
          </Descriptions>
          </>
        ) : null}
      </Drawer>
    </>
  );
  if (bare) return body;
  return <div className="page">{body}</div>;
}
