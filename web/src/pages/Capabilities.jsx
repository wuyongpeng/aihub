import React, { useEffect, useMemo, useState } from "react";
import { Alert, Segmented, Table, Tag } from "antd";
import { api } from "../api";

// 一次请求在网关里依次经过的阶段，和 Trace 里的阶段名一致。
const stages = [
  ["receive", "接收请求"],
  ["limit", "限流"],
  ["route", "选择路由"],
  ["connect", "连接上游"],
  ["first_byte", "等待首包"],
  ["stream", "流式转发"],
  ["finish", "结束记账"],
];

const modeLabel = { direct: { text: "直通", color: "green" }, convert: { text: "转换", color: "blue" } };
const statusLabel = { implemented: "已支持", round1: "已支持", planned: "规划中" };

export default function Capabilities() {
  const [data, setData] = useState(null);
  const [err, setErr] = useState("");
  const [stage, setStage] = useState("");
  const [statusFilter, setStatusFilter] = useState("all");

  useEffect(() => {
    api("/capabilities").then(setData).catch((e) => setErr(e.message));
  }, []);

  const capabilities = useMemo(() => {
    const items = data?.core_capabilities || [];
    if (!stage) return items;
    return items.filter((item) => (item.trace_stages || []).includes(stage));
  }, [data, stage]);

  const conversions = useMemo(() => {
    const items = data?.protocol_conversions || [];
    if (statusFilter === "all") return items;
    const supported = statusFilter === "supported";
    return items.filter((item) => (item.status === "planned") !== supported);
  }, [data, statusFilter]);

  return (
    <article className="doc-article">
      <h1>网关能力</h1>
      <p className="doc-lead">
        {data?.product || "TokenFlux"} 是 AI 网关。客户端的请求进来后，网关依次完成鉴权、限流、路由、转发和记账，
        每一步都会记进 Trace。下面是这些能力分别作用在哪个阶段，以及客户端协议到上游协议是怎么对应的。
      </p>
      {err ? <Alert type="error" showIcon message={err} style={{ marginBottom: 12 }} /> : null}

      <h2>一次请求经过的阶段</h2>
      <div className="cap-stages">
        {stages.map(([key, label], index) => (
          <React.Fragment key={key}>
            {index ? <span className="cap-stage-arrow">→</span> : null}
            <button
              type="button"
              className={"cap-stage" + (stage === key ? " active" : "")}
              onClick={() => setStage(stage === key ? "" : key)}
            >
              {label}
            </button>
          </React.Fragment>
        ))}
      </div>
      <p className="hint">
        点击阶段可以只看作用在这个阶段的能力。{stage ? <button type="button" className="cap-reset" onClick={() => setStage("")}>显示全部</button> : null}
      </p>

      <div className="cap-grid">
        {capabilities.map((item) => (
          <div className="cap-card" key={item.id}>
            <h3>{item.name}</h3>
            <p>{item.summary}</p>
            <div className="cap-card-stages">
              {(item.trace_stages || []).map((key) => (
                <Tag key={key} className="api-toc-method" color={stage === key ? "green" : "default"}>
                  {(stages.find(([k]) => k === key) || [key, key])[1]}
                </Tag>
              ))}
            </div>
          </div>
        ))}
      </div>
      {!capabilities.length && data ? <p className="hint">这个阶段没有单独的能力项。</p> : null}

      <h2>协议直通与转换</h2>
      <p className="hint" style={{ marginTop: 0 }}>
        客户端协议和上游协议相同时原样转发，标为直通。网关改写请求体或流式帧时标为转换，目前转换只支持纯文本。
      </p>
      {data?.sse_note ? <p className="doc-note">{data.sse_note}</p> : null}
      <Segmented
        value={statusFilter}
        onChange={setStatusFilter}
        options={[
          { value: "all", label: "全部" },
          { value: "supported", label: "已支持" },
          { value: "planned", label: "规划中" },
        ]}
        style={{ marginBottom: 12 }}
      />
      <div className="api-section">
        <Table
          className="api-table"
          size="small"
          rowKey={(row, index) => String(index)}
          pagination={false}
          dataSource={conversions}
          columns={[
            { title: "客户端协议", dataIndex: "client" },
            {
              title: "方式",
              dataIndex: "mode",
              width: 80,
              render: (v) => <Tag color={modeLabel[v]?.color || "default"}>{modeLabel[v]?.text || v}</Tag>,
            },
            { title: "上游协议", dataIndex: "upstream" },
            {
              title: "状态",
              dataIndex: "status",
              width: 90,
              render: (v) => <Tag color={v === "planned" ? "default" : "green"}>{statusLabel[v] || v}</Tag>,
            },
            { title: "说明", dataIndex: "note", render: (v) => v || "" },
          ]}
        />
      </div>
    </article>
  );
}
