import React, { useEffect, useState } from "react";
import { useParams } from "react-router-dom";
import { Alert, Tooltip } from "antd";
import { CartesianGrid, Line, LineChart, ResponsiveContainer, Tooltip as ChartTip, XAxis, YAxis } from "recharts";
import { api } from "../api";

const tone = { pass: "#1f6f64", fail: "#d4534a", skipped: "#8b9490" };

function LatencyBars({ latency }) {
  const rows = [
    { name: "网关开销", value: Number(latency.gateway_ms) || 0 },
    { name: "上游首包", value: Number(latency.upstream_ms) || 0 },
    { name: "流式输出", value: Number(latency.stream_ms) || 0 },
  ];
  const total = rows.reduce((sum, row) => sum + row.value, 0);
  if (!total) return <p className="hint">这次调用没有可分解的耗时。</p>;
  return (
    <div className="panel">
      <h3>耗时分解</h3>
      {rows.map((row) => (
        <div className="bar-row" key={row.name}>
          <span>{row.name}</span>
          <div className="bar-track"><div className="bar" style={{ width: `${(row.value / total) * 100}%` }} /></div>
          <span className="meta">{row.value} 毫秒，{Math.round((row.value / total) * 100)}%</span>
        </div>
      ))}
    </div>
  );
}

function StreamChart({ stream }) {
  const gaps = stream.gaps_ms || [];
  if (!gaps.length) return <p className="hint">这次调用没有流式间隔数据。</p>;
  const data = gaps.map((gap, index) => ({ index: index + 1, gap }));
  return (
    <div className="panel">
      <h3>流式节奏</h3>
      <p className="hint">首包 {stream.first_byte_ms} 毫秒，平均间隔 {stream.gap_avg_ms} 毫秒，最大间隔 {stream.gap_max_ms} 毫秒。</p>
      <div className="trend-chart">
        <ResponsiveContainer width="100%" height="100%">
          <LineChart data={data} margin={{ top: 8, right: 16, left: 0, bottom: 0 }}>
            <CartesianGrid strokeDasharray="3 3" />
            <XAxis dataKey="index" />
            <YAxis />
            <ChartTip />
            <Line type="linear" dataKey="gap" name="间隔毫秒" stroke="#1f6f64" dot={false} />
          </LineChart>
        </ResponsiveContainer>
      </div>
    </div>
  );
}

function modelName(value) {
  if (!value) return null;
  const short = value.length > 18 ? value.slice(0, 18) + "…" : value;
  return (
    <Tooltip title={value}>
      <span className="trace-model">{short}</span>
    </Tooltip>
  );
}

export default function Trace() {
  const { request_id: requestID } = useParams();
  const [data, setData] = useState(null);
  const [err, setErr] = useState("");

  useEffect(() => {
    setErr("");
    setData(null);
    api("/traces/" + encodeURIComponent(requestID))
      .then(setData)
      .catch(() => setErr("没有找到这条调用记录。"));
  }, [requestID]);

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1>调用过程</h1>
          <p>请求 {requestID}。绿色表示通过，红色表示失败，灰色表示这一步没有执行。</p>
        </div>
      </div>
      {err ? <Alert type="error" showIcon message={err} /> : null}
      {data ? (
        <>
        <div className="trace-flow">
          {(data.stages || []).map((stage) => (
            <div className="trace-step" key={stage.id}>
              <div className="trace-node" style={{ borderColor: tone[stage.result] || tone.skipped, color: tone[stage.result] || tone.skipped }}>
                <strong>{stage.name}</strong>
                <span>{stage.result_text}</span>
                {stage.result !== "skipped" ? <span>{stage.duration_ms} 毫秒</span> : null}
                {stage.provider ? <span>供应商 {stage.provider}</span> : null}
                {stage.upstream_model ? <span>上游模型 {modelName(stage.upstream_model)}</span> : null}
              </div>
              {stage.result === "fail" ? (
                <p className="trace-fail">{stage.reason}{stage.advice ? " " + stage.advice : ""}</p>
              ) : null}
            </div>
          ))}
        </div>
        {data.conversion ? (
          <div className="panel">
            <h3>协议路径</h3>
            <p>
              客户端 {data.conversion.client_protocol || "—"} → 上游 {data.conversion.upstream_protocol || "—"}，
              {data.conversion.mode === "convert" ? "转换" : "直通"}
              {data.conversion.detail ? `（${data.conversion.detail}）` : ""}
            </p>
          </div>
        ) : null}
        {(data.attempts || []).length ? (
          <div className="panel">
            <h3>上游尝试</h3>
            {(data.attempts || []).map((item, index) => (
              <div className="trace-branch" key={index}>
                <strong>第 {index + 1} 次</strong>
                <span>供应商 {item.provider || "—"}</span>
                {item.upstream_model ? <span>上游模型 {modelName(item.upstream_model)}</span> : null}
                <span>{item.result_text || (item.result === "pass" ? "通过" : "失败")}</span>
                <span>{item.duration_ms} 毫秒</span>
                {item.reason ? <span>{item.reason}</span> : null}
                {item.switched_to ? <span>随后切换到 {item.switched_to}</span> : null}
              </div>
            ))}
          </div>
        ) : null}
        {data.usage ? (
          <div className="panel">
            <h3>Token 与耗时</h3>
            <dl className="detail-list">
              <dt>输入 Token</dt><dd>{data.usage.input_tokens ?? "上游未返回"}</dd>
              <dt>输出 Token</dt><dd>{data.usage.output_tokens ?? "上游未返回"}</dd>
              <dt>首包</dt><dd>{data.usage.ttft_ms != null ? data.usage.ttft_ms + " 毫秒" : "—"}</dd>
              <dt>总时长</dt><dd>{data.usage.duration_ms != null ? data.usage.duration_ms + " 毫秒" : "—"}</dd>
              <dt>流式</dt><dd>{data.usage.stream ? "是" : "否"}</dd>
            </dl>
          </div>
        ) : null}
        {data.payload ? (
          <div className="split">
            <div className="panel">
              <h3>Prompt{data.payload.request_truncated ? <span className="hint">（已截断）</span> : null}</h3>
              <pre className="payload">{data.payload.request || "（空）"}</pre>
            </div>
            <div className="panel">
              <h3>Response{data.payload.response_truncated ? <span className="hint">（已截断）</span> : null}</h3>
              <pre className="payload">{data.payload.response || "（空）"}</pre>
            </div>
          </div>
        ) : (
          <p className="hint">这次调用没有保存正文。在令牌里打开“记录请求和响应正文”，或把网关配置的 payload_mode 设为 all，之后的调用会在这里显示 Prompt 和 Response。</p>
        )}
        {data.latency ? <LatencyBars latency={data.latency} /> : null}
        {data.stream ? <StreamChart stream={data.stream} /> : null}
        {data.upstream_error_summary ? <p className="hint">上游错误摘要：{data.upstream_error_summary}</p> : null}
        </>
      ) : null}
    </div>
  );
}
