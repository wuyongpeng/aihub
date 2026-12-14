// 主流厂商的连接预设。path_prefix 是接口前缀，不同厂商不一样，保存时原样提交。
// supported_endpoints 是厂商原生支持的接口，网关对这些接口直接透传，没有列出的会走协议转换。
export const providerPresets = [
  { key: "openai", name: "OpenAI", base_url: "https://api.openai.com", path_prefix: "/v1", supported_endpoints: ["chat", "responses"] },
  { key: "deepseek", name: "DeepSeek", base_url: "https://api.deepseek.com", path_prefix: "/v1", logo: "/logos/deepseek.svg", supported_endpoints: ["chat", "responses"] },
  { key: "doubao", name: "豆包方舟（火山引擎）", base_url: "https://ark.cn-beijing.volces.com", path_prefix: "/api/v3", logo: "/logos/doubao.svg" },
  { key: "mimo", name: "小米 MiMo", base_url: "https://api.xiaomimimo.com", path_prefix: "/v1", logo: "/logos/mimo.png", supported_endpoints: ["chat", "responses"] },
  { key: "glm", name: "智谱 GLM", base_url: "https://open.bigmodel.cn", path_prefix: "/api/paas/v4", logo: "/logos/glm.png" },
  { key: "qwen", name: "通义千问（百炼兼容模式）", base_url: "https://dashscope.aliyuncs.com", path_prefix: "/compatible-mode/v1", logo: "/logos/qwen.svg" },
  { key: "kimi", name: "Moonshot Kimi", base_url: "https://api.moonshot.cn", path_prefix: "/v1", logo: "/logos/kimi.svg" },
  { key: "minimax", name: "MiniMax", base_url: "https://api.minimaxi.com", path_prefix: "/v1", logo: "/logos/minimax.svg" },
  { key: "qianfan", name: "百度千帆", base_url: "https://qianfan.baidubce.com", path_prefix: "/v2" },
  { key: "gemini", name: "Google Gemini（OpenAI 兼容）", base_url: "https://generativelanguage.googleapis.com", path_prefix: "/v1beta/openai" },
  { key: "anthropic", name: "Anthropic", base_url: "https://api.anthropic.com", path_prefix: "/v1", protocol_family: "anthropic" },
  { key: "custom", name: "自定义地址", base_url: "", path_prefix: "" },
];

export function presetFor(row) {
  return providerPresets.find((p) => p.key !== "custom" && p.base_url === row.base_url && (p.path_prefix || "/v1") === (row.path_prefix || "/v1"))?.key || "custom";
}

