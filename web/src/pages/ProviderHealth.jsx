import React, { useEffect, useState } from "react";
import { Alert, Radio, Table } from "antd";
import { CartesianGrid, Legend, Line, LineChart, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts";
import { api } from "../api";

export default function ProviderHealth() {
  const [window, setWindow] = useState("24h");
  const [items, setItems] = useState([]);
  const [err, setErr] = useState("");

  useEffect(() => {
    api("/provider-health", { query: { window } })
      .then((d) => setItems(d.items || []))
      .catch((e) => setErr(e.message));
  }, [window]);

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1>供应商健康</h1>
          <p>这里只展示熔断状态、错误率和首包时间。默认看近 24 小时，按小时汇总；也可以改看近 1 小时，按分钟汇总。</p>
        </div>
        <Radio.Group value={window} onChange={(e) => setWindow(e.target.value)} optionType="button" options={[
          { label: "近 24 小时", value: "24h" },
          { label: "近 1 小时", value: "1h" },
        ]} />
      </div>
      {err ? <Alert type="error" showIcon message={err} /> : null}
      {!items.length ? <p className="hint">暂无数据</p> : items.map((item) => {
        const series = (item.series || []).map((row) => ({
          label: new Date(row.bucket).toLocaleString("zh-CN", { hour12: false, month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit" }),
          ttft: row.avg_ttft_ms == null ? null : Number(row.avg_ttft_ms),
          errors: row.error_rate == null ? null : Math.round(Number(row.error_rate) * 1000) / 10,
        }));
        return (
          <div className="panel" key={item.id}>
            <h3>{item.name} · {item.state_text}</h3>
            <p className="hint">
              {item.requests ? `这段时间 ${item.requests} 次调用，错误率 ${Math.round((item.error_rate || 0) * 1000) / 10}%` : "暂无数据"}
              {item.avg_ttft_ms != null ? `，平均首包 ${Math.round(item.avg_ttft_ms)} 毫秒` : ""}
            </p>
            {series.length ? (
              <div className="trend-chart">
                <ResponsiveContainer width="100%" height="100%">
                  <LineChart data={series} margin={{ top: 8, right: 16, left: 0, bottom: 0 }}>
                    <CartesianGrid strokeDasharray="3 3" />
                    <XAxis dataKey="label" />
                    <YAxis />
                    <Tooltip />
                    <Legend />
                    <Line type="linear" dataKey="ttft" name="首包毫秒" stroke="#1f6f64" dot={false} connectNulls />
                    <Line type="linear" dataKey="errors" name="错误率 %" stroke="#d4534a" dot={false} connectNulls />
                  </LineChart>
                </ResponsiveContainer>
              </div>
            ) : <p className="hint">暂无数据</p>}
            <Table
              size="small"
              pagination={false}
              rowKey={(row) => row.bucket}
              dataSource={item.series || []}
              columns={[
                { title: "时间", dataIndex: "bucket", render: (v) => new Date(v).toLocaleString("zh-CN", { hour12: false }) },
                { title: "调用", dataIndex: "requests" },
                { title: "错误", dataIndex: "errors" },
                { title: "首包毫秒", dataIndex: "avg_ttft_ms", render: (v) => v == null ? "—" : Math.round(v) },
              ]}
            />
          </div>
        );
      })}
    </div>
  );
}
