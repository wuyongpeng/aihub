import React, { useEffect, useState } from "react";
import { useParams } from "react-router-dom";
import { Alert, Tooltip } from "antd";
import { CartesianGrid, Line, LineChart, ResponsiveContainer, Tooltip as ChartTip, XAxis, YAxis } from "recharts";
import { api } from "../api";
import Waterfall from "../Waterfall";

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
  const [baseline, setBaseline] = useState(null);
  const [err, setErr] = useState("");

  useEffect(() => {
    setErr("");
    setData(null);
    setBaseline(null);
    api("/traces/" + encodeURIComponent(requestID))
      .then((d) => {
        setData(d);
        if (!d.usage?.model) return;
        api("/latency-stats", { query: { days: 7 } }).then((stats) => {
          const hit = (stats.items || []).find((row) => row.model === d.usage.model && (!d.provider || row.provider === d.provider));
          if (hit) setBaseline(hit);
        }).catch(() => {});
      })
      .catch(() => setErr("没有找到这条调用记录。"));
  }, [requestID]);

  const total = data?.usage?.duration_ms;
  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1>调用过程</h1>
          <p>请求 {requestID}。时间条按真实记录的开始时间排布，红色描边表示失败。</p>
        </div>
        {data ? (
          <div className="wf-summary">
            <span>总时长 {total != null ? total + " 毫秒" : "—"}</span>
            <span>状态 {data.status === "success" ? "成功" : "失败"}</span>
            <span>输入 {data.usage?.input_tokens ?? "—"} / 输出 {data.usage?.output_tokens ?? "—"} Token</span>
            {data.provider ? <span>供应商 {data.provider}</span> : null}
          </div>
        ) : null}
      </div>
      {err ? <Alert type="error" showIcon message={err} /> : null}
      {data ? (
        <>
        <Waterfall data={data} baseline={baseline} />
        {data.conversion ? (
          <div className="panel">
            <h3>协议路径</h3>
            <p>
              客户端 {data.conversion.client_protocol || "—"} → 上游 {data.conversion.upstream_protocol || "—"}，
              {data.conversion.mode === "convert" ? "转换" : "直通"}
              {data.conversion.detail ? "（" + data.conversion.detail + "）" : ""}
            </p>
          </div>
        ) : null}
        {data.stream ? <StreamChart stream={data.stream} /> : null}
        {data.upstream_error_summary ? <p className="hint">上游错误摘要：{data.upstream_error_summary}</p> : null}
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
        </>
      ) : null}
    </div>
  );
}
