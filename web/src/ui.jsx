import { Button, Tag } from "antd";

export const drawerWidth = 720;

const statusText = {
  active: "启用",
  disabled: "停用",
  archived: "已归档",
  revoked: "已吊销",
  success: "成功",
  error: "失败",
};

const statusColor = {
  active: "green",
  success: "green",
  error: "red",
};

export function StatusTag({ value }) {
  if (!value) return <span className="hint">—</span>;
  return <Tag color={statusColor[value] || "default"}>{statusText[value] || value}</Tag>;
}

export function Planned({ title, detail }) {
  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1>{title}</h1>
          <p>{detail}</p>
        </div>
        <Tag>规划中</Tag>
      </div>
      <div className="panel">
        <p className="hint" style={{ margin: 0 }}>接口尚未提供，此页不展示示例数据。</p>
      </div>
    </div>
  );
}

export function DrawerFooter({ onCancel, onOk, okText = "保存" }) {
  return (
    <div className="drawer-footer">
      <Button onClick={onCancel}>取消</Button>
      <Button type="primary" onClick={onOk}>{okText}</Button>
    </div>
  );
}
