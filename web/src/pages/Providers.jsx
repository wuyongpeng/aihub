import React, { useEffect, useState } from "react";
import { Alert, Button, Drawer, Form, Input, Popconfirm, Select, Space, Table, message } from "antd";
import { api } from "../api";
import { DrawerFooter, StatusTag, drawerWidth } from "../ui";

const blank = { status: "active" };

export default function Providers() {
  const [items, setItems] = useState([]);
  const [err, setErr] = useState("");
  const [editing, setEditing] = useState(null);
  const [listing, setListing] = useState(null);
  const [models, setModels] = useState([]);
  const [listErr, setListErr] = useState("");
  const [listLoading, setListLoading] = useState(false);
  const [form] = Form.useForm();

  const load = () => api("/providers").then((d) => setItems(d.items || [])).catch((e) => setErr(e.message));
  useEffect(() => { load(); }, []);

  const open = (row) => {
    const value = row ? { ...row, upstream_key: "" } : { ...blank };
    setEditing(value);
    form.setFieldsValue(value);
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
          <p>新建时填写名称、连接地址和 API Key。协议由网关按上游接口识别。模型列表从上游读取，读不到时会显示具体原因。</p>
        </div>
        <Button type="primary" onClick={() => open(null)}>新建</Button>
      </div>
      {err ? <Alert type="error" showIcon message={err} style={{ marginBottom: 12 }} /> : null}
      <Table
        className="compact-table"
        rowKey="id"
        size="small"
        pagination={false}
        dataSource={items}
        tableLayout="fixed"
        columns={[
          { title: "名称", dataIndex: "name", width: 180 },
          { title: "模型数", dataIndex: "model_count", width: 80 },
          { title: "地址", dataIndex: "base_url", ellipsis: true },
          { title: "上游密钥", dataIndex: "upstream_key_masked", width: 120 },
          { title: "状态", dataIndex: "status", width: 90, render: (v) => <StatusTag value={v} /> },
          {
            title: "操作",
            width: 260,
            render: (_, row) => (
              <Space size={4}>
                <Button size="small" onClick={() => fetchModels(row)}>模型列表</Button>
                <Button size="small" onClick={() => open(row)}>编辑</Button>
                <Button size="small" onClick={async () => {
                  try {
                    const d = await api(`/providers/${row.id}/test`, { method: "POST" });
                    message.info(d.ok ? `可达 ${d.status_code}，${d.latency_ms} ms` : `不可达：${d.error}`);
                  } catch (e) { message.error(e.message); }
                }}>测试</Button>
                <Popconfirm
                  title="删除这个供应商？"
                  okText="删除"
                  cancelText="取消"
                  onConfirm={async () => {
                    try { await api(`/providers/${row.id}`, { method: "DELETE" }); load(); }
                    catch (e) { message.error(e.message); }
                  }}
                >
                  <Button size="small" danger>删除</Button>
                </Popconfirm>
              </Space>
            ),
          },
        ]}
      />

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
              const body = { name: v.name, base_url: v.base_url, upstream_key: v.upstream_key, status: v.status };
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
              <Select options={[{ value: "active", label: "启用" }, { value: "disabled", label: "停用" }]} />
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
            { title: "是否已添加", dataIndex: "exists", width: 110, render: (v) => (v ? "已存在" : "未添加") },
          ]}
        />
      </Drawer>
    </div>
  );
}
