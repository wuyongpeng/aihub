import React, { useEffect, useState } from "react";
import { Alert, Empty, Table, Tabs } from "antd";
import { api } from "../api";
import { when } from "../format";
import { StatusTag } from "../ui";
import Records from "./Records";

function Audit() {
  const [rows, setRows] = useState([]);
  const [err, setErr] = useState("");
  useEffect(() => {
    api("/audit-logs", { query: { page_size: 50 } })
      .then((d) => setRows(d.items || []))
      .catch((e) => setErr(e.message));
  }, []);
  if (err) return <Alert type="error" showIcon message={err} />;
  if (!rows.length) return <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="还没有审计记录。" />;
  return (
    <Table
      className="compact-table"
      size="small"
      rowKey="id"
      dataSource={rows}
      pagination={false}
      columns={[
        { title: "时间", dataIndex: "created_at", width: 170, render: when },
        { title: "操作者", dataIndex: "admin_username", width: 120 },
        { title: "动作", dataIndex: "action", width: 160 },
        { title: "对象", width: 160, render: (_, row) => `${row.object_type} ${row.object_id}` },
        { title: "结果", dataIndex: "result", width: 90, render: (v) => <StatusTag value={v === "ok" ? "success" : "error"} /> },
      ]}
    />
  );
}

export default function Logs() {
  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1>日志</h1>
          <p>调用日志是用量记录。审计日志只追加，不能在这里修改或删除。</p>
        </div>
      </div>
      <Tabs items={[
        { key: "usage", label: "调用日志", children: <Records bare /> },
        { key: "audit", label: "审计日志", children: <Audit /> },
      ]} />
    </div>
  );
}
