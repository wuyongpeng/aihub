import React, { useEffect, useMemo, useState } from "react";
import { Alert, Button, DatePicker, Drawer, Form, Input, InputNumber, Modal, Popconfirm, Select, Space, Table, Tag, Tooltip, message } from "antd";
import dayjs from "dayjs";
import { api } from "../api";
import { when } from "../format";
import { DrawerFooter, StatusTag, drawerWidth } from "../ui";
import { billingUnit, costSummary, costUnit, getPriceCatalog, isFree, matchPrice } from "../priceCatalog";

function previewID(slug, upstream) {
  if (!slug || !upstream) return "";
  return `${slug}/${upstream}`;
}

export default function Models() {
  const [providers, setProviders] = useState([]);
  const [models, setModels] = useState([]);
  const [diffs, setDiffs] = useState([]);
  const [err, setErr] = useState("");
  const [model, setModel] = useState(null);
  const [prices, setPrices] = useState([]);
  const [priceFor, setPriceFor] = useState(null);
  const [detail, setDetail] = useState(null);
  const [endpoints, setEndpoints] = useState([]);
  const [epTotal, setEpTotal] = useState(0);
  const [epPage, setEpPage] = useState(1);
  const [mform] = Form.useForm();
  const [priceForm] = Form.useForm();
  const [creating, setCreating] = useState(false);
  const [view, setView] = useState("current");

  const load = async () => {
    try {
      const [p, m, d] = await Promise.all([api("/providers"), api("/models"), api("/models/migration-diffs")]);
      setProviders(p.items || []);
      setModels(m.items || []);
      setDiffs(d.items || []);
    } catch (e) {
      setErr(e.message);
    }
  };
  useEffect(() => { load(); }, []);

  const showDetail = async (row, page = 1) => {
    setDetail(row);
    setEpPage(page);
    try {
      const d = await api("/model-endpoints", { query: { model_id: row.id, page, page_size: 20 } });
      setEndpoints(d.items || []);
      setEpTotal(d.total || 0);
    } catch (e) {
      message.error(e.message);
    }
  };

  const fillPriceForm = (items) => {
    const latest = (items || [])[0];
    priceForm.setFieldsValue({
      input_price: latest?.input_price,
      output_price: latest?.output_price,
      cached_input_price: latest?.cached_input_price,
      cache_write_price: latest?.cache_write_price,
      reasoning_price: latest?.reasoning_price,
      effective_at: dayjs(),
      effective_until: undefined,
    });
  };

  const saveStatus = async (row, status) => {
    try {
      await api(`/models/${row.id}`, {
        method: "PUT",
        body: {
          alias: row.alias,
          display_name: row.display_name,
          client_protocols: row.client_protocols,
          status,
          routes: row.routes,
        },
      });
      load();
    } catch (e) { message.error(e.message); }
  };

  const showPrices = async (row) => {
    setPriceFor(row);
    const d = await api(`/models/${row.id}/prices`);
    const items = d.items || [];
    setPrices(items);
    fillPriceForm(items);
  };

  const open = (row) => {
    setModel(row);
    mform.setFieldsValue(row);
  };

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1>模型</h1>
          <p>对外 ID 为供应商/上游模型名。新模型默认停用，填写售价后才能启用。成本参考来自上游报价或厂商价格目录，只用于估算，不会自动变成售价。</p>
        </div>
        <Button type="primary" onClick={() => setCreating(true)}>新建</Button>
      </div>
      {err ? <Alert type="error" showIcon message={err} style={{ marginBottom: 12 }} /> : null}
      {diffs.length ? (
        <Alert
          type="warning"
          showIcon
          style={{ marginBottom: 12 }}
          message="以下模型原本挂了多条路由，迁移时没有自动拆分。"
          description={diffs.map((d) => `${d.alias}：${(d.routes || []).map((r) => `${r.slug || r.provider}/${r.upstream_model}`).join("，")}`).join("；")}
        />
      ) : null}
      <p className="hint">输入价和输出价是管理员保存的对外售价。显示 — 表示还没有生效中的售价。成本参考来自上游报价或厂商价格目录，可以在模型详情里查看。</p>
      <div className="toolbar">
        <Select
          value={view}
          style={{ width: 140 }}
          onChange={setView}
          options={[{ value: "current", label: "使用中" }, { value: "archived", label: "已归档" }]}
        />
      </div>
      <Table
        className="compact-table"
        rowKey="id"
        size="small"
        pagination={false}
        dataSource={models.filter((row) => (view === "archived" ? row.status === "archived" : row.status !== "archived"))}
        tableLayout="fixed"
        columns={[
          { title: "对外 ID", dataIndex: "public_id", width: 220, ellipsis: true },
          { title: "显示名", dataIndex: "display_name", width: 120, ellipsis: true },
          { title: "供应商", dataIndex: "provider_slug", width: 140, render: (v, row) => v || (row.unsplit ? "未拆分" : "—") },
          { title: "上游模型", dataIndex: "upstream_model", ellipsis: true, render: (v, row) => v || (row.routes || []).map((r) => r.upstream_model).join("，") },
          { title: "作者", dataIndex: "vendor", width: 100, render: (v) => v || "—" },
          { title: "模型名", dataIndex: "model_name", width: 140, ellipsis: true },
          { title: "输入售价", dataIndex: "input_price", width: 90, render: (v) => (v == null ? "—" : "¥" + v) },
          { title: "输出售价", dataIndex: "output_price", width: 90, render: (v) => (v == null ? "—" : "¥" + v) },
          {
            title: "成本参考",
            width: 150,
            render: (_, row) => (costSummary(row) ? (
              <Tooltip title={(row.cost_source === "catalog" ? "来自厂商价格目录" : "来自上游报价") + (isFree(row) ? "，厂商当前不收费" : "")}>
                <span>{costSummary(row)} {costUnit(row)}</span>
              </Tooltip>
            ) : <span className="hint">未收录</span>),
          },
          { title: "状态", dataIndex: "status", width: 80, render: (v) => <StatusTag value={v} /> },
          {
            title: "操作",
            width: 340,
            render: (_, row) => (
              <Space size={4} wrap>
                <Button size="small" onClick={() => showDetail(row)}>详情</Button>
                {row.status === "archived" ? (
                  <Button size="small" onClick={() => saveStatus(row, "disabled")}>恢复</Button>
                ) : row.status === "active" ? (
                  <Button size="small" onClick={() => saveStatus(row, "disabled")}>禁用</Button>
                ) : (
                  <Tooltip title={row.input_price == null || row.output_price == null ? "先填写售价才能启用" : ""}>
                    <span>
                      <Button
                        size="small"
                        disabled={row.input_price == null || row.output_price == null}
                        onClick={() => saveStatus(row, "active")}
                      >
                        启用
                      </Button>
                    </span>
                  </Tooltip>
                )}
                <Button size="small" onClick={() => open(row)}>编辑</Button>
                <Button size="small" onClick={() => showPrices(row)}>价格</Button>
                {row.status !== "archived" ? (
                  <Popconfirm
                    title="归档这个模型？"
                    description="归档后不再参与调用，售价和路由都会保留。"
                    okText="归档"
                    cancelText="取消"
                    onConfirm={async () => {
                      try { await api(`/models/${row.id}`, { method: "DELETE" }); load(); }
                      catch (e) { message.error(e.message); }
                    }}
                  >
                    <Button size="small">归档</Button>
                  </Popconfirm>
                ) : null}
              </Space>
            ),
          },
        ]}
      />

      <CreateModels
        open={creating}
        providers={providers.filter((p) => p.status === "active")}
        onClose={() => setCreating(false)}
        onDone={() => { setCreating(false); load(); }}
      />

      <Drawer
        title="编辑模型"
        width={drawerWidth}
        open={!!model}
        onClose={() => setModel(null)}
        destroyOnClose
        footer={<DrawerFooter onCancel={() => setModel(null)} onOk={() => mform.submit()} />}
      >
        {model?.unsplit ? <Alert type="warning" showIcon message="这个模型仍挂着多条上游，迁移时没有拆分。" style={{ marginBottom: 12 }} /> : null}
        <Form
          form={mform}
          layout="vertical"
          onFinish={async (v) => {
            try {
              await api(`/models/${model.id}`, {
                method: "PUT",
                body: {
                  ...model,
                  display_name: v.display_name,
                  client_protocols: v.client_protocols,
                  status: v.status,
                  routes: model.routes,
                },
              });
              setModel(null);
              load();
            } catch (e) { message.error(e.message); }
          }}
        >
          <Form.Item label="对外 ID"><Input value={model?.public_id} disabled /></Form.Item>
          <Form.Item name="display_name" label="显示名"><Input /></Form.Item>
          <Form.Item name="client_protocols" label="客户端协议" rules={[{ required: true }]}>
            <Select mode="multiple" options={["chat", "responses", "messages", "embeddings", "rerank", "decisions"].map((v) => ({ value: v, label: v }))} />
          </Form.Item>
          <Form.Item name="status" label="状态">
            <Select options={[
              { value: "active", label: "启用", disabled: model?.input_price == null || model?.output_price == null },
              { value: "disabled", label: "停用" },
              { value: "archived", label: "已归档" },
            ]} />
          </Form.Item>
        </Form>
      </Drawer>

      <Drawer
        title={detail ? detail.public_id || detail.alias : "模型详情"}
        width={drawerWidth}
        open={!!detail}
        onClose={() => setDetail(null)}
        extra={detail ? <Button type="primary" onClick={() => { const row = detail; setDetail(null); open(row); }}>编辑</Button> : null}
      >
        {detail ? (
          <dl className="detail-list">
            <dt>对外 ID</dt><dd>{detail.public_id || detail.alias}</dd>
            <dt>显示名</dt><dd>{detail.display_name || "—"}</dd>
            <dt>供应商</dt><dd>{detail.provider_slug || "—"}</dd>
            <dt>上游模型</dt><dd>{detail.upstream_model || "—"}</dd>
            <dt>作者</dt><dd>{detail.vendor || "—"}</dd>
            <dt>客户端协议</dt><dd>{(detail.client_protocols || []).join("，") || "—"}</dd>
            <dt>状态</dt><dd><StatusTag value={detail.status} /></dd>
            <dt>当前输入售价</dt><dd>{detail.input_price ?? "未填写"}</dd>
            <dt>当前输出售价</dt><dd>{detail.output_price ?? "未填写"}</dd>
            <dt>成本参考</dt><dd>{costSummary(detail) ? costSummary(detail) + " " + costUnit(detail) : "未提供"}</dd>
            <dt>成本来源</dt><dd>{detail.cost_source === "catalog" ? "厂商价格目录" : detail.cost_source === "upstream" ? "上游模型列表" : "—"}</dd>
          </dl>
        ) : null}
        <p className="hint">下面是这个模型挂上的上游路由。</p>
        <Table
          size="small"
          rowKey={(row) => `${row.model_id}-${row.priority}-${row.upstream_model}-${row.provider_name}`}
          dataSource={endpoints}
          pagination={{
            current: epPage,
            pageSize: 20,
            total: epTotal,
            onChange: (page) => detail && showDetail(detail, page),
          }}
          columns={[
            { title: "供应商", dataIndex: "provider_name" },
            { title: "上游模型", dataIndex: "upstream_model" },
            { title: "客户端协议", dataIndex: "client_protocols", render: (v) => (v || []).join(", ") },
            { title: "优先级", dataIndex: "priority", width: 80 },
            { title: "状态", dataIndex: "status", width: 90, render: (v) => <StatusTag value={v} /> },
          ]}
        />
      </Drawer>

      <Drawer
        title={priceFor ? `${priceFor.public_id || priceFor.alias} 的价格` : "价格"}
        width={drawerWidth}
        open={!!priceFor}
        onClose={() => setPriceFor(null)}
        destroyOnClose
      >
        {priceFor?.input_cost != null || priceFor?.output_cost != null ? (
          <p className="hint">
            成本参考：{costSummary(priceFor) || "输入 " + (priceFor.input_cost ?? "—") + " / 输出 " + (priceFor.output_cost ?? "—")} {costUnit(priceFor)}。这是厂商成本估算，不是售价。
            {billingUnit(priceFor) === "per_million_tokens" && !isFree(priceFor) ? (
              <Button size="small" style={{ marginLeft: 8 }} onClick={() => priceForm.setFieldsValue({ input_price: priceFor.input_cost, output_price: priceFor.output_cost })}>用成本参考填入售价</Button>
            ) : billingUnit(priceFor) !== "per_million_tokens" ? (
              <span className="hint"> 按时长或字符计费的模型，售价暂时只能按 token 设置。</span>
            ) : null}
          </p>
        ) : null}
        <Form
          form={priceForm}
          layout="vertical"
          className="price-form"
          onFinish={async (v) => {
            try {
              await api(`/models/${priceFor.id}/prices`, {
                method: "POST",
                body: {
                  input_price: v.input_price,
                  output_price: v.output_price,
                  cached_input_price: v.cached_input_price,
                  cache_write_price: v.cache_write_price,
                  reasoning_price: v.reasoning_price,
                  effective_from: v.effective_at.toISOString(),
                  effective_until: v.effective_until ? v.effective_until.toISOString() : null,
                },
              });
              showPrices(priceFor);
              load();
            } catch (e) { message.error(e.message); }
          }}
        >
          <p className="hint">价格单位是人民币元 / 百万 token。打开时会带上最近一版价格，生效时间默认是现在，都可以直接改。</p>
          <div className="price-grid">
            <Form.Item name="input_price" label="输入价 / 百万 token" rules={[{ required: true, message: "填写输入价" }]}><InputNumber min={0} step={0.01} style={{ width: "100%" }} /></Form.Item>
            <Form.Item name="output_price" label="输出价 / 百万 token" rules={[{ required: true, message: "填写输出价" }]}><InputNumber min={0} step={0.01} style={{ width: "100%" }} /></Form.Item>
            <Form.Item name="cached_input_price" label="缓存读取价 / 百万 token"><InputNumber min={0} step={0.01} style={{ width: "100%" }} /></Form.Item>
            <Form.Item name="cache_write_price" label="缓存写入价 / 百万 token"><InputNumber min={0} step={0.01} style={{ width: "100%" }} /></Form.Item>
            <Form.Item name="reasoning_price" label="推理价 / 百万 token"><InputNumber min={0} step={0.01} style={{ width: "100%" }} /></Form.Item>
            <Form.Item name="effective_at" label="生效时间" rules={[{ required: true, message: "选择生效时间" }]}><DatePicker showTime={{ format: "HH:mm" }} format="YYYY-MM-DD HH:mm" style={{ width: "100%" }} /></Form.Item>
            <Form.Item name="effective_until" label="截止时间，可空"><DatePicker showTime={{ format: "HH:mm" }} format="YYYY-MM-DD HH:mm" style={{ width: "100%" }} /></Form.Item>
          </div>
          <Button htmlType="submit" type="primary">保存为新版本</Button>
        </Form>
        <Table
          size="small"
          rowKey="id"
          pagination={false}
          dataSource={prices}
          columns={[
            { title: "输入价", dataIndex: "input_price" },
            { title: "输出价", dataIndex: "output_price" },
            { title: "缓存读取", dataIndex: "cached_input_price", render: (v) => v ?? "—" },
            { title: "缓存写入", dataIndex: "cache_write_price", render: (v) => v ?? "—" },
            { title: "推理", dataIndex: "reasoning_price", render: (v) => v ?? "—" },
            { title: "生效", dataIndex: "effective_from", render: when },
            { title: "截止", dataIndex: "effective_until", render: when },
          ]}
        />
      </Drawer>
    </div>
  );
}

function CreateModels({ open, providers, onClose, onDone }) {
  const [providerID, setProviderID] = useState(null);
  const [items, setItems] = useState([]);
  const [selectedKeys, setSelectedKeys] = useState([]);
  const [loading, setLoading] = useState(false);
  const [fetchErr, setFetchErr] = useState("");
  const [unsupported, setUnsupported] = useState(false);
  const [manual, setManual] = useState("");
  const [keyword, setKeyword] = useState("");
  const [summary, setSummary] = useState("");
  const [catalog, setCatalog] = useState(null);
  const [importing, setImporting] = useState(false);
  const provider = providers.find((p) => p.id === providerID);
  const slug = provider?.slug || "";

  useEffect(() => {
    if (open) getPriceCatalog().then(setCatalog);
  }, [open]);

  const fetchList = async (id) => {
    setLoading(true);
    setFetchErr("");
    setUnsupported(false);
    setSummary("");
    setSelectedKeys([]);
    try {
      const d = await api("/providers/" + id + "/model-list", { method: "POST", body: { timeout_ms: 15000 } });
      setItems(d.items || []);
      if (!d.ok) {
        setFetchErr(d.error || "读取失败");
        setUnsupported(!!d.unsupported);
      }
    } catch (e) {
      setItems([]);
      setFetchErr(e.message);
    } finally {
      setLoading(false);
    }
  };

  const filtered = useMemo(() => {
    const key = keyword.trim().toLowerCase();
    if (!key) return items;
    return items.filter((row) => (row.upstream_model + " " + row.public_id + " " + row.model_name).toLowerCase().includes(key));
  }, [items, keyword]);

  const addManual = () => {
    const upstream = manual.trim();
    if (!upstream || !slug) return;
    if (items.some((row) => row.upstream_model === upstream)) {
      setManual("");
      return;
    }
    const vendorName = upstream.includes("/") ? upstream.split("/")[0] : "";
    const modelName = upstream.includes("/") ? upstream.slice(upstream.indexOf("/") + 1) : upstream;
    const ref = matchPrice(catalog, upstream);
    setItems((rows) => [...rows, {
      upstream_model: upstream,
      public_id: previewID(slug, upstream),
      vendor: vendorName,
      model_name: modelName,
      exists: false,
      input_cost: ref?.input,
      cached_input_cost: ref?.cached_input,
      output_cost: ref?.output,
      currency: ref?.currency,
      cost_unit: ref?.unit,
      price_source: ref ? "catalog" : "",
    }]);
    setSelectedKeys((keys) => [...keys, upstream]);
    setManual("");
  };

  const importSelected = async () => {
    const chosen = items.filter((row) => selectedKeys.includes(row.upstream_model));
    if (!chosen.length) return;
    setImporting(true);
    try {
      const d = await api("/models/import", {
        method: "POST",
        body: {
          provider_id: providerID,
          client_protocols: provider?.supported_endpoints?.length ? provider.supported_endpoints : ["chat"],
          items: chosen.map((row) => ({
            upstream_model: row.upstream_model,
            vendor: row.vendor,
            display_name: row.public_id,
            input_cost: row.input_cost,
            cached_input_cost: row.cached_input_cost,
            output_cost: row.output_cost,
            currency: row.currency,
            cost_source: row.price_source,
            cost_unit: row.cost_unit,
          })),
        },
      });
      setSummary(d.summary || "");
      const byName = Object.fromEntries((d.items || []).map((row) => [row.upstream_model, row]));
      setItems((rows) => rows.map((row) => {
        const hit = byName[row.upstream_model];
        if (!hit) return row;
        const added = hit.status === "created" || hit.status === "exists";
        return { ...row, exists: added, result: hit.status === "created" ? "已添加" : hit.status === "exists" ? "已存在" : hit.message };
      }));
      setSelectedKeys([]);
      onDone();
    } catch (e) {
      message.error(e.message);
    } finally {
      setImporting(false);
    }
  };

  return (
    <Modal
      title="新建模型"
      open={open}
      onCancel={onClose}
      width={760}
      destroyOnClose
      footer={[
        <Button key="close" onClick={onClose}>关闭</Button>,
        <Button key="add" type="primary" disabled={!selectedKeys.length} loading={importing} onClick={importSelected}>
          添加选中的 {selectedKeys.length} 个模型
        </Button>,
      ]}
    >
      <Select
        showSearch
        style={{ width: "100%", marginBottom: 12 }}
        placeholder="选择供应商，自动读取它的模型列表"
        value={providerID}
        optionFilterProp="label"
        onChange={(v) => {
          setProviderID(v);
          setItems([]);
          setSelectedKeys([]);
          setFetchErr("");
          setSummary("");
          setKeyword("");
          fetchList(v);
        }}
        options={providers.map((p) => ({ value: p.id, label: p.name }))}
      />
      {fetchErr ? <Alert type={unsupported ? "info" : "error"} showIcon message={fetchErr} style={{ marginBottom: 12 }} /> : null}
      {unsupported ? (
        <Space.Compact style={{ width: "100%", marginBottom: 12 }}>
          <Input placeholder="手动填写上游模型名，例如 doubao-seed-2.1-pro-260115" value={manual} onChange={(e) => setManual(e.target.value)} onPressEnter={addManual} />
          <Button onClick={addManual}>加入列表</Button>
        </Space.Compact>
      ) : null}
      {summary ? <Alert type="success" showIcon message={summary} style={{ marginBottom: 12 }} /> : null}
      {items.length > 8 ? (
        <Input allowClear placeholder="搜索模型名" value={keyword} onChange={(e) => setKeyword(e.target.value)} style={{ width: 240, marginBottom: 8 }} />
      ) : null}
      <Table
        size="small"
        rowKey="upstream_model"
        loading={loading}
        pagination={items.length > 10 ? { pageSize: 10, size: "small" } : false}
        dataSource={filtered}
        scroll={{ y: 360 }}
        rowSelection={{
          selectedRowKeys: selectedKeys,
          onChange: setSelectedKeys,
          getCheckboxProps: (row) => ({ disabled: !!row.exists }),
        }}
        locale={{ emptyText: providerID ? (loading ? "正在读取…" : "没有模型") : "请先选择供应商" }}
        columns={[
          { title: "上游模型名", dataIndex: "upstream_model" },
          { title: "对外 ID", dataIndex: "public_id", render: (v, row) => v || previewID(slug, row.upstream_model) },
          {
            title: "参考价",
            width: 250,
            render: (_, row) => {
              const text = costSummary(row);
              if (!text) return <span className="hint">未收录</span>;
              return (
                <span>
                  {text} <span className="hint">{costUnit(row)}</span>
                  {row.price_source === "catalog" ? <Tag style={{ marginLeft: 4 }}>目录</Tag> : null}
                </span>
              );
            },
          },
          { title: "状态", width: 90, render: (_, row) => (row.exists ? <Tag color="default">{row.result || "已存在"}</Tag> : row.result ? <Tag color="red">{row.result}</Tag> : <span className="hint">未添加</span>) },
        ]}
      />
      <p className="hint" style={{ marginTop: 8, marginBottom: 0 }}>
        参考价来自厂商公开定价，用于估算成本，不是对外售价。新添加的模型默认停用，需要在模型页填写售价后启用。
      </p>
    </Modal>
  );
}
