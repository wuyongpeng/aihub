import React, { useEffect, useState } from "react";
import { Alert, Button, Drawer, Form, Input, InputNumber, Popconfirm, Select, Space, Table, message } from "antd";
import { api } from "../api";
import { DrawerFooter, StatusTag, drawerWidth } from "../ui";

const blank = {
  protocol_family: "openai",
  status: "active",
  timeout_first_byte_s: 30,
  timeout_idle_s: 60,
  timeout_total_s: 300,
  supported_endpoints: ["chat"],
};

export default function Providers() {
  const [items, setItems] = useState([]);
  const [err, setErr] = useState("");
  const [editing, setEditing] = useState(null);
  const [form] = Form.useForm();

  const load = () => api("/providers").then((d) => setItems(d.items || [])).catch((e) => setErr(e.message));
  useEffect(() => { load(); }, []);

  const open = (row) => {
    const value = row ? { ...row, upstream_key: "" } : { ...blank };
    setEditing(value);
    form.setFieldsValue(value);
  };

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1>供应商</h1>
          <p>连接地址、支持的端点、超时是三件不同的事。端点决定这条上游接受哪种协议；超时按秒填写，各自必须大于 0。留空密钥表示保持原值。连接测试失败不会改启用状态。</p>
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
          { title: "协议族", dataIndex: "protocol_family", width: 110 },
          { title: "端点", dataIndex: "supported_endpoints", width: 180, render: (v) => (v || []).join(", ") || "—" },
          { title: "模型数", dataIndex: "model_count", width: 80 },
          { title: "地址", dataIndex: "base_url", ellipsis: true },
          { title: "上游密钥", dataIndex: "upstream_key_masked", width: 120 },
          { title: "状态", dataIndex: "status", width: 90, render: (v) => <StatusTag value={v} /> },
          {
            title: "操作",
            width: 140,
            render: (_, row) => (
              <Space size={4}>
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
              if (editing.id) await api(`/providers/${editing.id}`, { method: "PUT", body: v });
              else await api("/providers", { method: "POST", body: v });
              setEditing(null);
              load();
            } catch (e) { message.error(e.message); }
          }}
        >
          <Form.Item name="name" label="名称" rules={[{ required: true }]}><Input /></Form.Item>
          <Form.Item name="protocol_family" label="协议族" rules={[{ required: true }]}>
            <Select options={[{ value: "openai", label: "openai" }, { value: "anthropic", label: "anthropic" }]} />
          </Form.Item>
          <Form.Item name="base_url" label="连接地址" rules={[{ required: true }]}><Input /></Form.Item>
          <Form.Item name="supported_endpoints" label="支持的端点" rules={[{ required: true }]}>
            <Select mode="multiple" options={["chat", "responses", "messages"].map((v) => ({ value: v, label: v }))} />
          </Form.Item>
          <Form.Item name="upstream_key" label={editing?.id ? "API Key（留空则保持原值）" : "API Key"} rules={editing?.id ? [] : [{ required: true }]}>
            <Input.Password />
          </Form.Item>
          <Space size={12} wrap>
            <Form.Item name="timeout_first_byte_s" label="首包超时（秒）"><InputNumber min={1} max={600} /></Form.Item>
            <Form.Item name="timeout_idle_s" label="空闲超时（秒）"><InputNumber min={1} max={600} /></Form.Item>
            <Form.Item name="timeout_total_s" label="总超时（秒）"><InputNumber min={1} max={600} /></Form.Item>
          </Space>
          <Form.Item name="status" label="状态">
            <Select options={[{ value: "active", label: "启用" }, { value: "disabled", label: "停用" }]} />
          </Form.Item>
        </Form>
      </Drawer>
    </div>
  );
}
