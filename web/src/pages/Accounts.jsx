import React, { useEffect, useState } from "react";
import { Alert, Button, Drawer, Form, InputNumber, Select, Table } from "antd";
import { api } from "../api";
import { money, num } from "../format";
import { DrawerFooter, StatusTag, drawerWidth } from "../ui";

export default function Accounts() {
  const [items, setItems] = useState([]);
  const [err, setErr] = useState("");
  const [editing, setEditing] = useState(null);
  const [form] = Form.useForm();

  const load = () => api("/accounts").then((d) => setItems(d.items || [])).catch((e) => setErr(e.message));
  useEffect(() => { load(); }, []);

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1>用户</h1>
          <p>每个登录用户有自己的令牌、用量和限流。费用按人民币计。新用户默认每天 0.5 元、总额 1 元。同一用户下的令牌共用这些上限。0 表示不限制。停用后，这个用户的令牌不能再调用。</p>
        </div>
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
          { title: "用户", dataIndex: "username", width: 120 },
          { title: "邮箱", dataIndex: "email", width: 180, render: (v) => v || "—" },
          { title: "角色", dataIndex: "role", width: 80, render: (v) => (v === "admin" ? "管理员" : "普通用户") },
          { title: "状态", dataIndex: "status", width: 80, render: (v) => <StatusTag value={v} /> },
          { title: "令牌", dataIndex: "token_count", width: 70, render: num },
          { title: "调用", dataIndex: "requests", width: 90, render: num },
          { title: "Token", dataIndex: "total_tokens", width: 110, render: num },
          { title: "费用", dataIndex: "cost", width: 90, render: money },
          { title: "今日额度", width: 140, render: (_, row) => `${money(row.spent_today)} / ${row.daily_spend_limit ? money(row.daily_spend_limit) : "不限"}` },
          { title: "总额度", width: 140, render: (_, row) => `${money(row.spent_total)} / ${row.total_spend_limit ? money(row.total_spend_limit) : "不限"}` },
          { title: "RPM", dataIndex: "rpm_limit", width: 70 },
          { title: "操作", width: 90, render: (_, row) => <Button size="small" onClick={() => { setEditing(row); form.setFieldsValue(row); }}>编辑</Button> },
        ]}
      />
      <Drawer
        title={editing ? `编辑 ${editing.username}` : "编辑用户"}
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
              await api(`/accounts/${editing.id}`, { method: "PUT", body: v });
              setEditing(null);
              load();
            } catch (e) {
              setErr(e.message);
            }
          }}
        >
          <Form.Item name="status" label="状态"><Select options={[{ value: "active", label: "启用" }, { value: "disabled", label: "停用" }]} /></Form.Item>
          <Form.Item name="rpm_limit" label="RPM"><InputNumber min={0} style={{ width: "100%" }} /></Form.Item>
          <Form.Item name="tpm_limit" label="TPM"><InputNumber min={0} style={{ width: "100%" }} /></Form.Item>
          <Form.Item name="tpd_limit" label="今日 Token"><InputNumber min={0} style={{ width: "100%" }} /></Form.Item>
          <Form.Item name="concurrency_limit" label="并发"><InputNumber min={0} style={{ width: "100%" }} /></Form.Item>
          <Form.Item name="daily_spend_limit" label="每日费用额度（元）"><InputNumber min={0} step={0.1} style={{ width: "100%" }} /></Form.Item>
          <Form.Item name="total_spend_limit" label="总费用额度（元）"><InputNumber min={0} step={0.1} style={{ width: "100%" }} /></Form.Item>
        </Form>
      </Drawer>
    </div>
  );
}
