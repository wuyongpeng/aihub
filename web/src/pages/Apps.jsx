import React, { useEffect, useState } from "react";
import { Alert, Button, Descriptions, Drawer, Form, Input, InputNumber, Modal, Space, Table, Tag, message } from "antd";
import { api } from "../api";
import { money, num, pct, when } from "../format";

const empty = { name: "", description: "", status: "active", rpm_limit: 60, tpm_limit: 100000, concurrency_limit: 10 };

export default function Apps() {
  const [items, setItems] = useState([]);
  const [err, setErr] = useState("");
  const [editing, setEditing] = useState(null);
  const [form] = Form.useForm();
  const [open, setOpen] = useState(null);
  const [stats, setStats] = useState(null);
  const [keys, setKeys] = useState([]);
  const [plain, setPlain] = useState("");

  const load = () => api("/applications").then((d) => setItems(d.items || [])).catch((e) => setErr(e.message));
  useEffect(() => { load(); }, []);

  const openApp = async (row) => {
    setOpen(row);
    setPlain("");
    const [st, ks] = await Promise.all([
      api(`/applications/${row.id}/stats`, { query: { range: "today" } }),
      api(`/applications/${row.id}/keys`),
    ]);
    setStats(st);
    setKeys(ks.items || []);
  };

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1>产品</h1>
          <p>每个产品有自己的 API Key、RPM、TPM 和并发上限。0 表示不限制。</p>
        </div>
        <Button type="primary" onClick={() => { setEditing({ ...empty }); form.setFieldsValue(empty); }}>新建产品</Button>
      </div>
      {err ? <Alert type="error" showIcon message={err} /> : null}
      <Table
        rowKey="id"
        dataSource={items}
        pagination={false}
        columns={[
          { title: "名称", dataIndex: "name", render: (v, row) => <a onClick={() => openApp(row)}>{v}</a> },
          { title: "状态", dataIndex: "status", render: (v) => <Tag color={v === "active" ? "green" : "default"}>{v}</Tag> },
          { title: "RPM", dataIndex: "rpm_limit" },
          { title: "TPM", dataIndex: "tpm_limit", render: num },
          { title: "并发", dataIndex: "concurrency_limit" },
          { title: "说明", dataIndex: "description" },
          { title: "", render: (_, row) => <Button size="small" onClick={() => { setEditing(row); form.setFieldsValue(row); }}>编辑</Button> },
        ]}
      />

      <Modal
        title={editing?.id ? "编辑产品" : "新建产品"}
        open={!!editing}
        onCancel={() => setEditing(null)}
        onOk={() => form.submit()}
        destroyOnClose
      >
        <Form
          form={form}
          layout="vertical"
          onFinish={async (v) => {
            try {
              if (editing.id) await api(`/applications/${editing.id}`, { method: "PUT", body: { ...editing, ...v } });
              else await api("/applications", { method: "POST", body: v });
              setEditing(null);
              load();
            } catch (e) {
              message.error(e.message);
            }
          }}
        >
          <Form.Item name="name" label="名称" rules={[{ required: true }]}><Input /></Form.Item>
          <Form.Item name="description" label="说明"><Input /></Form.Item>
          <Form.Item name="status" label="状态"><Input placeholder="active" /></Form.Item>
          <Space>
            <Form.Item name="rpm_limit" label="RPM"><InputNumber min={0} /></Form.Item>
            <Form.Item name="tpm_limit" label="TPM"><InputNumber min={0} /></Form.Item>
            <Form.Item name="concurrency_limit" label="并发"><InputNumber min={0} /></Form.Item>
          </Space>
        </Form>
      </Modal>

      <Drawer title={open?.name} width={640} open={!!open} onClose={() => setOpen(null)}>
        {stats ? (
          <Descriptions size="small" column={2} style={{ marginBottom: 16 }}>
            <Descriptions.Item label="今日调用">{num(stats.requests)}</Descriptions.Item>
            <Descriptions.Item label="成功率">{pct(stats.success_rate)}</Descriptions.Item>
            <Descriptions.Item label="Token">{num(stats.total_tokens)}</Descriptions.Item>
            <Descriptions.Item label="费用">{money(stats.cost)}</Descriptions.Item>
          </Descriptions>
        ) : null}
        {plain ? <Alert type="warning" showIcon style={{ marginBottom: 12 }} message="明文只显示这一次" description={<span style={{ wordBreak: "break-all" }}>{plain}</span>} /> : null}
        <Button
          type="primary"
          style={{ marginBottom: 12 }}
          onClick={async () => {
            const k = await api(`/applications/${open.id}/keys`, { method: "POST", body: { name: "新建" } });
            setPlain(k.plaintext);
            const ks = await api(`/applications/${open.id}/keys`);
            setKeys(ks.items || []);
          }}
        >
          创建 API Key
        </Button>
        <Table
          size="small"
          rowKey="id"
          pagination={false}
          dataSource={keys}
          columns={[
            { title: "名称", dataIndex: "name" },
            { title: "前缀", dataIndex: "prefix" },
            { title: "状态", dataIndex: "status", render: (v) => <Tag>{v}</Tag> },
            { title: "创建", dataIndex: "created_at", render: when },
            {
              title: "",
              render: (_, row) => row.status === "active" ? (
                <Button size="small" danger onClick={async () => {
                  await api(`/api-keys/${row.id}/revoke`, { method: "POST" });
                  const ks = await api(`/applications/${open.id}/keys`);
                  setKeys(ks.items || []);
                }}>吊销</Button>
              ) : null,
            },
          ]}
        />
      </Drawer>
    </div>
  );
}
