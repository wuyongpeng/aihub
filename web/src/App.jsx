import React, { useEffect, useState } from "react";
import { BrowserRouter, Route, Routes, useLocation, useNavigate, Outlet } from "react-router-dom";
import { Button, Layout, Menu, Spin } from "antd";
import { api } from "./api";
import Login from "./pages/Login";
import Overview from "./pages/Overview";
import Projects from "./pages/Projects";
import Users from "./pages/Users";
import Models from "./pages/Models";
import Records from "./pages/Records";

const { Sider, Header, Content } = Layout;

const items = [
  { key: "/", label: "总览" },
  { key: "/projects", label: "项目" },
  { key: "/users", label: "用户与会话" },
  { key: "/models", label: "模型" },
  { key: "/records", label: "调用记录" },
];

function Shell() {
  const nav = useNavigate();
  const loc = useLocation();
  const [me, setMe] = useState(null);
  const [ready, setReady] = useState(false);

  useEffect(() => {
    api("/me")
      .then(setMe)
      .catch(() => nav("/login", { replace: true }))
      .finally(() => setReady(true));
  }, [nav]);

  if (!ready || !me) {
    return <div className="login-wrap"><Spin /></div>;
  }

  return (
    <Layout style={{ minHeight: "100vh", background: "#f4f1ea" }}>
      <Sider width={216} style={{ background: "#1c2430" }}>
        <div className="brand">AI 网关<span>项目 · 模型 · 用量</span></div>
        <Menu
          theme="dark"
          mode="inline"
          selectedKeys={[loc.pathname === "/" ? "/" : loc.pathname]}
          items={items}
          style={{ background: "#1c2430" }}
          onClick={({ key }) => nav(key)}
        />
      </Sider>
      <Layout style={{ background: "#f4f1ea" }}>
        <Header style={{ background: "transparent", display: "flex", justifyContent: "flex-end", alignItems: "center", padding: "0 24px" }}>
          <span className="hint" style={{ marginRight: 12 }}>{me.username}</span>
          <Button
            onClick={async () => {
              await api("/logout", { method: "POST" });
              nav("/login");
            }}
          >
            退出
          </Button>
        </Header>
        <Content>
          <Outlet />
        </Content>
      </Layout>
    </Layout>
  );
}

export default function App() {
  return (
    <BrowserRouter>
      <Routes>
        <Route path="/login" element={<Login />} />
        <Route path="/" element={<Shell />}>
          <Route index element={<Overview />} />
          <Route path="projects" element={<Projects />} />
          <Route path="users" element={<Users />} />
          <Route path="models" element={<Models />} />
          <Route path="records" element={<Records />} />
        </Route>
      </Routes>
    </BrowserRouter>
  );
}
