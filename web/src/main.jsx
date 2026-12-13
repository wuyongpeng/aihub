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
        colorBgLayout: "#f7f8f7",
        colorBgContainer: "#ffffff",
        borderRadius: 8,
        fontSize: 13,
        fontFamily: '"PingFang SC", "Hiragino Sans GB", "Noto Sans SC", "Microsoft YaHei", sans-serif',
      },
      components: {
        Layout: { siderBg: "#f7f8f7", bodyBg: "#f7f8f7" },
        Table: {
          cellPaddingBlockSM: 6,
          cellPaddingInlineSM: 10,
          headerBg: "#e7f3f1",
          rowSelectedBg: "#e7f3f1",
          rowHoverBg: "#f4f6f5",
        },
      },
    }}
  >
    <App />
  </ConfigProvider>,
);
