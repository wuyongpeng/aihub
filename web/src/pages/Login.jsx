import React, { useState } from "react";
import { useNavigate } from "react-router-dom";
import { Alert, Button, Card, Form, Input } from "antd";
import { api } from "../api";

export default function Login() {
  const nav = useNavigate();
  const [mode, setMode] = useState("login");
  const [err, setErr] = useState("");
  const [loading, setLoading] = useState(false);
  const registering = mode === "register";

  return (
    <div className="login-wrap">
      <Card className="login-card">
        <div className="login-brand">
          <img src="/icon.svg" alt="" />
          <span>TokenFlux</span>
        </div>
        <h1 style={{ margin: "8px 0 4px" }}>{registering ? "注册" : "登录"}</h1>
        <p className="hint">
          {registering
            ? "注册后即可创建自己的令牌。限流按账号计算。"
            : "演示账号 admin / admin123，由 seed 创建。"}
        </p>
        {err ? <Alert type="error" showIcon message={err} style={{ margin: "12px 0" }} /> : null}
        <Form
          key={mode}
          layout="vertical"
          style={{ marginTop: 16 }}
          onFinish={async (v) => {
            setLoading(true);
            setErr("");
            try {
              await api(registering ? "/register" : "/login", {
                method: "POST",
                body: { username: v.username, password: v.password },
              });
              nav("/");
            } catch (e) {
              setErr(e.message);
            } finally {
              setLoading(false);
            }
          }}
        >
          <Form.Item
            name="username"
            label="用户名"
            rules={registering ? [
              { required: true, message: "请输入用户名" },
              { pattern: /^[A-Za-z][A-Za-z0-9_-]{2,31}$/, message: "3 到 32 位，以字母开头" },
            ] : [{ required: true, message: "请输入用户名" }]}
          >
            <Input autoFocus autoComplete="username" />
          </Form.Item>
          <Form.Item
            name="password"
            label="密码"
            rules={registering ? [
              { required: true, message: "请输入密码" },
              { min: 8, max: 72, message: "密码需要 8 到 72 位" },
            ] : [{ required: true, message: "请输入密码" }]}
          >
            <Input.Password autoComplete={registering ? "new-password" : "current-password"} />
          </Form.Item>
          {registering ? (
            <Form.Item
              name="confirm"
              label="确认密码"
              dependencies={["password"]}
              rules={[
                { required: true, message: "请再次输入密码" },
                ({ getFieldValue }) => ({
                  validator(_, value) {
                    if (!value || getFieldValue("password") === value) return Promise.resolve();
                    return Promise.reject(new Error("两次密码不一致"));
                  },
                }),
              ]}
            >
              <Input.Password autoComplete="new-password" />
            </Form.Item>
          ) : null}
          <Button type="primary" htmlType="submit" block loading={loading}>{registering ? "注册" : "登录"}</Button>
        </Form>
        <Button
          type="link"
          block
          style={{ marginTop: 8 }}
          onClick={() => {
            setErr("");
            setMode(registering ? "login" : "register");
          }}
        >
          {registering ? "已有账号，去登录" : "没有账号？注册"}
        </Button>
      </Card>
    </div>
  );
}
