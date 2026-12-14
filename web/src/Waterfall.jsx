import React, { useMemo, useState } from "react";
import { Tooltip } from "antd";

// 阶段类型到颜色的固定映射。改颜色只需要改这里。
export const KIND = {
  gateway: { color: "#878787", label: "网关到供应商", hint: "从收到请求到和供应商建立连接：鉴权、限流、选择路由、协议转换，以及 DNS、TCP 和 TLS 握手。通常只有几十毫秒；每次都重新握手说明连接没有复用，网关内部处理变长时检查限流查询和目录缓存。" },
  reasoning: { color: "#C98BD9", label: "思考过程", hint: "模型先输出思考过程（reasoning_content），正文还没开始。这段时间的长短取决于模型的思考量；思考首字到达时页面上就能看到“思考中”。" },
  ttft: { color: "#7F77DD", label: "等待首包", hint: "从请求发出到收到上游第一个字节，包含供应商排队和 prefill，这两部分网关分不开。有多次尝试时，这一段也包含失败和切换的时间。" },
  decode: { color: "#1D9E75", label: "流式输出", hint: "decode 阶段，时长约等于输出 token 数除以生成速度。包间延迟突然变大，通常是供应商限速或网络抖动。" },
  attempt: { color: "#D85A30", label: "上游尝试", hint: "网关向某个上游发起的一次请求。失败后会切换到下一个路由再试一次。" },
};

const FAIL_COLOR = "#d4534a";
const STAGE_KIND = {
  receive: "gateway", auth: "gateway", resolve: "gateway", limit: "gateway", route: "gateway",
  finish: "gateway", connect: "gateway", first_byte: "ttft", stream: "decode",
};
// 这些阶段合起来就是“网关到供应商”这一段。
const GATEWAY_BEFORE_CONNECT = ["receive", "auth", "resolve", "limit", "route", "connect"];

function fmt(ms) {
  if (ms == null) return "—";
  return ms + " 毫秒";
}

// buildRows 把 Trace 的阶段归并成三段：网关到供应商、等待首包、流式输出。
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
      key: "gateway", label: "网关到供应商", kind: "gateway", depth: 0,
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
  if (stream && Number(data.latency?.reasoning_ms) > 0) {
    // 思考模型先输出思考过程，再把流式输出拆成思考和正文两段。
    const thinking = Math.min(Number(data.latency.reasoning_ms), Number(stream.duration_ms) || 0);
    rows.push({
      key: "reasoning", label: "思考过程", kind: "reasoning", depth: 0,
      start: startOf(stream), dur: thinking, result: stream.result,
      reason: stream.reason, advice: stream.advice, provider: stream.provider, upstreamModel: stream.upstream_model,
    });
    rows.push({
      key: "stage:stream", label: "正文输出", kind: "decode", depth: 0,
      start: startOf(stream) + thinking, dur: (Number(stream.duration_ms) || 0) - thinking, result: stream.result,
      reason: stream.reason, advice: stream.advice, provider: stream.provider, upstreamModel: stream.upstream_model,
    });
    return rows;
  }
  pushStage(stream);
  return rows;
}

// buildTree 按发生顺序把动作组织成树：整次调用 → 瀑布图的几段 → 段内的每一步。
// 和 OpenTelemetry 的 trace / span 层级一致，父行的耗时覆盖子行。
export function buildTree(data, rows) {
  const stages = (data.stages || []).filter((x) => x.result !== "skipped");
  const startOf = (x) => Number(x.started_ms) || 0;
  const byStart = (list) => [...list].sort((x, y) => startOf(x) - startOf(y));
  const leaf = (x, group) => ({
    key: "leaf:" + (x.key || x.id), label: x.label || x.name || x.id, start: startOf(x), dur: Number(x.duration_ms) || 0,
    result: x.result, reason: x.reason, group,
  });
  const children = {};
  rows.forEach((row) => { children[row.key] = []; });
  const gatewayIds = ["receive", "auth", "resolve", "limit", "route", "connect"];
  children.gateway = byStart(stages.filter((x) => gatewayIds.includes(x.id)).map((x) => leaf(x, "gateway")));
  const attempts = data.attempts || [];
  const connect = stages.find((x) => x.id === "connect");
  let cursor = connect ? startOf(connect) : 0;
  children["stage:first_byte"] = attempts.map((a, i) => {
    const item = { key: "attempt:" + i, label: "上游尝试 " + (i + 1) + (a.provider ? " · " + a.provider : ""), start: cursor, dur: Number(a.duration_ms) || 0, result: a.result, reason: a.reason, group: "stage:first_byte" };
    cursor += item.dur;
    return item;
  });
  const finish = stages.find((x) => x.id === "finish");
  children["stage:stream"] = finish ? [leaf(finish, "stage:stream")] : [];
  return [...rows].sort((x, y) => x.start - y.start).map((row) => ({ ...row, children: children[row.key] || [] }));
}

export default function Waterfall({ data, baseline }) {
  const [selected, setSelected] = useState(null);
  const rows = useMemo(() => buildRows(data), [data]);
  const tree = useMemo(() => buildTree(data, rows), [data, rows]);
  const total = Math.max(
    Number(data.usage?.duration_ms) || 0,
    ...rows.map((r) => r.start + r.dur),
  );
  const failed = data.status !== "success";
  // 超过 1 秒用秒显示，和参考图一致；更短的请求用毫秒。
  const useSeconds = total >= 1000;
  const fmtTime = (ms) => (useSeconds ? (Math.round(ms / 100) / 10) + " s" : Math.round(ms) + " ms");
  const pct = (ms) => (total ? Math.round((ms / total) * 1000) / 10 : 0);
  const pos = (ms) => (total ? (ms / total) * 100 : 0);
  const ticks = [0, 25, 50, 75, 100];

  if (!rows.length) return <p className="hint">这次调用没有可分解的耗时。</p>;
  const current = selected ? rows.find((r) => r.key === selected) : null;

  return (
    <div className="panel wf-panel">
      <div className="wf-head">
        <span className={"wf-status " + (failed ? "bad" : "ok")}>
          {failed ? "失败" : "成功"}{failed && data.error_code ? "：" + data.error_code : ""}
        </span>
        <span className={"wf-status " + (data.usage?.stream ? "ok" : "")}>{data.usage?.stream ? "流式" : "非流式"}</span>
        <span className="wf-head-meta">{data.usage?.input_tokens ?? "—"} 输入 / {data.usage?.output_tokens ?? "—"} 输出 Token</span>
      </div>
      <div className="wf-scroll">
        <div className="wf" style={{ minWidth: 560 }}>
          {rows.map((row) => {
            const kind = KIND[row.kind];
            const left = pos(row.start);
            const width = Math.max(pos(row.dur), 0.5);
            const bad = row.result === "fail";
            const over = row.kind === "ttft" && baseline?.ttft_p50_ms != null && row.dur > baseline.ttft_p50_ms;
            const tip = (
              <div>
                <div>{row.label} {fmt(row.dur)}，占 {pct(row.dur)}%</div>
                {row.provider ? <div>供应商 {row.provider}</div> : null}
                {row.upstreamModel ? <div>上游模型 {row.upstreamModel}</div> : null}
                {over ? <div>超出近 7 天 p50（{fmt(Math.round(baseline.ttft_p50_ms))}）</div> : null}
                {bad ? <div>失败：{row.reason || "—"}</div> : null}
                {row.sub ? <div>包含 {row.sub.map((x) => x.name).join("、")}</div> : null}
              </div>
            );
            return (
              <div key={row.key} className={"wf-row" + (row.depth ? " wf-sub" : "") + (selected === row.key ? " wf-selected" : "") + (bad ? " wf-bad" : "")}
                onClick={() => setSelected(selected === row.key ? null : row.key)}>
                <span className="wf-label" title={row.label}>
                  {row.depth ? "└ " : ""}{row.label} <span className="wf-label-ms">{fmtTime(row.dur)}</span>
                  {bad ? <span className="wf-fail-mark"> 失败</span> : null}
                </span>
                <Tooltip title={tip} placement="top">
                  <div className="wf-track">
                    <div
                      className={"wf-bar" + (bad ? " wf-error" : "")}
                      style={{ left: left + "%", width: width + "%", background: bad ? FAIL_COLOR : kind.color }}
                    />
                    {over ? (
                      <div className="wf-over" style={{ left: pos(baseline.ttft_p50_ms) + "%", width: Math.max(pos(row.dur - baseline.ttft_p50_ms), 0.5) + "%" }} />
                    ) : null}
                  </div>
                </Tooltip>
              </div>
            );
          })}
          <div className="wf-axis">
            <span className="wf-total">总计 {fmtTime(total)}</span>
            <div className="wf-axis-track">
              {ticks.map((t) => (
                <span key={t} className="wf-tick" style={{ left: t + "%" }}>{fmtTime((total * t) / 100)}</span>
              ))}
            </div>
          </div>
        </div>
      </div>
      <div className="wf-legend">
        {Object.entries(KIND).map(([key, k]) => (
          <span key={key} className="wf-legend-item">
            <span className="wf-swatch" style={{ background: k.color }} />
            {k.label}
          </span>
        ))}
        {failed ? <span className="wf-legend-item"><span className="wf-swatch" style={{ background: FAIL_COLOR }} />失败的阶段</span> : null}
      </div>
      <div className="wf-list">
        <div className="wf-list-head">
          <span>动作</span><span>耗时</span><span>状态</span><span>开始</span>
        </div>
        <div className={"wf-list-row wf-root" + (!selected ? " wf-list-hl" : "")} onClick={() => setSelected(null)}>
          <span className="wf-list-name">本次调用</span>
          <span>{fmtTime(total)}</span>
          <span className={failed ? "wf-fail-mark" : "wf-pass"}>{failed ? "失败" : "通过"}</span>
          <span className="wf-list-start">0 {useSeconds ? "s" : "ms"}</span>
        </div>
        {tree.map((row) => {
          const bad = row.result === "fail";
          const hl = selected === row.key;
          return (
            <React.Fragment key={row.key}>
              <div className={"wf-list-row wf-group" + (hl ? " wf-list-hl" : "") + (bad ? " wf-bad" : "")}
                onClick={() => setSelected(hl ? null : row.key)}>
                <span className="wf-list-name" title={row.label}>{KIND[row.kind].label}</span>
                <span>{fmt(row.dur)}</span>
                <span className={bad ? "wf-fail-mark" : "wf-pass"}>{bad ? "失败" : "通过"}</span>
                <span className="wf-list-start">{fmtTime(row.start)}</span>
              </div>
              {row.children.map((ev) => {
                const evBad = ev.result === "fail";
                return (
                  <div key={ev.key} className={"wf-list-row wf-leaf" + (hl ? " wf-list-hl" : "")}
                    onClick={() => setSelected(hl ? null : row.key)}>
                    <span className="wf-list-name" title={ev.label}>└ {ev.label}</span>
                    <span>{fmt(ev.dur)}</span>
                    <span className={evBad ? "wf-fail-mark" : "wf-pass"}>{evBad ? "失败" : "通过"}</span>
                    <span className="wf-list-start">{fmtTime(ev.start)}</span>
                  </div>
                );
              })}
            </React.Fragment>
          );
        })}
      </div>
      {current ? (
        <div className="wf-detail">
          <strong>{current.label}</strong>
          <span>{fmt(current.dur)}，占 {pct(current.dur)}%</span>
          {current.switchedTo ? <span>随后切换到 {current.switchedTo}</span> : null}
          <p>{KIND[current.kind].hint}</p>
          {current.sub ? (
            <p className="hint">包含：{current.sub.map((x) => x.name + " " + x.dur + " 毫秒").join("，")}</p>
          ) : null}
          {current.result === "fail" ? (
            <p className="trace-fail">{current.reason}{current.advice ? " " + current.advice : ""}</p>
          ) : null}
        </div>
      ) : (
        <p className="hint" style={{ marginTop: 8, marginBottom: 0 }}>点击一行查看说明。</p>
      )}
    </div>
  );
}
