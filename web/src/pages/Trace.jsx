import React, { useEffect, useState } from "react";
import { useParams } from "react-router-dom";
import { Alert, Tooltip } from "antd";
import { api } from "../api";

const tone = { pass: "#1f6f64", fail: "#d4534a", skipped: "#8b9490" };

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
      ) : null}
    </div>
  );
}
