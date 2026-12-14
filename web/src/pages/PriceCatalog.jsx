import React, { useEffect, useMemo, useState } from "react";
import { Alert, Input, Table, Tag } from "antd";
import { getPriceCatalog, unitLabel } from "../priceCatalog";

const number = (v) => (v == null || v === "" ? "" : "¥" + Number(v).toLocaleString("zh-CN", { maximumFractionDigits: 4 }));

function tokenPrice(value, unit) {
  if (unit && unit !== "per_million_tokens") return "";
  return number(value);
}

export default function PriceCatalog() {
  const [catalog, setCatalog] = useState(null);
  const [err, setErr] = useState("");
  const [keyword, setKeyword] = useState("");

  useEffect(() => {
    getPriceCatalog().then((d) => (d ? setCatalog(d) : setErr("价格目录读取失败")));
  }, []);

  const rows = useMemo(() => {
    const key = keyword.trim().toLowerCase();
    const all = (catalog?.vendors || []).flatMap((vendor) =>
      (vendor.models || []).map((m) => ({ ...m, vendor_name: vendor.name, currency: vendor.currency, source: vendor.source }))
    );
    if (!key) return all;
    return all.filter((m) => (m.model + " " + m.vendor_name + " " + (m.aliases || []).join(" ")).toLowerCase().includes(key));
  }, [catalog, keyword]);

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1>价格目录</h1>
          <p>主流厂商的公开模型定价，统一按人民币展示。美元报价按 1 美元 = 7.2 人民币换算。各厂商表格字段不同，这里收成同一组：输入（命中缓存）、输入（未命中缓存）、输出。厂商没有给出的价格留空。文本模型按每百万 token 计，语音模型按音频时长或字符数计，见每行的计费单位。添加模型时如果上游没有返回报价，会用这里的单价作为成本参考。更新于 {catalog?.updated_at || "—"}，不是实时价格。</p>
        </div>
        <Input allowClear placeholder="搜索模型或厂商" value={keyword} onChange={(e) => setKeyword(e.target.value)} style={{ width: 240 }} />
      </div>
      {err ? <Alert type="error" showIcon message={err} style={{ marginBottom: 12 }} /> : null}
      {(catalog?.vendors || []).map((vendor) => {
        const items = rows.filter((m) => m.vendor_name === vendor.name);
        if (!items.length) return null;
        return (
          <div className="panel" key={vendor.id} style={{ marginBottom: 16 }}>
            <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", marginBottom: 8 }}>
              <h3 style={{ margin: 0 }}>
                {vendor.name} <Tag>{vendor.currency}</Tag>
              </h3>
              <a href={vendor.source} target="_blank" rel="noreferrer">厂商定价页</a>
            </div>
            {vendor.note ? <p className="hint">{vendor.note}</p> : null}
            <Table
              size="small"
              rowKey={(m) => vendor.id + "/" + m.model}
              pagination={false}
              dataSource={items}
              columns={[
                { title: "模型", dataIndex: "model", render: (v, m) => <span>{v}{m.aliases?.length ? <span className="hint">（{m.aliases.join("、")}）</span> : null}</span> },
                { title: "计费单位", dataIndex: "unit", width: 100, render: (v) => unitLabel(v) },
                { title: "输入（命中缓存）", dataIndex: "cached_input", align: "right", render: (v, m) => tokenPrice(v, m.unit) },
                { title: "输入（未命中缓存）", dataIndex: "input", align: "right", render: (v) => number(v) },
                { title: "输出", dataIndex: "output", align: "right", render: (v, m) => tokenPrice(v, m.unit) },
                { title: "说明", dataIndex: "note", render: (v) => v || "" },
              ]}
            />
          </div>
        );
      })}
    </div>
  );
}
