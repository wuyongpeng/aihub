import React, { useMemo, useState } from "react";
import { Tooltip } from "antd";

// 阶段类型到颜色的固定映射。改颜色只需要改这里。
export const KIND = {
  gateway: { color: "#878787", label: "网关处理", hint: "鉴权、限流、路由、协议转换和记账都在网关内完成，通常只有几毫秒。这一段明显变长时，检查限流查询和目录缓存。" },
  network: { color: "#B3B3B3", label: "连接上游", hint: "建立到供应商的连接，包含 DNS、TCP 和 TLS 握手。连接复用时接近 0；每次都重新握手说明连接没有复用。" },
  ttft: { color: "#7F77DD", label: "等待首包", hint: "从请求发出到收到上游第一个字节，包含供应商排队和 prefill，这两部分网关分不开。有多次尝试时，这一段也包含失败和切换的时间。" },
  decode: { color: "#1D9E75", label: "流式输出", hint: "decode 阶段，时长约等于输出 token 数除以生成速度。包间延迟突然变大，通常是供应商限速或网络抖动。" },
  attempt: { color: "#D85A30", label: "上游尝试", hint: "网关向某个上游发起的一次请求。失败后会切换到下一个路由再试一次。" },
};

const STAGE_KIND = {
  receive: "gateway", auth: "gateway", resolve: "gateway", limit: "gateway",
  route: "gateway", finish: "gateway", connect: "network", first_byte: "ttft", stream: "decode",
};

function fmt(ms) {
  if (ms == null) return "—";
  return ms + " 毫秒";
}

// buildRows 把 Trace 的阶段和上游尝试排成瀑布图的行。阶段按记录的开始时间定位，
// 上游尝试没有单独的起点，按先后顺序放在“连接上游”到“等待首包”的时间段里。
export function buildRows(data) {
  const stages = (data.stages || []).filter((s) => s.result !== "skipped");
  const rows = [];
  stages.forEach((s) => {
    rows.push({
      key: "stage:" + s.id, label: s.name || s.id, kind: STAGE_KIND[s.id] || "gateway",
      start: Number(s.started_ms) || 0, dur: Number(s.duration_ms) || 0, result: s.result,
      reason: s.reason, advice: s.advice, provider: s.provider, upstreamModel: s.upstream_model, depth: 0,
    });
    if (s.id === "first_byte") {
      const connect = stages.find((x) => x.id === "connect");
      let cursor = connect ? (Number(connect.started_ms) || 0) : (Number(s.started_ms) || 0);
      (data.attempts || []).forEach((a, i) => {
        const dur = Number(a.duration_ms) || 0;
        rows.push({
          key: "attempt:" + i, label: "上游尝试 " + (i + 1), kind: "attempt",
          start: cursor, dur, result: a.result, reason: a.reason, advice: a.advice,
          provider: a.provider, upstreamModel: a.upstream_model, switchedTo: a.switched_to, depth: 1,
        });
        cursor += dur;
      });
    }
  });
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

  if (!rows.length) return <p className="hint">这次调用没有可分解的耗时。</p>;
  const current = selected ? rows.find((r) => r.key === selected) : null;

  return (
    <div className="panel">
      <h3>耗时瀑布</h3>
      <div className="wf-legend">
        {Object.entries(KIND).map(([key, k]) => (
          <span key={key} className="wf-legend-item">
            <span className="wf-swatch" style={{ background: k.color }} />
            {k.label}
          </span>
        ))}
      </div>
      <div className="wf-scroll">
        <div className="wf" style={{ minWidth: 680 }}>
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
            const width = Math.max(pos(row.dur), 0.4);
            const over = row.kind === "ttft" && baseline?.ttft_p50_ms != null && row.dur > baseline.ttft_p50_ms;
            const tip = (
              <div>
                <div>{row.label}</div>
                <div>耗时 {fmt(row.dur)}，占 {pct(row.dur)}%</div>
                {row.provider ? <div>供应商 {row.provider}</div> : null}
                {row.upstreamModel ? <div>上游模型 {row.upstreamModel}</div> : null}
                {row.result === "fail" ? <div>失败：{row.reason || "—"}</div> : null}
              </div>
            );
            return (
              <div key={row.key} className={"wf-row" + (row.depth ? " wf-sub" : "") + (selected === row.key ? " wf-selected" : "")}
                onClick={() => setSelected(selected === row.key ? null : row.key)}>
                <span className="wf-label" title={row.label}>
                  {row.depth ? "└ " : ""}{row.label}
                  {row.result === "fail" ? <span className="wf-fail-mark"> 失败</span> : null}
                </span>
                <Tooltip title={tip} placement="top">
                  <div className="wf-track">
                    <div
                      className={"wf-bar" + (row.result === "fail" ? " wf-error" : "")}
                      style={{ left: left + "%", width: width + "%", background: kind.color }}
                    />
                    {over ? (
                      <div className="wf-over" style={{ left: pos(baseline.ttft_p50_ms) + "%", width: Math.max(pos(row.dur - baseline.ttft_p50_ms), 0.4) + "%" }} />
                    ) : null}
                  </div>
                </Tooltip>
              </div>
            );
          })}
          {baseline?.total_p50_ms != null && baseline.total_p50_ms <= total ? (
            <div className="wf-baseline" style={{ left: "calc(150px + (100% - 150px) * " + pos(baseline.total_p50_ms) / 100 + ")" }}>
              <span>总时长基线 {fmt(Math.round(baseline.total_p50_ms))}</span>
            </div>
          ) : null}
        </div>
      </div>
      <p className="hint" style={{ marginTop: 8 }}>
        总时长 {fmt(total)}。点击一行查看说明。超出基线的部分用红色虚线标出，基线取这个模型在该供应商上近 7 天的 p50。
      </p>
      {current ? (
        <div className="wf-detail">
          <strong>{current.label}</strong>
          <span>{KIND[current.kind].label}</span>
          <span>{fmt(current.dur)}，占 {pct(current.dur)}%</span>
          {current.switchedTo ? <span>随后切换到 {current.switchedTo}</span> : null}
          <p>{KIND[current.kind].hint}</p>
          {current.result === "fail" ? (
            <p className="trace-fail">{current.reason}{current.advice ? " " + current.advice : ""}</p>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}
