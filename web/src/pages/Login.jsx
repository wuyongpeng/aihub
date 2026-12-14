import React, { useEffect, useRef, useState } from "react";
import { useNavigate } from "react-router-dom";
import { Alert, Button, Card, Form, Input } from "antd";
import { api } from "../api";

const titles = {
  code: "登录",
  password: "密码登录",
  forgot: "忘记密码",
};

export default function Login() {
  const nav = useNavigate();
  const [view, setView] = useState("code");
  const [err, setErr] = useState("");
  const [ok, setOk] = useState("");
  const [loading, setLoading] = useState(false);
  const [sending, setSending] = useState(false);
  const [countDown, setCountDown] = useState(0);
  const timerRef = useRef(null);

  useEffect(() => () => {
    if (timerRef.current) clearInterval(timerRef.current);
  }, []);

  const startCountDown = (seconds) => {
    if (timerRef.current) clearInterval(timerRef.current);
    setCountDown(seconds);
    timerRef.current = setInterval(() => {
      setCountDown((prev) => {
        if (prev <= 1) {
          clearInterval(timerRef.current);
          return 0;
        }
        return prev - 1;
      });
    }, 1000);
  };

  const switchView = (next) => {
    setErr("");
    setOk("");
    setCountDown(0);
    if (timerRef.current) clearInterval(timerRef.current);
    setView(next);
  };

  const sendCode = async (email, scene) => {
    setSending(true);
    setErr("");
    setOk("");
    try {
      const data = await api("/email/send-code", { method: "POST", body: { email, scene } });
      setOk(data.message);
      startCountDown(data.rate_limit_seconds || 60);
    } catch (e) {
      setErr(e.message);
    } finally {
      setSending(false);
    }
  };

  const codeButton = (getEmail, scene) => (
    <Button disabled={sending || countDown > 0} onClick={() => {
      const email = (getEmail() || "").trim();
      if (!email) {
        setErr("请输入邮箱地址");
        return;
      }
      sendCode(email, scene);
    }}>
      {countDown > 0 ? `${countDown}s` : "获取验证码"}
    </Button>
  );

  return (
    <div className="login-wrap">
      <Card className="login-card">
        <div className="login-brand">
          <img src="/icon.svg" alt="" />
          <span>TokenFlux</span>
        </div>
        <h1 style={{ margin: "8px 0 4px" }}>{titles[view]}</h1>
        {view === "code" ? <p className="hint">未注册邮箱验证通过后会自动创建账号。</p> : null}
        {err ? <Alert type="error" showIcon message={err} style={{ margin: "12px 0" }} /> : null}
        {ok ? <Alert type="success" showIcon message={ok} style={{ margin: "12px 0" }} /> : null}

        {view === "code" ? (
          <Form
            key="code"
            layout="vertical"
            style={{ marginTop: 16 }}
            onFinish={async (v) => {
              setLoading(true);
              setErr("");
              try {
                await api("/email/login", { method: "POST", body: { email: v.email, code: v.code } });
                nav("/");
              } catch (e) {
                setErr(e.message);
              } finally {
                setLoading(false);
              }
            }}
          >
            <Form.Item name="email" label="邮箱" rules={[{ required: true, type: "email", message: "请输入邮箱" }]}>
              <Input autoFocus autoComplete="email" />
            </Form.Item>
            <Form.Item label="验证码" required>
              <div style={{ display: "flex", gap: 8 }}>
                <Form.Item name="code" noStyle rules={[{ required: true, pattern: /^\d{6}$/, message: "请输入 6 位数字验证码" }]}>
                  <Input inputMode="numeric" maxLength={6} autoComplete="one-time-code" />
                </Form.Item>
                <Form.Item noStyle shouldUpdate>
                  {({ getFieldValue }) => codeButton(() => getFieldValue("email"), "login")}
                </Form.Item>
              </div>
            </Form.Item>
            <Button type="primary" htmlType="submit" block loading={loading}>登录</Button>
          </Form>
        ) : null}

        {view === "password" ? (
          <Form
            key="password"
            layout="vertical"
            style={{ marginTop: 16 }}
            onFinish={async (v) => {
              setLoading(true);
              setErr("");
              try {
                await api("/login", { method: "POST", body: { username: v.username, password: v.password } });
                nav("/");
              } catch (e) {
                setErr(e.message);
              } finally {
                setLoading(false);
              }
            }}
          >
            <Form.Item name="username" label="用户名" rules={[{ required: true, message: "请输入用户名" }]}>
              <Input autoFocus autoComplete="username" />
            </Form.Item>
            <Form.Item name="password" label="密码" rules={[{ required: true, message: "请输入密码" }]}>
              <Input.Password autoComplete="current-password" />
            </Form.Item>
            <Button type="primary" htmlType="submit" block loading={loading}>登录</Button>
          </Form>
        ) : null}

        {view === "forgot" ? (
          <Form
            key="forgot"
            layout="vertical"
            style={{ marginTop: 16 }}
            onFinish={async (v) => {
              setLoading(true);
              setErr("");
              setOk("");
              try {
                const data = await api("/password/reset", {
                  method: "POST",
                  body: { email: v.email, code: v.code, new_password: v.password },
                });
                setView("password");
                setOk(data.message);
                setCountDown(0);
                if (timerRef.current) clearInterval(timerRef.current);
              } catch (e) {
                setErr(e.message);
              } finally {
                setLoading(false);
              }
            }}
          >
            <Form.Item name="email" label="邮箱" rules={[{ required: true, type: "email", message: "请输入邮箱" }]}>
              <Input autoFocus autoComplete="email" />
            </Form.Item>
            <Form.Item label="验证码" required>
              <div style={{ display: "flex", gap: 8 }}>
                <Form.Item name="code" noStyle rules={[{ required: true, pattern: /^\d{6}$/, message: "请输入 6 位数字验证码" }]}>
                  <Input inputMode="numeric" maxLength={6} autoComplete="one-time-code" />
                </Form.Item>
                <Form.Item noStyle shouldUpdate>
                  {({ getFieldValue }) => codeButton(() => getFieldValue("email"), "reset_password")}
                </Form.Item>
              </div>
            </Form.Item>
            <Form.Item
              name="password"
              label="新密码"
              rules={[
                { required: true, message: "请输入新密码" },
                { min: 8, max: 72, message: "密码需要 8 到 72 位" },
              ]}
            >
              <Input.Password autoComplete="new-password" />
            </Form.Item>
            <Button type="primary" htmlType="submit" block loading={loading}>重置密码</Button>
          </Form>
        ) : null}

        <div style={{ marginTop: 8, display: "flex", justifyContent: "space-between" }}>
          {view !== "code" ? (
            <Button type="link" onClick={() => switchView("code")}>验证码登录</Button>
          ) : <span />}
          {view !== "password" ? (
            <Button type="link" onClick={() => switchView("password")}>用户名密码登录</Button>
          ) : (
            <Button type="link" onClick={() => switchView("forgot")}>忘记密码</Button>
          )}
        </div>
      </Card>
    </div>
  );
}
