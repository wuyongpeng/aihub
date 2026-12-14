import React, { useEffect, useState } from "react";
import { Alert, Button, Drawer, Form, Input, Popconfirm, Select, Space, Table, message } from "antd";
import { api } from "../api";
import { DrawerFooter, StatusTag, drawerWidth } from "../ui";

const blank = { status: "active" };

function costText(v) {
  return v == null ? "上游未提供" : v;
}

export default function Providers() {
  const [items, setItems] = useState([]);
  const [err, setErr] = useState("");
  const [view, setView] = useState("current");
  const [editing, setEditing] = useState(null);
  const [detail, setDetail] = useState(null);
  const [listing, setListing] = useState(null);
  const [models, setModels] = useState([]);
  const [listErr, setListErr] = useState("");
  const [listLoading, setListLoading] = useState(false);
  const [form] = Form.useForm();

  const load = () => api("/providers").then((d) => setItems(d.items || [])).catch((e) => setErr(e.message));
  useEffect(() => { load(); }, []);

  const rows = items.filter((row) => (view === "archived" ? row.status === "archived" : row.status !== "archived"));

  const open = (row) => {
    const value = row ? { ...row, upstream_key: "" } : { ...blank };
    setEditing(value);
    form.setFieldsValue(value);
  };

  const saveStatus = async (row, status) => {
    try {
      await api(`/providers/${row.id}`, { method: "PUT", body: { name: row.name, base_url: row.base_url, status } });
      load();
    } catch (e) { message.error(e.message); }
  };

  const fetchModels = async (row) => {
    setListing(row);
    setModels([]);
    setListErr("");
    setListLoading(true);
    try {
      const d = await api(`/providers/${row.id}/model-list`, { method: "POST", body: { timeout_ms: 15000 } });
      setModels(d.items || []);
      if (!d.ok) setListErr(d.error || "读取失败");
    } catch (e) {
      setListErr(e.message);
    } finally {
      setListLoading(false);
    }
  };

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1>供应商</h1>
          <p>新建时填写名称、连接地址和 API Key。停用后不再调用。归档会保留配置，需要时可以恢复为停用。</p>
        </div>
        <Button type="primary" onClick={() => open(null)}>新建</Button>
      </div>
      {err ? <Alert type="error" showIcon message={err} style={{ marginBottom: 12 }} /> : null}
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
        dataSource={rows}
        tableLayout="fixed"
        columns={[
          { title: "名称", dataIndex: "name", width: 160 },
          { title: "协议", dataIndex: "protocol_family", width: 100, render: (v) => v || "—" },
          { title: "模型数", dataIndex: "model_count", width: 80 },
          { title: "地址", dataIndex: "base_url", ellipsis: true },
          { title: "上游密钥", dataIndex: "upstream_key_masked", width: 120 },
          { title: "状态", dataIndex: "status", width: 90, render: (v) => <StatusTag value={v} /> },
          { title: "熔断", dataIndex: "circuit_state_text", width: 90, render: (v, row) => v || ({ closed: "正常", open: "熔断中", half_open: "试探中" }[row.circuit_state] || "正常") },
          {
            title: "操作",
            width: 360,
            render: (_, row) => (
              <Space size={4} wrap>
                <Button size="small" onClick={() => setDetail(row)}>详情</Button>
                {row.status === "archived" ? (
                  <Button size="small" onClick={() => saveStatus(row, "disabled")}>恢复</Button>
                ) : (
                  <Button size="small" onClick={() => saveStatus(row, row.status === "active" ? "disabled" : "active")}>
                    {row.status === "active" ? "禁用" : "启用"}
                  </Button>
                )}
                <Button size="small" onClick={() => fetchModels(row)}>模型列表</Button>
                <Button size="small" onClick={() => open(row)}>编辑</Button>
                <Button size="small" onClick={async () => {
                  try {
                    const d = await api(`/providers/${row.id}/test`, { method: "POST" });
                    message.info(d.ok ? `可达 ${d.status_code}，${d.latency_ms} ms` : `不可达：${d.error}`);
                  } catch (e) { message.error(e.message); }
                }}>测试</Button>
                {row.status !== "archived" ? (
                  <Popconfirm
                    title="归档这个供应商？"
                    description="归档后不再参与调用，配置和模型都会保留。"
                    okText="归档"
                    cancelText="取消"
                    onConfirm={async () => {
                      try { await api(`/providers/${row.id}`, { method: "DELETE" }); load(); }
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

      <Drawer
        title={detail ? `${detail.name}` : "供应商"}
        width={drawerWidth}
        open={!!detail}
        onClose={() => setDetail(null)}
        extra={detail ? <Button onClick={() => { const row = detail; setDetail(null); open(row); }}>编辑</Button> : null}
      >
        {detail ? (
          <dl className="detail-list">
            <dt>名称</dt><dd>{detail.name}</dd>
            <dt>标识</dt><dd>{detail.slug || "—"}</dd>
            <dt>状态</dt><dd><StatusTag value={detail.status} /></dd>
            <dt>连接地址</dt><dd>{detail.base_url}</dd>
            <dt>上游密钥</dt><dd>{detail.upstream_key_masked || "—"}</dd>
            <dt>协议</dt><dd>{detail.protocol_family || "—"}</dd>
            <dt>支持的接口</dt><dd>{(detail.supported_endpoints || []).join("，") || "—"}</dd>
            <dt>已挂模型</dt><dd>{detail.model_count ?? 0}</dd>
            <dt>首字节超时</dt><dd>{detail.timeout_first_byte_s ?? "—"} 秒</dd>
            <dt>空闲超时</dt><dd>{detail.timeout_idle_s ?? "—"} 秒</dd>
            <dt>总超时</dt><dd>{detail.timeout_total_s ?? "—"} 秒</dd>
          </dl>
        ) : null}
      </Drawer>

      <Drawer
        title={editing?.id ? "编辑供应商" : "新建供应商"}
        width={drawerWidth}
        open={!!editing}
        onClose={() => setEditing(null)}
        destroyOnClose
        footer={<DrawerFooter onCancel={() => setEditing(null)} onOk={() => form.submit()} />}
      >
        <Form
          form={form}
          layout="vertical"
          initialValues={editing || blank}
          onFinish={async (v) => {
            try {
              const body = { name: v.name, base_url: v.base_url, upstream_key: v.upstream_key, status: v.status || editing.status };
              if (editing.id) await api(`/providers/${editing.id}`, { method: "PUT", body });
              else await api("/providers", { method: "POST", body });
              setEditing(null);
              load();
            } catch (e) { message.error(e.message); }
          }}
        >
          <Form.Item name="name" label="名称" rules={[{ required: true }]}><Input /></Form.Item>
          <Form.Item name="base_url" label="连接地址" rules={[{ required: true }]}><Input placeholder="https://api.example.com" /></Form.Item>
          <Form.Item name="upstream_key" label={editing?.id ? "API Key（留空则保持原值）" : "API Key"} rules={editing?.id ? [] : [{ required: true }]}>
            <Input.Password />
          </Form.Item>
          {editing?.id ? (
            <Form.Item name="status" label="状态">
              <Select options={[
                { value: "active", label: "启用" },
                { value: "disabled", label: "停用" },
                { value: "archived", label: "已归档" },
              ]} />
            </Form.Item>
          ) : null}
        </Form>
      </Drawer>

      <Drawer
        title={listing ? `${listing.name} 的模型列表` : "模型列表"}
        width={drawerWidth}
        open={!!listing}
        onClose={() => setListing(null)}
        extra={listing ? <Button loading={listLoading} onClick={() => fetchModels(listing)}>重试</Button> : null}
      >
        <p className="hint">上游成本只在模型列表返回了报价时显示。OpenAI 兼容接口通常只返回模型名，这时会写“上游未提供”。</p>
        {listErr ? <Alert type="error" showIcon message={listErr} style={{ marginBottom: 12 }} /> : null}
        <Table
          size="small"
          rowKey="upstream_model"
          loading={listLoading}
          pagination={false}
          dataSource={models}
          columns={[
            { title: "上游模型名", dataIndex: "upstream_model" },
            { title: "对外 ID", dataIndex: "public_id" },
            { title: "作者", dataIndex: "vendor", render: (v) => v || "—" },
            { title: "上游输入成本", dataIndex: "input_cost", render: costText },
            { title: "上游输出成本", dataIndex: "output_cost", render: costText },
            { title: "是否已添加", dataIndex: "exists", width: 110, render: (v) => (v ? "已存在" : "未添加") },
          ]}
        />
      </Drawer>
    </div>
  );
}
