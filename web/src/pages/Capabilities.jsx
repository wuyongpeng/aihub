import React, { useEffect, useState } from "react";
import { Alert, Table, Tag } from "antd";
import { api } from "../api";

const statusLabel = {
  implemented: { color: "green", text: "已实现" },
  round1: { color: "blue", text: "本轮新增" },
  planned: { color: "default", text: "尚未实现" },
};

const modeLabel = {
  direct: "直通",
  convert: "转换",
};

export default function Capabilities() {
  const [data, setData] = useState(null);
  const [err, setErr] = useState("");

  useEffect(() => {
    api("/capabilities")
      .then(setData)
      .catch((e) => setErr(e.message));
  }, []);

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1>网关能力</h1>
          <p>
            {data?.product || "TokenFlux"} 是 AI 网关。这里展示核心技术原理，以及客户端协议到上游协议的直通或转换。
            Trace 里可以看到每次调用对应的阶段。
          </p>
        </div>
      </div>
      {err ? <Alert type="error" showIcon message={err} style={{ marginBottom: 12 }} /> : null}
      {data?.sse_note ? <Alert type="info" showIcon message={data.sse_note} style={{ marginBottom: 12 }} /> : null}

      <div className="panel">
        <h3>八项核心技术</h3>
        <div className="limit-grid">
          {(data?.core_capabilities || []).map((item) => (
            <div className="limit-card" key={item.id}>
              <div className="k">{item.name}</div>
              <p className="hint">{item.summary}</p>
              <p className="meta">Trace 阶段：{(item.trace_stages || []).join("、") || "—"}</p>
            </div>
          ))}
        </div>
      </div>

      <div className="panel" style={{ marginTop: 16 }}>
        <h3>协议转换</h3>
        <p className="hint">同协议原样转发标为直通。只有网关改写了帧或请求体时才标为转换。</p>
        <Table
          size="small"
          rowKey={(row, index) => String(index)}
          pagination={false}
          dataSource={data?.protocol_conversions || []}
          columns={[
            { title: "客户端协议", dataIndex: "client", width: 220 },
            { title: "上游协议", dataIndex: "upstream", width: 240 },
            {
              title: "模式",
              dataIndex: "mode",
              width: 90,
              render: (v) => modeLabel[v] || v,
            },
            {
              title: "状态",
              dataIndex: "status",
              width: 110,
              render: (v) => {
                const meta = statusLabel[v] || { color: "default", text: v };
                return <Tag color={meta.color}>{meta.text}</Tag>;
              },
            },
            { title: "说明", dataIndex: "note", render: (v) => v || "—" },
          ]}
        />
      </div>
    </div>
  );
}
