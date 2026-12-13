import React, { useEffect, useState } from "react";
import { Alert, Radio, Table } from "antd";
import { CartesianGrid, Legend, Line, LineChart, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts";
import { api } from "../api";
import { money, ms, num, pct, when } from "../format";
import { StatusTag } from "../ui";

function tick(bucket, range) {
  const d = new Date(bucket);
  if (Number.isNaN(d.getTime())) return "";
  const p = (n) => String(n).padStart(2, "0");
  if (range === "today") return `${p(d.getHours())}:${p(d.getMinutes())}`;
  return `${p(d.getMonth() + 1)}-${p(d.getDate())}`;
}

function TrendChart({ rows, range }) {
  if (!rows.length) return null;
  const data = rows.map((r) => ({
    label: tick(r.bucket, range),
    time: when(r.bucket),
    requests: Number(r.requests) || 0,
    errors: Number(r.errors) || 0,
  }));
  return (
    <div className="trend-chart">
      <ResponsiveContainer width="100%" height="100%">
        <LineChart data={data} margin={{ top: 8, right: 16, left: 0, bottom: 0 }}>
          <CartesianGrid strokeDasharray="3 3" />
          <XAxis dataKey="label" />
          <YAxis allowDecimals={false} />
          <Tooltip labelFormatter={(_, payload) => payload?.[0]?.payload?.time || ""} />
          <Legend />
          <Line type="linear" dataKey="requests" name="调用" stroke="#1f6f64" strokeWidth={2} dot={{ r: 3 }} activeDot={{ r: 5 }} />
          <Line type="linear" dataKey="errors" name="错误" stroke="#d4534a" strokeWidth={2} dot={{ r: 3 }} activeDot={{ r: 5 }} />
        </LineChart>
      </ResponsiveContainer>
    </div>
  );
}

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
        <div className="stat"><div className="k">活跃项目</div><div className="v">{num(data?.active_projects)}</div></div>
        <div className="stat"><div className="k">可用模型</div><div className="v">{num(data?.available_models)}</div></div>
        <div className="stat"><div className="k">可用供应商</div><div className="v">{num(data?.available_providers)}</div></div>
      </div>
      <div className="panel">
        <h3>趋势</h3>
        <TrendChart rows={data?.trend || []} range={range} />
        {(data?.trend || []).length ? (
          <Table
            size="small"
            pagination={false}
            rowKey={(row) => row.bucket}
            dataSource={data.trend}
            columns={[
              { title: "时间", dataIndex: "bucket", render: when },
              { title: "调用", dataIndex: "requests", render: num },
              { title: "Token", dataIndex: "tokens", render: num },
              { title: "错误", dataIndex: "errors", render: num },
            ]}
          />
        ) : <p className="hint">这段时间没有数据</p>}
      </div>
      <div className="split">
        <div className="panel"><h3>按项目</h3><Bars rows={data?.by_project || []} /></div>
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
      <div className="split">
        <div className="panel">
          <h3>最近调用</h3>
          <Table size="small" pagination={false} rowKey="id" dataSource={data?.recent || []} columns={[
            { title: "时间", dataIndex: "created_at", render: when },
            { title: "模型", dataIndex: "model_alias" },
            { title: "状态", dataIndex: "status", render: (v) => <StatusTag value={v} /> },
          ]} />
        </div>
        <div className="panel">
          <h3>最近错误</h3>
          <Table size="small" pagination={false} rowKey="id" dataSource={data?.recent_errors || []} columns={[
            { title: "时间", dataIndex: "created_at", render: when },
            { title: "模型", dataIndex: "model_alias" },
            { title: "错误码", dataIndex: "error_code", render: (v) => v || "—" },
          ]} />
        </div>
      </div>
    </div>
  );
}
