import React, { useEffect, useState } from "react";
import { Link, NavLink, Outlet } from "react-router-dom";
import { api } from "../api";
import { CopyButton } from "./ApiReference";
import { endpoints, groups } from "../apiReference";

const methodColor = { POST: "blue", GET: "green" };

function DocNav() {
  return (
    <aside className="doc-nav">
      <NavLink to="/docs" end className={({ isActive }) => "doc-nav-item" + (isActive ? " active" : "")}>产品介绍</NavLink>
      <NavLink
        to="/docs/test"
        className={({ isActive }) => "doc-nav-item" + (isActive ? " active" : "")}
      >
        调用测试
      </NavLink>
      <div className="doc-nav-label">API 文档</div>
      {groups.map((group) => (
        <div className="doc-nav-group" key={group.title}>
          <div className="doc-nav-sublabel">{group.title}</div>
          {group.items.map((key) => (
            <NavLink
              key={key}
              to={"/docs/api/" + key}
              className={({ isActive }) => "doc-nav-item" + (isActive ? " active" : "")}
            >
              <span className={"doc-method " + endpoints[key].method.toLowerCase()}>{endpoints[key].method}</span>
              <span>{endpoints[key].nav}</span>
            </NavLink>
          ))}
        </div>
      ))}
      <NavLink
        to="/docs/capabilities"
        className={({ isActive }) => "doc-nav-item" + (isActive ? " active" : "")}
      >
        网关能力
      </NavLink>
    </aside>
  );
}

export default function DocCenter() {
  return (
    <div className="doc-shell">
      <header className="doc-topbar">
        <Link to="/docs" className="doc-brand">
          <img src="/icon.svg" alt="" />
          <span>TokenFlux</span>
          <span className="doc-brand-sub">文档中心</span>
        </Link>
        <Link to="/" className="doc-back">返回控制台</Link>
      </header>
      <div className="doc-layout">
        <DocNav />
        <main className="doc-main">
          <Outlet />
        </main>
      </div>
    </div>
  );
}

const quickStart = [
  { title: "创建令牌", body: "登录控制台，在“令牌”页创建一个 API Key。可以限定令牌能调用哪些模型，并设置 RPM、TPM 和每日 token 上限。" },
  { title: "选择模型", body: "在“模型广场”查看可用的模型和对外 ID。同一个模型可以挂多个上游，网关按路由策略选择其中一个。" },
  { title: "调用接口", body: "把 OpenAI 或 Anthropic SDK 的 base_url 换成网关地址，api_key 换成令牌页签发的 API Key。接口路径和参数保持不变。" },
];

const features = [
  { title: "统一协议", body: "同时提供 OpenAI Chat Completions、Responses、Embeddings 和 Anthropic Messages 接口，语音接口按 OpenAI 风格开放。" },
  { title: "多上游路由", body: "一个模型挂多家供应商，按价格、延迟或吞吐排序。供应商出错时熔断，冷却后自动试探恢复。" },
  { title: "流式代理", body: "SSE 事件收到即转发，记录首包延迟和包间延迟，流式过程中的 usage 会被解析并记账。" },
  { title: "限流与计量", body: "按账号限制 RPM、TPM、每日 token 和并发数。每次调用的 token、费用和耗时都写入请求日志和 Trace。" },
];

const sample = [
  "curl https://<网关地址>/v1/chat/completions \\",
  "  -H \"Authorization: Bearer <API Key>\" \\",
  "  -H \"Content-Type: application/json\" \\",
  "  -d '{",
  "    \"model\": \"<模型ID>\",",
  "    \"messages\": [{\"role\": \"user\", \"content\": \"你好\"}],",
  "    \"stream\": true",
  "  }'",
].join("\n");

export function DocIntro() {
  const [base, setBase] = useState("");
  useEffect(() => {
    api("/gateway-endpoint").then((d) => setBase(d.base_url || "")).catch(() => {});
  }, []);
  const code = base ? sample.replace("https://<网关地址>", base) : sample;

  return (
    <article className="doc-article">
      <h1>TokenFlux 是什么</h1>
      <p className="doc-lead">
        TokenFlux 是一个 AI 网关。应用只需要对接一套接口，网关负责把请求转给不同厂商的模型，并统一处理鉴权、限流、计费和调用记录。
      </p>

      <h2>它能做什么</h2>
      <div className="doc-features">
        {features.map((item) => (
          <div className="doc-feature" key={item.title}>
            <h3>{item.title}</h3>
            <p>{item.body}</p>
          </div>
        ))}
      </div>

      <h2>三步接入</h2>
      <ol className="doc-steps">
        {quickStart.map((step) => (
          <li key={step.title}>
            <strong>{step.title}</strong>
            <p>{step.body}</p>
          </li>
        ))}
      </ol>

      <h2>第一次调用</h2>
      <p>下面是一个流式对话请求。接入地址取自当前网关配置，示例模型需要在模型广场里存在并处于启用状态。</p>
      <div className="api-code">
        <div className="api-code-head">
          <span>bash</span>
          <CopyButton text={code} />
        </div>
        <pre>{code}</pre>
      </div>

      <h2>接下来</h2>
      <ul className="doc-links">
        <li><Link to="/docs/test">调用测试</Link>：创建令牌后，用 curl 和 Python 分别测试 Chat Completions、Responses 和 Messages。</li>
        <li><Link to="/docs/api/chat">API 文档</Link>：每个接口的参数、响应、错误码和代码示例。</li>
        <li><Link to="/docs/capabilities">网关能力</Link>：请求在网关里经过的阶段，以及客户端协议到上游协议的直通和转换。</li>
      </ul>
    </article>
  );
}
