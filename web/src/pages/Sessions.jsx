import React, { useEffect, useState } from "react";
import { Alert, Drawer, Table } from "antd";
import { api } from "../api";
import { num, when } from "../format";

function shortModel(value) {
  if (!value) return "—";
  const text = value.length > 18 ? value.slice(0, 18) + "…" : value;
  return <span title={value}>{text}</span>;
}

function duration(row) {
  const value = row.duration_ms ?? row.total_duration_ms;
  return value == null ? "—" : `${value} 毫秒`;
}

export default function Sessions() {
  const [users, setUsers] = useState([]);
  const [sessions, setSessions] = useState([]);
  const [records, setRecords] = useState([]);
  const [user, setUser] = useState(null);
  const [session, setSession] = useState(null);
  const [err, setErr] = useState("");

  useEffect(() => {
    api("/end-users")
      .then((d) => setUsers(d.items || []))
      .catch((e) => setErr(e.message));
  }, []);

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1>会话</h1>
          <p>按时间查看一次会话里的请求。这里只显示成功或失败、耗时和 Token。</p>
        </div>
      </div>
      {err ? <Alert type="error" showIcon message={err} /> : null}
      {!users.length ? <p className="hint">暂无数据</p> : (
        <Table
          className="compact-table"
          size="small"
          rowKey="id"
          dataSource={users}
          pagination={{ pageSize: 10 }}
          columns={[
            { title: "用户", dataIndex: "external_user_id", render: (value, row) => (
              <a onClick={async () => {
                setUser(row);
                setSessions([]);
                const d = await api(`/end-users/${row.id}/sessions`);
                setSessions(d.items || []);
              }}>{value}</a>
            ) },
            { title: "调用", dataIndex: "requests", render: num },
            { title: "会话", dataIndex: "session_count", render: num },
            { title: "Token", dataIndex: "total_tokens", render: num },
            { title: "最近调用", dataIndex: "last_seen_at", render: when },
          ]}
        />
      )}
      <Drawer title={user?.external_user_id || "会话"} width={680} open={!!user} onClose={() => setUser(null)}>
        {!sessions.length ? <p className="hint">暂无数据</p> : (
          <Table
            size="small"
            rowKey="id"
            dataSource={sessions}
            pagination={false}
            columns={[
              { title: "会话", dataIndex: "external_session_id", render: (value, row) => (
                <a onClick={async () => {
                  const d = await api(`/sessions/${row.id}/records`);
                  setSession(d.session || row);
                  setRecords(d.items || []);
                }}>{value}</a>
              ) },
              { title: "调用", dataIndex: "requests", render: num },
              { title: "Token", dataIndex: "total_tokens", render: num },
              { title: "最后活跃", dataIndex: "last_seen_at", render: when },
            ]}
          />
        )}
      </Drawer>
      <Drawer title={session?.external_session_id || "会话记录"} width={720} open={!!session} onClose={() => setSession(null)}>
        {!records.length ? <p className="hint">暂无数据</p> : (
          <Table
            size="small"
            rowKey="id"
            dataSource={records}
            pagination={{ pageSize: 8 }}
            columns={[
              { title: "时间", dataIndex: "created_at", render: when },
              { title: "状态", render: (_, row) => row.status_text || (row.status === "success" ? "成功" : "失败") },
              { title: "耗时", render: (_, row) => duration(row) },
              { title: "Token", dataIndex: "total_tokens", render: num },
              { title: "供应商", dataIndex: "provider", render: (value) => value || "—" },
              { title: "上游模型", dataIndex: "upstream_model", render: shortModel },
            ]}
          />
        )}
      </Drawer>
    </div>
  );
}
