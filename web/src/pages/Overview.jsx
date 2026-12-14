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

const dimName = { concurrency: "并发", rpm: "每分钟次数", tpm: "每分钟 Token", tpd: "今日 Token" };

function usedTone(used, limit) {
  const ratio = used / limit;
  if (ratio > 0.8) return "#d4534a";
  if (ratio >= 0.5) return "#d48806";
  return "#1f6f64";
}

function LimitCards({ data, accountID, onAccount }) {
  const items = data?.items || [];
  return (
    <div className="panel">
      <div className="page-head" style={{ marginBottom: 12 }}>
        <h3 style={{ margin: 0 }}>限流状态</h3>
        {data?.accounts ? (
          <select value={accountID || data.account_id || ""} onChange={(e) => onAccount(e.target.value)}>
            {data.accounts.map((item) => <option key={item.id} value={item.id}>{item.username}</option>)}
          </select>
        ) : null}
      </div>
      {!items.length ? <p className="hint">{data?.empty || "暂无数据"}</p> : (
        <div className="limit-grid">
          {items.map((item) => {
            const limit = Number(item.limit) || 0;
            const used = Number(item.used) || 0;
            const remaining = Number(item.remaining) || 0;
            const name = dimName[item.dimension] || item.dimension;
            if (limit <= 0) {
              return (
                <div className="limit-card" key={item.dimension}>
                  <div>
                    <div className="k">{name}</div>
                    <p className="hint">{name}未设置上限。当前已用 {used}。</p>
                  </div>
                </div>
              );
            }
            const color = usedTone(used, limit);
            const pctUsed = Math.min(100, (used / limit) * 100);
            return (
              <div className="limit-card" key={item.dimension}>
                <div className="limit-ring" style={{ background: `conic-gradient(${color} ${pctUsed}%, #d5dbd8 0)` }}>
                  <div className="limit-ring-inner">
                    <strong style={{ color }}>{used}</strong>
                    <span>已用</span>
                  </div>
                </div>
                <div>
                  <div className="k">{name}</div>
                  <p className="limit-nums">已用 {used} / 上限 {limit}</p>
                  <p className="hint">剩余 {remaining}</p>
                </div>
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}

export default function Overview() {
  const [range, setRange] = useState("7d");
  const [data, setData] = useState(null);
  const [limits, setLimits] = useState(null);
  const [trend, setTrend] = useState(null);
  const [accountID, setAccountID] = useState();
  const [latency, setLatency] = useState(null);
  const [quota, setQuota] = useState(null);
  const [err, setErr] = useState("");

  useEffect(() => {
    setErr("");
    api("/overview", { query: range === "today" ? { range: "today" } : {} })
      .then(setData)
      .catch((e) => setErr(e.message));
    api("/latency-stats", { query: { days: range === "today" ? 1 : 7 } })
      .then(setLatency)
      .catch(() => setLatency(null));
  }, [range]);

  useEffect(() => {
    let stop = false;
    const load = () => {
      api("/rate-limits", { query: { account_id: accountID } })
        .then((d) => { if (!stop) setLimits(d); })
        .catch(() => { if (!stop) setLimits({ items: [], empty: "暂无数据" }); });
    };
    load();
    const timer = setInterval(load, 5000);
    return () => { stop = true; clearInterval(timer); };
  }, [accountID]);

  useEffect(() => {
    api("/cost-trend", { query: { account_id: accountID } })
      .then(setTrend)
      .catch(() => setTrend({ items: [] }));
  }, [accountID]);

  useEffect(() => {
    api("/me").then(setQuota).catch(() => setQuota(null));
  }, []);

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
      <LimitCards data={limits} accountID={accountID} onAccount={setAccountID} />
      <div className="panel">
        <h3>费用趋势</h3>
        {(trend?.items || []).length ? (
          <div className="trend-chart">
            <ResponsiveContainer width="100%" height="100%">
              <LineChart data={(trend.items || []).map((row) => ({ ...row, limit: trend.tpd_limit || null }))} margin={{ top: 8, right: 16, left: 0, bottom: 0 }}>
                <CartesianGrid strokeDasharray="3 3" />
                <XAxis dataKey="day" />
                <YAxis />
                <Tooltip />
                <Legend />
                <Line type="linear" dataKey="tokens" name="Token" stroke="#1f6f64" dot={false} />
                <Line type="linear" dataKey="cost" name="费用" stroke="#3d6f9e" dot={false} />
                {trend.tpd_limit ? <Line type="linear" dataKey="limit" name="今日 Token 上限" stroke="#c48a1a" dot={false} /> : null}
              </LineChart>
            </ResponsiveContainer>
          </div>
        ) : <p className="hint">暂无数据</p>}
      </div>
      <div className="stat-grid">
        <div className="stat"><div className="k">调用量</div><div className="v">{num(s.requests)}</div></div>
        <div className="stat"><div className="k">Token</div><div className="v">{num(s.total_tokens)}</div></div>
        <div className="stat"><div className="k">费用</div><div className="v">{money(s.cost)}</div></div>
        {quota ? <div className="stat"><div className="k">今日费用额度</div><div className="v">{money(quota.spent_today)} / {quota.daily_spend_limit ? money(quota.daily_spend_limit) : "不限"}</div></div> : null}
        {quota ? <div className="stat"><div className="k">总费用额度</div><div className="v">{money(quota.spent_total)} / {quota.total_spend_limit ? money(quota.total_spend_limit) : "不限"}</div></div> : null}
        <div className="stat"><div className="k">成功率</div><div className="v">{pct(s.success_rate)}</div></div>
        <div className="stat"><div className="k">平均 TTFT</div><div className="v">{ms(s.avg_ttft_ms)}</div></div>
        <div className="stat"><div className="k">P95 TTFT</div><div className="v">{ms(s.p95_ttft_ms)}</div></div>
        <div className="stat"><div className="k">活跃账号</div><div className="v">{num(data?.active_users)}</div></div>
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
        <div className="panel"><h3>按账号</h3><Bars rows={data?.by_user || []} /></div>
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
      {latency?.items?.length ? (
        <div className="panel" style={{ marginBottom: 16 }}>
          <h3>模型延迟分位数</h3>
          <p className="hint">首包和总时长的 p50 / p95 / p99，单位毫秒，按模型和供应商统计，最近 {latency.days} 天。</p>
          <Table size="small" pagination={false} rowKey={(row) => row.model + "/" + row.provider}
            dataSource={latency.items}
            columns={[
              { title: "模型", dataIndex: "model" },
              { title: "供应商", dataIndex: "provider", render: (v) => v || "—" },
              { title: "请求数", dataIndex: "requests", align: "right" },
              { title: "错误率", dataIndex: "error_rate", align: "right", render: (v) => (v == null ? "—" : (v * 100).toFixed(1) + "%") },
              { title: "首包 p50", dataIndex: "ttft_p50_ms", align: "right", render: ms },
              { title: "首包 p95", dataIndex: "ttft_p95_ms", align: "right", render: ms },
              { title: "首包 p99", dataIndex: "ttft_p99_ms", align: "right", render: ms },
              { title: "总时长 p50", dataIndex: "total_p50_ms", align: "right", render: ms },
              { title: "总时长 p95", dataIndex: "total_p95_ms", align: "right", render: ms },
              { title: "总时长 p99", dataIndex: "total_p99_ms", align: "right", render: ms },
            ]}
          />
        </div>
      ) : null}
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
