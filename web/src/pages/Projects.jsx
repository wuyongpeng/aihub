import React, { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { Alert, Button, Descriptions, Drawer, Form, Input, InputNumber, Popconfirm, Select, Space, Table, message } from "antd";
import { api } from "../api";
import { money, num, pct, when } from "../format";
import { DrawerFooter, StatusTag, drawerWidth } from "../ui";

const empty = { name: "", description: "", status: "active", rpm_limit: 60, tpm_limit: 100000, concurrency_limit: 10 };

export default function Projects() {
  const [items, setItems] = useState([]);
  const [err, setErr] = useState("");
  const [editing, setEditing] = useState(null);
  const [form] = Form.useForm();
  const [open, setOpen] = useState(null);
  const [stats, setStats] = useState(null);
  const [keys, setKeys] = useState([]);
  const [plain, setPlain] = useState("");

  const load = () => api("/projects").then((d) => setItems(d.items || [])).catch((e) => setErr(e.message));
  useEffect(() => { load(); }, []);

  const openApp = async (row) => {
    setOpen(row);
    setPlain("");
    const [st, ks] = await Promise.all([
      api(`/projects/${row.id}/stats`, { query: { range: "today" } }),
      api(`/projects/${row.id}/tokens`),
    ]);
    setStats(st);
    setKeys(ks.items || []);
  };

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1>项目</h1>
          <p>每个项目有自己的令牌、RPM、TPM 和并发上限。停用后新请求会被拒绝，已有令牌仍然保留。0 表示不限制。</p>
        </div>
        <Button type="primary" onClick={() => { setEditing({ ...empty }); form.setFieldsValue(empty); }}>新建</Button>
      </div>
      {err ? <Alert type="error" showIcon message={err} /> : null}
      <Table
        className="compact-table"
        rowKey="id"
        size="small"
        dataSource={items}
        pagination={false}
        tableLayout="fixed"
        columns={[
          { title: "名称", dataIndex: "name", width: 140, render: (v, row) => <a onClick={() => openApp(row)}>{v}</a> },
          { title: "状态", dataIndex: "status", width: 80, render: (v) => <StatusTag value={v} /> },
          { title: "令牌", dataIndex: "token_count", width: 70, render: (v, row) => <Link to={`/tokens?project_id=${row.id}`}>{num(v)}</Link> },
          { title: "用户", dataIndex: "end_user_count", width: 70, render: (v, row) => <Link to={`/users?project_id=${row.id}`}>{num(v)}</Link> },
          { title: "调用", dataIndex: "requests", width: 90, render: num },
          { title: "Token", dataIndex: "total_tokens", width: 110, render: num },
          { title: "费用", dataIndex: "cost", width: 100, render: money },
          { title: "RPM", dataIndex: "rpm_limit", width: 70 },
          { title: "操作", width: 90, render: (_, row) => <Button size="small" onClick={() => { setEditing(row); form.setFieldsValue(row); }}>编辑</Button> },
        ]}
      />

      <Drawer
        title={editing?.id ? "编辑项目" : "新建项目"}
        width={drawerWidth}
        open={!!editing}
        onClose={() => setEditing(null)}
        destroyOnClose
        footer={<DrawerFooter onCancel={() => setEditing(null)} onOk={() => form.submit()} />}
      >
        <Form
          form={form}
          layout="vertical"
          onFinish={async (v) => {
            try {
              if (editing.id) await api(`/projects/${editing.id}`, { method: "PUT", body: { ...editing, ...v } });
              else await api("/projects", { method: "POST", body: v });
              setEditing(null);
              load();
            } catch (e) {
              message.error(e.message);
            }
          }}
        >
          <Form.Item name="name" label="名称" rules={[{ required: true }]}><Input /></Form.Item>
          <Form.Item name="description" label="说明"><Input /></Form.Item>
          <Form.Item name="status" label="状态">
            <Select options={[{ value: "active", label: "启用" }, { value: "disabled", label: "停用" }]} />
          </Form.Item>
          <Space>
            <Form.Item name="rpm_limit" label="RPM"><InputNumber min={0} /></Form.Item>
            <Form.Item name="tpm_limit" label="TPM"><InputNumber min={0} /></Form.Item>
            <Form.Item name="concurrency_limit" label="并发"><InputNumber min={0} /></Form.Item>
          </Space>
        </Form>
      </Drawer>

      <Drawer title={open?.name} width={drawerWidth} open={!!open} onClose={() => setOpen(null)}>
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
            const k = await api(`/projects/${open.id}/tokens`, { method: "POST", body: { name: "新建" } });
            setPlain(k.plaintext);
            const ks = await api(`/projects/${open.id}/tokens`);
            setKeys(ks.items || []);
          }}
        >
          创建令牌
        </Button>
        <Table
          size="small"
          rowKey="id"
          pagination={false}
          dataSource={keys}
          columns={[
            { title: "名称", dataIndex: "name" },
            { title: "前缀", dataIndex: "prefix" },
            { title: "状态", dataIndex: "status", render: (v) => <StatusTag value={v} /> },
            { title: "创建", dataIndex: "created_at", render: when },
            {
              title: "操作",
              width: 90,
              render: (_, row) => row.status === "active" ? (
                <Popconfirm
                  title="吊销这个令牌？"
                  okText="吊销"
                  cancelText="取消"
                  onConfirm={async () => {
                    await api(`/tokens/${row.id}/revoke`, { method: "POST" });
                    const ks = await api(`/projects/${open.id}/tokens`);
                    setKeys(ks.items || []);
                  }}
                >
                  <Button size="small" danger>吊销</Button>
                </Popconfirm>
              ) : null,
            },
          ]}
        />
      </Drawer>
    </div>
  );
}
