import React, { useEffect, useState } from "react";
import { Alert, Button, Drawer, Select, Table, Tag, message } from "antd";
import { api } from "../api";
import { when } from "../format";
import { DrawerFooter } from "../ui";

const sortChoices = [
  { value: "price", label: "价格优先" },
  { value: "throughput", label: "吞吐量优先（规划中）", disabled: true },
  { value: "latency", label: "延迟最低（规划中）", disabled: true },
];

const sortText = { price: "价格优先", throughput: "吞吐量优先", latency: "延迟最低" };

function sourceText(source, readOnly) {
  if (source === "project") return readOnly ? "由管理员设置" : "本账号设置";
  if (source === "global") return "全局默认";
  return "系统内置";
}

function modelText(model) {
  if (!model?.alias) return "未设置";
  return model.alias;
}

function ModelNote({ model }) {
  if (model?.status === "disabled") return <Tag color="red">所选模型已停用</Tag>;
  return null;
}

function UserRouting() {
  const [view, setView] = useState(null);
  const [err, setErr] = useState("");
  const [sort, setSort] = useState("price");
  const [modelID, setModelID] = useState(null);
  const [saving, setSaving] = useState(false);

  const load = () => {
    api("/routing-policies")
      .then((d) => {
        setView(d);
        setSort(d.sort_strategy?.value || "price");
        setModelID(d.default_model?.id ?? null);
        setErr("");
      })
      .catch((e) => setErr(e.message));
  };
  useEffect(load, []);

  if (!view) {
    return (
      <div className="page">
        <div className="page-head"><h1>路由策略</h1></div>
        {err ? <Alert type="error" showIcon message={err} /> : null}
      </div>
    );
  }

  const locked = view.read_only;
  const options = (view.models || []).map((m) => ({
    value: m.id,
    label: m.status === "disabled" ? `${m.alias}（所选模型已停用）` : m.alias,
    disabled: m.status !== "active",
  }));

  const save = async () => {
    setSaving(true);
    try {
      const next = await api("/routing-policies/self", {
        method: "PUT",
        body: { sort_strategy: sort, default_model_id: modelID },
      });
      setView(next);
      setSort(next.sort_strategy?.value || "price");
      setModelID(next.default_model?.id ?? null);
      message.success("已保存");
    } catch (e) {
      message.error(e.message);
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1>路由策略</h1>
          <p>排序策略决定同一模型的多个供应商端点怎么排。默认模型只在请求没有传入 model 时使用。两件事互不影响。</p>
        </div>
      </div>
      {err ? <Alert type="error" showIcon message={err} style={{ marginBottom: 12 }} /> : null}
      {locked ? <Alert type="info" showIcon message="由管理员设置" style={{ marginBottom: 12 }} /> : null}
      <div className="panel">
        <h3>排序策略</h3>
        <p className="hint">价格优先按供应商的上游成本排序，而非对外售价。对外售价对所有供应商相同，不参与排序。</p>
        <Select
          style={{ width: 280 }}
          value={sort}
          disabled={locked}
          options={sortChoices}
          onChange={setSort}
        />
      </div>
      <div className="panel">
        <h3>默认模型</h3>
        <p className="hint">默认模型只在请求未传入 model 时生效。请求中传入了不存在的模型时，直接返回错误，不会回退到默认模型。留空时，未传 model 的请求返回 model_not_found。</p>
        <Select
          allowClear
          style={{ width: 280 }}
          value={modelID}
          disabled={locked}
          placeholder="未设置"
          options={options}
          onChange={(v) => setModelID(v ?? null)}
        />
        <div style={{ marginTop: 8 }}><ModelNote model={view.default_model} /></div>
      </div>
      <div className="panel">
        <h3>当前生效</h3>
        <p>排序策略：{sortText[view.sort_strategy?.value] || view.sort_strategy?.value}（{sourceText(view.sort_strategy?.source, locked)}）</p>
        <p>默认模型：{modelText(view.default_model)}（{sourceText(view.default_model?.source, locked)}） <ModelNote model={view.default_model} /></p>
        <p className="hint">最后修改时间：{when(view.updated_at)}</p>
        {locked ? null : <Button type="primary" loading={saving} onClick={save}>保存</Button>}
      </div>
    </div>
  );
}

function AdminRouting() {
  const [view, setView] = useState(null);
  const [err, setErr] = useState("");
  const [sort, setSort] = useState("price");
  const [modelID, setModelID] = useState(null);
  const [editing, setEditing] = useState(null);
  const [draftSort, setDraftSort] = useState("inherit");
  const [draftModel, setDraftModel] = useState("inherit");
  const [saving, setSaving] = useState(false);

  const load = () => {
    api("/routing-policies", { query: { page_size: 100 } })
      .then((d) => {
        setView(d);
        setSort(d.global?.sort_strategy?.value || "price");
        setModelID(d.global?.default_model?.id ?? null);
        setErr("");
      })
      .catch((e) => setErr(e.message));
  };
  useEffect(load, []);

  if (!view) {
    return (
      <div className="page">
        <div className="page-head"><h1>路由策略</h1></div>
        {err ? <Alert type="error" showIcon message={err} /> : null}
      </div>
    );
  }

  const models = (view.models || []).map((m) => ({ value: m.id, label: m.alias }));
  const saveGlobal = async () => {
    setSaving(true);
    try {
      await api("/routing-policies/global", {
        method: "PUT",
        body: { sort_strategy: sort, default_model_id: modelID },
      });
      message.success("已保存");
      load();
    } catch (e) {
      message.error(e.message);
    } finally {
      setSaving(false);
    }
  };

  const open = (row) => {
    setEditing(row);
    setDraftSort(row.sort_strategy?.source === "project" ? row.sort_strategy.value : "inherit");
    setDraftModel(row.default_model?.source === "project" && row.default_model?.id ? row.default_model.id : "inherit");
  };

  const saveProject = async () => {
    setSaving(true);
    try {
      await api(`/routing-policies/projects/${editing.project_id}`, {
        method: "PUT",
        body: {
          sort_strategy: draftSort === "inherit" ? null : draftSort,
          default_model_id: draftModel === "inherit" ? null : draftModel,
        },
      });
      message.success("已保存");
      setEditing(null);
      load();
    } catch (e) {
      message.error(e.message);
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1>路由策略</h1>
          <p>排序策略作用于模型端点。默认模型作用于未传入 model 的请求。生效顺序都是：项目级设置 → 全局默认 → 系统内置。系统内置的排序策略是价格优先，默认模型为空。</p>
        </div>
      </div>
      {err ? <Alert type="error" showIcon message={err} style={{ marginBottom: 12 }} /> : null}
      <div className="panel">
        <h3>全局默认</h3>
        <p className="hint">对所有未设置项目级策略的项目生效。价格优先按上游成本排序，不看对外售价。</p>
        <div className="toolbar">
          <Select style={{ width: 240 }} value={sort} options={sortChoices} onChange={setSort} />
          <Select
            allowClear
            style={{ width: 240 }}
            value={modelID}
            placeholder="默认模型为空"
            options={models}
            onChange={(v) => setModelID(v ?? null)}
          />
          <Button type="primary" loading={saving && !editing} onClick={saveGlobal}>保存全局默认</Button>
        </div>
        <p className="hint">
          当前生效：{sortText[view.global?.sort_strategy?.value]}（{sourceText(view.global?.sort_strategy?.source)}），
          默认模型 {modelText(view.global?.default_model)}（{sourceText(view.global?.default_model?.source)}）。
          最后修改时间：{when(view.global?.updated_at)}
        </p>
        <ModelNote model={view.global?.default_model} />
      </div>
      <div className="panel">
        <h3>项目级覆盖</h3>
        <Table
          className="compact-table"
          size="small"
          rowKey="project_id"
          dataSource={view.projects || []}
          pagination={false}
          columns={[
            { title: "项目", dataIndex: "project_name" },
            {
              title: "排序策略",
              render: (_, row) => `${sortText[row.sort_strategy?.value] || row.sort_strategy?.value}（${row.sort_strategy?.source === "project" ? "已覆盖" : sourceText(row.sort_strategy?.source)}）`,
            },
            {
              title: "默认模型",
              render: (_, row) => (
                <span>
                  {modelText(row.default_model)}（{row.default_model?.source === "project" ? "已覆盖" : sourceText(row.default_model?.source)}）
                  {" "}
                  <ModelNote model={row.default_model} />
                </span>
              ),
            },
            { title: "最后修改时间", dataIndex: "updated_at", render: when, width: 180 },
            { title: "", width: 80, render: (_, row) => <Button size="small" onClick={() => open(row)}>编辑</Button> },
          ]}
        />
      </div>
      <Drawer title={editing ? editing.project_name : ""} width={680} open={!!editing} onClose={() => setEditing(null)}>
        {editing ? (
          <>
            <p className="hint">选择“继承全局”会清除这一项的项目级覆盖。</p>
            <div className="panel">
              <h3>排序策略</h3>
              <Select
                style={{ width: "100%" }}
                value={draftSort}
                options={[{ value: "inherit", label: "继承全局" }, ...sortChoices]}
                onChange={setDraftSort}
              />
            </div>
            <div className="panel">
              <h3>默认模型</h3>
              <Select
                style={{ width: "100%" }}
                value={draftModel}
                options={[{ value: "inherit", label: "继承全局" }, ...models]}
                onChange={setDraftModel}
              />
              <div style={{ marginTop: 8 }}><ModelNote model={editing.default_model} /></div>
            </div>
            <DrawerFooter onCancel={() => setEditing(null)} onOk={saveProject} okText={saving ? "保存中" : "保存"} />
          </>
        ) : null}
      </Drawer>
    </div>
  );
}

export default function Routing() {
  const [view, setView] = useState("");
  const [err, setErr] = useState("");
  useEffect(() => {
    api("/routing-policies", { query: { page_size: 1 } })
      .then((d) => setView(d.view))
      .catch((e) => setErr(e.message));
  }, []);
  if (err) {
    return <div className="page"><div className="page-head"><h1>路由策略</h1></div><Alert type="error" showIcon message={err} /></div>;
  }
  if (view === "admin") return <AdminRouting />;
  if (view === "user") return <UserRouting />;
  return <div className="page"><div className="page-head"><h1>路由策略</h1></div></div>;
}
