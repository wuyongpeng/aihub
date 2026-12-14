import React, { useEffect, useState } from "react";
import { BrowserRouter, Link, Navigate, Route, Routes, useLocation, useNavigate, Outlet, useParams } from "react-router-dom";
import { Button, Layout, Spin } from "antd";
import { api } from "./api";
import Login from "./pages/Login";
import Overview from "./pages/Overview";
import Accounts from "./pages/Accounts";
import Tokens from "./pages/Tokens";
import Models from "./pages/Models";
import Providers from "./pages/Providers";
import Logs from "./pages/Logs";
import Playground from "./pages/Playground";
import Catalog from "./pages/Catalog";
import Trace from "./pages/Trace";
import Sessions from "./pages/Sessions";
import Audit from "./pages/Audit";
import Routing from "./pages/Routing";
import Capabilities from "./pages/Capabilities";
import ApiReference from "./pages/ApiReference";
import DocCenter, { DocIntro } from "./pages/Docs";
import TokenTest from "./pages/TokenTest";
import PriceCatalog from "./pages/PriceCatalog";

const { Sider, Content } = Layout;

const chatItems = [{ key: "/playground", label: "游乐场" }];
const userRegularItems = [
  { key: "/", label: "概览" },
  { key: "/tokens", label: "令牌" },
  { key: "/catalog", label: "模型广场" },
  { key: "/price-catalog", label: "价格目录" },
  { key: "/routing", label: "路由策略" },
  { key: "/logs", label: "请求日志" },
];
const adminRegularItems = [
  { key: "/", label: "概览" },
  { key: "/tokens", label: "令牌" },
  { key: "/catalog", label: "模型广场" },
  { key: "/price-catalog", label: "价格目录" },
  { key: "/logs", label: "请求日志" },
];
const adminItems = [
  { key: "/accounts", label: "用户" },
  { key: "/models", label: "模型" },
  { key: "/providers", label: "供应商" },
  { key: "/routing", label: "路由策略" },
  { key: "/audit", label: "操作审计" },
];

const adminPaths = adminItems.filter((item) => item.key !== "/routing").map((item) => item.key);

function isAdminPath(pathname) {
  return adminPaths.some((path) => pathname === path || pathname.startsWith(path + "/"));
}

function NavGroup({ title, items, selected, onSelect }) {
  return (
    <div className="nav-group">
      <div className="nav-label">{title}</div>
      {items.map((item) => (
        <button
          key={item.key}
          type="button"
          className={selected === item.key ? "nav-item active" : "nav-item"}
          aria-current={selected === item.key ? "page" : undefined}
          onClick={() => onSelect(item.key)}
        >
          {item.label}
        </button>
      ))}
    </div>
  );
}

function ApiRedirect() {
  const { id } = useParams();
  return <Navigate to={"/docs/api/" + (id || "chat")} replace />;
}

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

  const admin = me.role === "admin";
  const selected = loc.pathname === "/" ? "/" : loc.pathname;
  if (!admin && isAdminPath(loc.pathname)) {
    return <Navigate to="/" replace />;
  }

  return (
    <Layout className="shell">
      <Sider width={220} className="sider" theme="light">
        <div className="brand">
          <img className="brand-mark" src="/icon.svg" alt="" />
          <span className="brand-name">TokenFlux</span>
        </div>
        <nav className="sider-nav" aria-label="主导航">
          <NavGroup title="聊天" items={chatItems} selected={selected} onSelect={nav} />
          <NavGroup title="常规" items={admin ? adminRegularItems : userRegularItems} selected={selected} onSelect={nav} />
          {admin ? <NavGroup title="管理" items={adminItems} selected={selected} onSelect={nav} /> : null}
        </nav>
        <div className="sider-foot">
          <span className="sider-user">
            <span>{me.username}</span>
            {me.email ? <span className="sider-email">{me.email}</span> : null}
          </span>
          <Button
            size="small"
            onClick={async () => {
              await api("/logout", { method: "POST" });
              nav("/login");
            }}
          >
            退出
          </Button>
        </div>
      </Sider>
      <Layout className="main">
        <header className="topbar">
          <Link to="/docs" className="topbar-doc">文档</Link>
        </header>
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
        <Route path="/docs" element={<DocCenter />}>
          <Route index element={<DocIntro />} />
          <Route path="api" element={<Navigate to="/docs/api/chat" replace />} />
          <Route path="api/:id" element={<ApiReference />} />
          <Route path="test" element={<TokenTest />} />
          <Route path="capabilities" element={<Capabilities />} />
        </Route>
        <Route path="/" element={<Shell />}>
          <Route index element={<Overview />} />
          <Route path="playground" element={<Playground />} />
          <Route path="accounts" element={<Accounts />} />
          <Route path="projects" element={<Navigate to="/accounts" replace />} />
          <Route path="users" element={<Navigate to="/accounts" replace />} />
          <Route path="tokens" element={<Tokens />} />
          <Route path="catalog" element={<Catalog />} />
          <Route path="capabilities" element={<Capabilities />} />
          <Route path="api-reference" element={<Navigate to="/api-reference/chat" replace />} />
          <Route path="api-reference/:id" element={<ApiReference />} />
          <Route path="price-catalog" element={<PriceCatalog />} />
          <Route path="trace/:request_id" element={<Trace />} />
          <Route path="provider-health" element={<Navigate to="/catalog" replace />} />
          <Route path="models" element={<Models />} />
          <Route path="providers" element={<Providers />} />
          <Route path="logs" element={<Logs />} />
          <Route path="sessions" element={<Sessions />} />
          <Route path="routing" element={<Routing />} />
          <Route path="audit" element={<Audit />} />
          <Route path="records" element={<Navigate to="/logs" replace />} />
          <Route path="endpoint" element={<Navigate to="/" replace />} />
        </Route>
      </Routes>
    </BrowserRouter>
  );
}
