import React, { useEffect, useState } from "react";
import { Alert, Button, Drawer, Form, Input, Modal, Popconfirm, Select, Space, Switch, Table, Tag, message } from "antd";
import { Link } from "react-router-dom";
import { api } from "../api";
import { when } from "../format";
import { DrawerFooter, StatusTag, drawerWidth } from "../ui";

export default function Tokens() {
  const [accounts, setAccounts] = useState([]);
  const [admin, setAdmin] = useState(false);
  const [userID, setUserID] = useState();
  const [status, setStatus] = useState();
  const [items, setItems] = useState([]);
  const [err, setErr] = useState("");
  const [plain, setPlain] = useState("");
  const [editing, setEditing] = useState(null);
  const [form] = Form.useForm();

  useEffect(() => {
    api("/me").then((me) => {
      const isAdmin = me.role === "admin";
      setAdmin(isAdmin);
      if (!isAdmin) return;
      return api("/accounts").then((d) => {
        setAccounts(d.items || []);
        const q = Number(new URLSearchParams(window.location.search).get("user_id"));
        if (q) setUserID(q);
      });
    }).catch((e) => setErr(e.message));
  }, []);

  const load = (uid = userID, st = status) => {
    api("/tokens", { query: { user_id: uid, status: st, page_size: 100 } })
      .then((d) => setItems(d.items || []))
      .catch((e) => setErr(e.message));
  };
  useEffect(() => { load(); }, [userID, status]);

  const save = async (v) => {
    const models = (v.allowed_models || "").split(/[\s,]+/).map((s) => s.trim()).filter(Boolean);
    const body = {
      name: v.name,
      model_scope_mode: v.model_scope_mode,
      allowed_models: models,
      expires_at: v.expires_at ? new Date(v.expires_at).toISOString() : null,
      clear_expires: !v.expires_at,
      capture_payload: !!v.capture_payload,
    };
    const send = async () => {
      try {
        if (editing.id) {
          await api(`/tokens/${editing.id}`, { method: "PUT", body });
        } else {
          const k = await api("/tokens", { method: "POST", body: { ...body, user_id: v.user_id } });
          setPlain(k.plaintext);
        }
        setEditing(null);
        load();
      } catch (e) {
        message.error(e.message);
      }
    };
    if (v.model_scope_mode === "allowlist" && models.length === 0) {
      Modal.confirm({
        title: "空白名单会拒绝全部模型",
        content: "保存后，这枚令牌不能调用任何模型。",
        okText: "仍然保存",
        cancelText: "返回修改",
        onOk: send,
      });
      return;
    }
    await send();
  };

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1>令牌</h1>
          <p>令牌属于当前账号。明文只在创建时出现一次。过期或不在白名单内的模型，对外和无效令牌是同一种错误。限流按账号计算。</p>
        </div>
        <Button type="primary" onClick={() => {
          const value = { user_id: userID, name: "", model_scope_mode: "all", allowed_models: "", capture_payload: false };
          setEditing(value);
          form.setFieldsValue(value);
        }}>新建</Button>
      </div>
      {err ? <Alert type="error" showIcon message={err} style={{ marginBottom: 12 }} /> : null}
      {plain ? (
        <Alert
          type="warning"
          showIcon
          style={{ marginBottom: 12 }}
          message="明文只显示这一次"
          description={(
            <span>
              <span style={{ wordBreak: "break-all" }}>{plain}</span>
              {" "}
              <Link to="/docs/test" state={{ key: plain }}>用 curl 和 Python 测试</Link>
            </span>
          )}
        />
      ) : null}
      <Space className="toolbar">
        {admin ? (
          <Select
            allowClear
            placeholder="全部账号"
            style={{ width: 180 }}
            value={userID}
            options={accounts.map((p) => ({ value: p.id, label: p.username }))}
            onChange={setUserID}
          />
        ) : null}
        <Select
          allowClear
          placeholder="状态"
          style={{ width: 140 }}
          value={status}
          options={[{ value: "active", label: "启用" }, { value: "disabled", label: "停用" }, { value: "revoked", label: "已吊销" }]}
          onChange={setStatus}
        />
        <Tag>RPM / TPM / 配额 规划中</Tag>
      </Space>
      <Table
        className="compact-table"
        rowKey="id"
        size="small"
        dataSource={items}
        pagination={false}
        tableLayout="fixed"
        columns={[
          ...(admin ? [{ title: "账号", dataIndex: "username", width: 120 }] : []),
          { title: "名称", dataIndex: "name", width: 140 },
          { title: "前缀", dataIndex: "prefix", width: 120 },
          { title: "范围", dataIndex: "model_scope_mode", width: 100 },
          { title: "状态", dataIndex: "status", width: 90, render: (v) => <StatusTag value={v} /> },
          { title: "过期", dataIndex: "expires_at", width: 170, render: when },
          { title: "最近使用", dataIndex: "last_used_at", width: 170, render: when },
          {
            title: "操作",
            width: 220,
            render: (_, row) => (
              <Space size={4}>
                <Button size="small" onClick={() => {
                  const value = { ...row, allowed_models: (row.allowed_models || []).join(", "), expires_at: row.expires_at ? row.expires_at.slice(0, 16) : "" };
                  setEditing(value);
                  form.setFieldsValue(value);
                }}>编辑</Button>
                {row.status === "active" ? (
                  <Button size="small" onClick={async () => { await api(`/tokens/${row.id}/disable`, { method: "POST" }); load(); }}>停用</Button>
                ) : null}
                {row.status === "active" ? (
                  <Popconfirm title="吊销这个令牌？" okText="吊销" cancelText="取消" onConfirm={async () => { await api(`/tokens/${row.id}/revoke`, { method: "POST" }); load(); }}>
                    <Button size="small">吊销</Button>
                  </Popconfirm>
                ) : null}
                <Popconfirm title="删除这个令牌？" okText="删除" cancelText="取消" onConfirm={async () => { await api(`/tokens/${row.id}`, { method: "DELETE" }); load(); }}>
                  <Button size="small" danger>删除</Button>
                </Popconfirm>
              </Space>
            ),
          },
        ]}
      />
      <Drawer
        title={editing?.id ? "编辑令牌" : "新建令牌"}
        width={drawerWidth}
        open={!!editing}
        onClose={() => setEditing(null)}
        destroyOnClose
        footer={<DrawerFooter onCancel={() => setEditing(null)} onOk={() => form.submit()} />}
      >
        <Form form={form} layout="vertical" onFinish={save}>
          {editing?.id || !admin ? null : (
            <Form.Item name="user_id" label="账号">
              <Select allowClear placeholder="当前账号" options={accounts.map((p) => ({ value: p.id, label: p.username }))} />
            </Form.Item>
          )}
          <Form.Item name="name" label="名称"><Input /></Form.Item>
          <Form.Item name="expires_at" label="过期时间"><Input type="datetime-local" /></Form.Item>
          <Form.Item name="model_scope_mode" label="模型范围">
            <Select options={[{ value: "all", label: "全部模型" }, { value: "allowlist", label: "白名单" }]} />
          </Form.Item>
          <Form.Item name="allowed_models" label="白名单别名" extra="多个别名用逗号分隔。白名单为空时，保存前会提示：该令牌将拒绝全部模型。">
            <Input />
          </Form.Item>
          <Form.Item name="capture_payload" label="记录请求和响应正文" valuePropName="checked"
            extra="打开后，这个令牌的调用会在调用过程页保存 Prompt 和 Response，敏感信息脱敏，默认保留 7 天。需要在网关配置里把 payload_mode 设为 token 或 all。">
            <Switch />
          </Form.Item>
        </Form>
      </Drawer>
    </div>
  );
}
