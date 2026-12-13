import React, { useEffect, useState } from "react";
import { Alert, Drawer, Table } from "antd";
import { api } from "../api";
import { when } from "../format";
import { StatusTag } from "../ui";

const actionText = {
  "api.call": "调用接口",
  "api.modify": "修改接口",
  login: "登录",
  logout: "退出",
  register: "注册",
  "account.update": "修改用户",
  "token.create": "创建令牌",
  "token.update": "修改令牌",
  "token.revoke": "吊销令牌",
  "token.disable": "停用令牌",
  "token.delete": "删除令牌",
  "provider.create": "新建供应商",
  "provider.update": "修改供应商",
  "provider.archive": "归档供应商",
  "provider.test": "测试供应商",
  "model.create": "新建模型",
  "model.update": "修改模型",
  "model.archive": "归档模型",
  "model.import": "导入模型",
  "price.create": "保存售价",
  "routing_policy.update": "修改路由策略",
};

function summary(value) {
  if (!value) return "—";
  if (typeof value === "string") return value;
  return JSON.stringify(value, null, 2);
}

export default function Audit() {
  const [rows, setRows] = useState([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [err, setErr] = useState("");
  const [detail, setDetail] = useState(null);
  const pageSize = 20;

  useEffect(() => {
    api("/audit-logs", { query: { page, page_size: pageSize } })
      .then((d) => {
        setRows(d.items || []);
        setTotal(d.total || 0);
      })
      .catch((e) => setErr(e.message));
  }, [page]);

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1>操作审计</h1>
          <p>这里记录管理端调用的接口，以及管理员的修改。记录只读，不能在这里改或删。</p>
        </div>
      </div>
      {err ? <Alert type="error" showIcon message={err} style={{ marginBottom: 12 }} /> : null}
      <Table
        className="compact-table"
        size="small"
        rowKey="id"
        dataSource={rows}
        pagination={{ current: page, pageSize, total, onChange: setPage }}
        onRow={(row) => ({ onClick: () => setDetail(row) })}
        columns={[
          { title: "时间", dataIndex: "created_at", width: 180, render: when },
          { title: "操作者", dataIndex: "admin_username", width: 120 },
          { title: "动作", dataIndex: "action", width: 140, render: (v) => actionText[v] || v },
          { title: "对象", render: (_, row) => `${row.object_type || ""} ${row.object_id || ""}`.trim() || "—" },
          { title: "结果", dataIndex: "result", width: 90, render: (v) => <StatusTag value={v === "ok" ? "success" : "error"} /> },
        ]}
      />
      <Drawer title="审计详情" width={640} open={!!detail} onClose={() => setDetail(null)}>
        {detail ? (
          <dl className="detail-list">
            <dt>时间</dt><dd>{when(detail.created_at)}</dd>
            <dt>操作者</dt><dd>{detail.admin_username}</dd>
            <dt>动作</dt><dd>{actionText[detail.action] || detail.action}</dd>
            <dt>对象</dt><dd>{detail.object_type} {detail.object_id}</dd>
            <dt>结果</dt><dd>{detail.result === "ok" ? "成功" : "失败"}</dd>
            <dt>说明</dt><dd>{detail.error_message || "—"}</dd>
            <dt>修改前</dt><dd><pre className="audit-json">{summary(detail.before_summary)}</pre></dd>
            <dt>修改后</dt><dd><pre className="audit-json">{summary(detail.after_summary)}</pre></dd>
          </dl>
        ) : null}
      </Drawer>
    </div>
  );
}
