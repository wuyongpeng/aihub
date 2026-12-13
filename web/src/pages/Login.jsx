import React, { useState } from "react";
import { useNavigate } from "react-router-dom";
import { Alert, Button, Card, Form, Input } from "antd";
import { api } from "../api";

export default function Login() {
  const nav = useNavigate();
  const [err, setErr] = useState("");
  const [loading, setLoading] = useState(false);

  return (
    <div className="login-wrap">
      <Card className="login-card">
        <div className="login-mark">AI GATEWAY</div>
        <h1 style={{ margin: "8px 0 4px" }}>管理后台</h1>
        <p className="hint">演示账号 admin / admin123，由 seed 创建。</p>
        {err ? <Alert type="error" showIcon message={err} style={{ margin: "12px 0" }} /> : null}
        <Form
          layout="vertical"
          style={{ marginTop: 16 }}
          onFinish={async (v) => {
            setLoading(true);
            setErr("");
            try {
              await api("/login", { method: "POST", body: v });
              nav("/");
            } catch (e) {
              setErr(e.message);
            } finally {
              setLoading(false);
            }
          }}
        >
          <Form.Item name="username" label="用户名" rules={[{ required: true }]}>
            <Input autoFocus autoComplete="username" />
          </Form.Item>
          <Form.Item name="password" label="密码" rules={[{ required: true }]}>
            <Input.Password autoComplete="current-password" />
          </Form.Item>
          <Button type="primary" htmlType="submit" block loading={loading}>登录</Button>
        </Form>
      </Card>
    </div>
  );
}
