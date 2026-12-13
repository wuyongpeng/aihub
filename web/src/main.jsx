import React from "react";
import { createRoot } from "react-dom/client";
import { ConfigProvider } from "antd";
import zhCN from "antd/locale/zh_CN";
import App from "./App";
import "./styles.css";

createRoot(document.getElementById("root")).render(
  <ConfigProvider
    locale={zhCN}
    theme={{
      token: {
        colorPrimary: "#1f6f64",
        colorBgLayout: "#ffffff",
        borderRadius: 8,
        fontSize: 13,
        fontFamily: '"PingFang SC", "Hiragino Sans GB", "Noto Sans SC", "Microsoft YaHei", sans-serif',
      },
      components: {
        Layout: { siderBg: "#ffffff", bodyBg: "#ffffff" },
        Table: { cellPaddingBlockSM: 6, cellPaddingInlineSM: 10, headerBg: "#f7f4ee" },
      },
    }}
  >
    <App />
  </ConfigProvider>,
);
