import React, { useEffect, useState } from "react";
import { Alert, Radio, Table } from "antd";
import { api } from "../api";
import { money, ms, num, pct } from "../format";

function Bars({ rows }) {
  const max = Math.max(1, ...rows.map((r) => Number(r.requests) || 0));
  if (!rows.length) return <p className="hint">这段时间没有数据</p>;
  return rows.map((r) => (
    <div className="bar-row" key={r.name || r.code}>
      <span>{r.name || r.code}</span>
      <div className="bar-track"><div className="bar" style={{ width: `${(Number(r.requests || r.count) / max) * 100}%` }} /></div>
      <span className="meta">{num(r.requests || r.count)}</span>
    </div>
  ));
}

export default function Overview() {
  const [range, setRange] = useState("7d");
  const [data, setData] = useState(null);
  const [err, setErr] = useState("");

  useEffect(() => {
    setErr("");
    api("/overview", { query: range === "today" ? { range: "today" } : {} })
      .then(setData)
      .catch((e) => setErr(e.message));
  }, [range]);

  const s = data?.summary || {};
  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1>总览</h1>
          <p>{range === "today" ? "今天 0 点至今" : "近 7 天"}的调用、Token、费用和首包延迟。</p>
        </div>
        <Radio.Group value={range} onChange={(e) => setRange(e.target.value)} optionType="button" options={[
          { label: "今天", value: "today" },
          { label: "近 7 天", value: "7d" },
        ]} />
      </div>
      {err ? <Alert type="error" showIcon message={err} /> : null}
      <div className="stat-grid">
        <div className="stat"><div className="k">调用量</div><div className="v">{num(s.requests)}</div></div>
        <div className="stat"><div className="k">Token</div><div className="v">{num(s.total_tokens)}</div></div>
        <div className="stat"><div className="k">费用</div><div className="v">{money(s.cost)}</div></div>
        <div className="stat"><div className="k">成功率</div><div className="v">{pct(s.success_rate)}</div></div>
        <div className="stat"><div className="k">平均 TTFT</div><div className="v">{ms(s.avg_ttft_ms)}</div></div>
        <div className="stat"><div className="k">P95 TTFT</div><div className="v">{ms(s.p95_ttft_ms)}</div></div>
      </div>
      <div className="split">
        <div className="panel"><h3>按产品</h3><Bars rows={data?.by_application || []} /></div>
        <div className="panel"><h3>按协议</h3><Bars rows={data?.by_protocol || []} /></div>
      </div>
      <div className="split">
        <div className="panel"><h3>按模型</h3><Bars rows={data?.by_model || []} /></div>
        <div className="panel">
          <h3>错误码</h3>
          <Table
            size="small"
            pagination={false}
            rowKey="code"
            dataSource={data?.by_error || []}
            columns={[
              { title: "错误码", dataIndex: "code" },
              { title: "次数", dataIndex: "count", render: num },
            ]}
          />
        </div>
      </div>
    </div>
  );
}
