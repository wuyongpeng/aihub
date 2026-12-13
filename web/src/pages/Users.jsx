import React, { useEffect, useState } from "react";
import { Alert, Button, Drawer, Input, Select, Space, Table } from "antd";
import { api } from "../api";
import { money, num, when } from "../format";

export default function Users() {
  const [projects, setProjects] = useState([]);
  const [projectID, setAppID] = useState();
  const [q, setQ] = useState("");
  const [users, setUsers] = useState([]);
  const [err, setErr] = useState("");
  const [user, setUser] = useState(null);
  const [sessions, setSessions] = useState([]);
  const [session, setSession] = useState(null);
  const [records, setRecords] = useState([]);

  useEffect(() => {
    api("/projects").then((d) => {
      const items = d.items || [];
      setProjects(items);
      if (items[0]) setAppID(items[0].id);
    }).catch((e) => setErr(e.message));
  }, []);

  const load = (id = projectID, query = q) => {
    if (!id) return;
    api("/end-users", { query: { project_id: id, q: query } })
      .then((d) => setUsers(d.items || []))
      .catch((e) => setErr(e.message));
  };
  useEffect(() => { load(); }, [projectID]);

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1>用户与会话</h1>
          <p>终端用户按项目隔离。点用户看会话，点会话看这次对话里的全部调用。</p>
        </div>
      </div>
      {err ? <Alert type="error" showIcon message={err} style={{ marginBottom: 12 }} /> : null}
      <Space className="filters">
        <Select
          style={{ width: 180 }}
          value={projectID}
          placeholder="选择项目"
          options={projects.map((a) => ({ value: a.id, label: a.name }))}
          onChange={setAppID}
        />
        <Input.Search
          allowClear
          placeholder="外部用户 ID"
          style={{ width: 220 }}
          onSearch={(v) => { setQ(v); load(projectID, v); }}
        />
      </Space>
      <Table
        rowKey="id"
        dataSource={users}
        pagination={{ pageSize: 10 }}
        columns={[
          { title: "用户", dataIndex: "external_user_id", render: (v, row) => <a onClick={async () => {
            setUser(row);
            const d = await api(`/end-users/${row.id}/sessions`);
            setSessions(d.items || []);
          }}>{v}</a> },
          { title: "调用", dataIndex: "requests", render: num },
          { title: "Token", dataIndex: "total_tokens", render: num },
          { title: "费用", dataIndex: "cost", render: money },
          { title: "创建", dataIndex: "created_at", render: when },
        ]}
      />

      <Drawer title={user?.external_user_id} width={640} open={!!user} onClose={() => setUser(null)}>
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
            { title: "状态", dataIndex: "status" },
            { title: "Token", dataIndex: "total_tokens", render: num },
            { title: "费用", dataIndex: "cost", render: money },
            { title: "错误", dataIndex: "error_code", render: (v) => v || "—" },
          ]}
        />
        <Button style={{ marginTop: 8 }} onClick={() => setSession(null)}>关闭</Button>
      </Drawer>
    </div>
  );
}
