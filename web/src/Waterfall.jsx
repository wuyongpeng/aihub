import React, { useMemo, useState } from "react";
import { Tooltip } from "antd";

// 阶段类型到颜色的固定映射。改颜色只需要改这里。
export const KIND = {
  gateway: { color: "#878787", label: "网关处理", hint: "鉴权、限流、路由和协议转换都在网关内完成，通常只有几毫秒。这一段明显变长时，检查限流查询和目录缓存。" },
  network: { color: "#B3B3B3", label: "连接上游", hint: "建立到供应商的连接，包含 DNS、TCP 和 TLS 握手。连接复用时接近 0；每次都重新握手说明连接没有复用。" },
  ttft: { color: "#7F77DD", label: "等待首包", hint: "从请求发出到收到上游第一个字节，包含供应商排队和 prefill，这两部分网关分不开。有多次尝试时，这一段也包含失败和切换的时间。" },
  decode: { color: "#1D9E75", label: "流式输出", hint: "decode 阶段，时长约等于输出 token 数除以生成速度。包间延迟突然变大，通常是供应商限速或网络抖动。" },
  attempt: { color: "#D85A30", label: "上游尝试", hint: "网关向某个上游发起的一次请求。失败后会切换到下一个路由再试一次。" },
};

const FAIL_COLOR = "#d4534a";
const STAGE_KIND = {
  receive: "gateway", auth: "gateway", resolve: "gateway", limit: "gateway", route: "gateway",
  finish: "gateway", connect: "network", first_byte: "ttft", stream: "decode",
};
const GATEWAY_BEFORE_CONNECT = ["receive", "auth", "resolve", "limit", "route"];

function fmt(ms) {
  if (ms == null) return "—";
  return ms + " 毫秒";
}

// buildRows 把 Trace 的阶段归并成四段：网关处理、连接上游、等待首包、流式输出。
// 同一时刻开始、宽度接近零的网关子阶段合成一行，明细放在详情里。
export function buildRows(data) {
  const stages = (data.stages || []).filter((s) => s.result !== "skipped");
  const startOf = (s) => Number(s.started_ms) || 0;
  const endOf = (s) => startOf(s) + (Number(s.duration_ms) || 0);

  const gatewayStages = stages.filter((s) => GATEWAY_BEFORE_CONNECT.includes(s.id));
  const failedGateway = gatewayStages.find((s) => s.result === "fail");
  const rows = [];
  if (gatewayStages.length) {
    rows.push({
      key: "gateway", label: "网关处理", kind: "gateway", depth: 0,
      start: Math.min(...gatewayStages.map(startOf)),
      dur: Math.max(...gatewayStages.map(endOf)) - Math.min(...gatewayStages.map(startOf)),
      result: failedGateway ? "fail" : "pass",
      reason: failedGateway?.reason, advice: failedGateway?.advice,
      sub: gatewayStages.map((s) => ({ name: s.name || s.id, dur: Number(s.duration_ms) || 0, result: s.result })),
    });
  }
  const connect = stages.find((s) => s.id === "connect");
  const firstByte = stages.find((s) => s.id === "first_byte");
  const stream = stages.find((s) => s.id === "stream");
  const pushStage = (s) => {
    if (!s) return;
    rows.push({
      key: "stage:" + s.id, label: KIND[STAGE_KIND[s.id]].label, kind: STAGE_KIND[s.id], depth: 0,
      start: startOf(s), dur: Number(s.duration_ms) || 0, result: s.result,
      reason: s.reason, advice: s.advice, provider: s.provider, upstreamModel: s.upstream_model,
    });
  };
  pushStage(connect);
  pushStage(firstByte);
  if (firstByte) {
    // 只有一次尝试且成功时不单列，避免和“连接上游 / 等待首包”重复。
    const attempts = data.attempts || [];
    if (attempts.length > 1 || attempts.some((a) => a.result === "fail")) {
      let cursor = connect ? startOf(connect) : startOf(firstByte);
      attempts.forEach((a, i) => {
        const dur = Number(a.duration_ms) || 0;
        rows.push({
          key: "attempt:" + i, label: "上游尝试 " + (i + 1), kind: "attempt", depth: 1,
          start: cursor, dur, result: a.result, reason: a.reason, advice: a.advice,
          provider: a.provider, upstreamModel: a.upstream_model, switchedTo: a.switched_to,
        });
        cursor += dur;
      });
    }
  }
  pushStage(stream);
  return rows;
}

export default function Waterfall({ data, baseline }) {
  const [selected, setSelected] = useState(null);
  const rows = useMemo(() => buildRows(data), [data]);
  const total = Math.max(
    Number(data.usage?.duration_ms) || 0,
    ...rows.map((r) => r.start + r.dur),
  );
  const pct = (ms) => (total ? Math.round((ms / total) * 1000) / 10 : 0);
  const pos = (ms) => (total ? (ms / total) * 100 : 0);
  const ticks = [0, 25, 50, 75, 100];
  const failed = data.status !== "success";
  const longest = rows.reduce((best, row) => (!best || row.dur > best.dur ? row : best), null);

  if (!rows.length) return <p className="hint">这次调用没有可分解的耗时。</p>;
  const current = selected ? rows.find((r) => r.key === selected) : null;

  return (
    <div className="panel">
      <div className="wf-head">
        <h3>耗时分解</h3>
        <span className={"wf-status " + (failed ? "bad" : "ok")}>
          {failed ? "失败" : "成功"}{failed && data.error_code ? "：" + data.error_code : ""}
        </span>
        <span className="wf-head-meta">总时长 {fmt(total)}</span>
        {longest ? <span className="wf-head-meta">耗时最长：{longest.label} {fmt(longest.dur)}，占 {pct(longest.dur)}%</span> : null}
      </div>
      <div className="wf-legend">
        {Object.entries(KIND).map(([key, k]) => (
          <span key={key} className="wf-legend-item">
            <span className="wf-swatch" style={{ background: k.color }} />
            {k.label}
          </span>
        ))}
        <span className="wf-legend-item"><span className="wf-swatch" style={{ background: FAIL_COLOR }} />失败的阶段</span>
      </div>
      <div className="wf-scroll">
        <div className="wf" style={{ minWidth: 640 }}>
          <div className="wf-axis">
            <span />
            <div className="wf-track">
              {ticks.map((t) => (
                <span key={t} className="wf-tick" style={{ left: t + "%" }}>{Math.round((total * t) / 100)}</span>
              ))}
            </div>
          </div>
          {rows.map((row) => {
            const kind = KIND[row.kind];
            const left = pos(row.start);
            const width = Math.max(pos(row.dur), 1.2);
            const bad = row.result === "fail";
            const over = row.kind === "ttft" && baseline?.ttft_p50_ms != null && row.dur > baseline.ttft_p50_ms;
            const showText = width >= 9;
            const tip = (
              <div>
                <div>{row.label}</div>
                <div>耗时 {fmt(row.dur)}，占 {pct(row.dur)}%</div>
                {row.provider ? <div>供应商 {row.provider}</div> : null}
                {row.upstreamModel ? <div>上游模型 {row.upstreamModel}</div> : null}
                {over ? <div>超出近 7 天 p50（{fmt(Math.round(baseline.ttft_p50_ms))}）</div> : null}
                {bad ? <div>失败：{row.reason || "—"}</div> : null}
                {row.sub ? <div>包含 {row.sub.map((s) => s.name).join("、")}</div> : null}
              </div>
            );
            return (
              <div key={row.key} className={"wf-row" + (row.depth ? " wf-sub" : "") + (selected === row.key ? " wf-selected" : "") + (bad ? " wf-bad" : "")}
                onClick={() => setSelected(selected === row.key ? null : row.key)}>
                <span className="wf-label" title={row.label}>
                  {row.depth ? "└ " : ""}{row.label}
                  {row === longest && !bad ? <span className="wf-longest"> 最长</span> : null}
                  {bad ? <span className="wf-fail-mark"> 失败</span> : null}
                </span>
                <Tooltip title={tip} placement="top">
                  <div className="wf-track">
                    <div
                      className={"wf-bar" + (bad ? " wf-error" : "")}
                      style={{ left: left + "%", width: width + "%", background: bad ? FAIL_COLOR : kind.color }}
                    />
                    {over ? (
                      <div className="wf-over" style={{ left: pos(baseline.ttft_p50_ms) + "%", width: Math.max(pos(row.dur - baseline.ttft_p50_ms), 1.2) + "%" }} />
                    ) : null}
                    {showText ? <span className="wf-bar-text" style={{ left: left + width + 1 + "%" }}>{fmt(row.dur)} · {pct(row.dur)}%</span> : null}
                  </div>
                </Tooltip>
              </div>
            );
          })}
        </div>
      </div>
      <p className="hint" style={{ marginTop: 8 }}>
        点击一行查看说明。等待首包超出该模型在该供应商上近 7 天 p50 的部分用红色虚线标出。
      </p>
      {current ? (
        <div className="wf-detail">
          <strong>{current.label}</strong>
          <span>{fmt(current.dur)}，占 {pct(current.dur)}%</span>
          {current.switchedTo ? <span>随后切换到 {current.switchedTo}</span> : null}
          <p>{KIND[current.kind].hint}</p>
          {current.sub ? (
            <p className="hint">包含：{current.sub.map((s) => s.name + " " + s.dur + " 毫秒").join("，")}</p>
          ) : null}
          {current.result === "fail" ? (
            <p className="trace-fail">{current.reason}{current.advice ? " " + current.advice : ""}</p>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}
