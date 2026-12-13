import React, { useEffect, useState } from "react";
import { Alert, Button, Drawer, Input, Select, Space, Table } from "antd";
import { api } from "../api";
import { money, num, when } from "../format";

export default function Users() {
  const [accounts, setAccounts] = useState([]);
  const [userID, setUserID] = useState();
  const [q, setQ] = useState("");
  const [users, setUsers] = useState([]);
  const [err, setErr] = useState("");
  const [user, setUser] = useState(null);
  const [sessions, setSessions] = useState([]);
  const [session, setSession] = useState(null);
  const [records, setRecords] = useState([]);

  useEffect(() => {
    api("/accounts").then((d) => {
      setAccounts(d.items || []);
      const q = Number(new URLSearchParams(window.location.search).get("user_id"));
      if (q) setUserID(q);
    }).catch((e) => setErr(e.message));
  }, []);

  const load = (id = userID, query = q) => {
    api("/end-users", { query: { user_id: id, q: query } })
      .then((d) => setUsers(d.items || []))
      .catch((e) => setErr(e.message));
  };
  useEffect(() => { load(); }, [userID]);

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1>终端用户</h1>
          <p>这里只列出调用时带来的外部用户。同一个外部 ID 在不同账号下是各自独立的记录。没有带 X-End-User-Id 的请求不会创建用户。</p>
        </div>
      </div>
      {err ? <Alert type="error" showIcon message={err} style={{ marginBottom: 12 }} /> : null}
      <Space className="toolbar">
        <Select
          allowClear
          style={{ width: 180 }}
          value={userID}
          placeholder="全部账号"
          options={accounts.map((a) => ({ value: a.id, label: a.username }))}
          onChange={setUserID}
        />
        <Input.Search
          allowClear
          placeholder="外部用户 ID"
          style={{ width: 220 }}
          onSearch={(v) => { setQ(v); load(userID, v); }}
        />
      </Space>
      <Table
        className="compact-table"
        size="small"
        rowKey="id"
        dataSource={users}
        pagination={{ pageSize: 10 }}
        columns={[
          { title: "账号", dataIndex: "username", width: 120 },
          { title: "用户", dataIndex: "external_user_id", render: (v, row) => <a onClick={async () => {
            setUser(row);
            const d = await api(`/end-users/${row.id}/sessions`);
            setSessions(d.items || []);
          }}>{v}</a> },
          { title: "调用", dataIndex: "requests", render: num },
          { title: "会话", dataIndex: "session_count", render: num },
          { title: "Token", dataIndex: "total_tokens", render: num },
          { title: "费用", dataIndex: "cost", render: money },
          { title: "首次调用", dataIndex: "first_seen_at", render: when },
          { title: "最近调用", dataIndex: "last_seen_at", render: when },
        ]}
      />

      <Drawer title={user?.external_user_id} width={720} open={!!user} onClose={() => setUser(null)}>
        <Table
          size="small"
          rowKey="id"
          dataSource={sessions}
          pagination={false}
          columns={[
            { title: "会话", dataIndex: "external_session_id", render: (v, row) => <a onClick={async () => {
              const d = await api(`/sessions/${row.id}/records`, { query: { limit: 50 } });
              setSession(d.session || row);
              setRecords(d.items || []);
            }}>{v}</a> },
            { title: "调用", dataIndex: "requests", render: num },
            { title: "Token", dataIndex: "total_tokens", render: num },
            { title: "费用", dataIndex: "cost", render: money },
            { title: "最后活跃", dataIndex: "last_seen_at", render: when },
          ]}
        />
      </Drawer>

      <Drawer title={session?.external_session_id || "会话记录"} width={760} open={!!session} onClose={() => setSession(null)}>
        <Table
          size="small"
          rowKey="id"
          dataSource={records}
          pagination={{ pageSize: 8 }}
          columns={[
            { title: "时间", dataIndex: "created_at", render: when },
            { title: "协议", dataIndex: "protocol" },
            { title: "模型", dataIndex: "model_alias" },
            { title: "状态", dataIndex: "status", render: (v) => (v === "success" ? "成功" : "失败") },
            { title: "耗时", dataIndex: "total_duration_ms", render: (v) => (v == null ? "—" : `${v} 毫秒`) },
            { title: "Token", dataIndex: "total_tokens", render: num },
            { title: "费用", dataIndex: "cost", render: money },
            { title: "供应商", dataIndex: "provider", render: (v) => v || "—" },
            { title: "上游模型", dataIndex: "upstream_model", render: (v) => v ? <span title={v}>{v.length > 18 ? v.slice(0, 18) + "…" : v}</span> : "—" },
          ]}
        />
        <Button style={{ marginTop: 8 }} onClick={() => setSession(null)}>关闭</Button>
      </Drawer>
    </div>
  );
}
