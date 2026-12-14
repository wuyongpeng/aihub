import { api } from "./api";

let pending = null;

// getPriceCatalog 读取内置的厂商参考价目录，整个控制台只请求一次。
export function getPriceCatalog() {
  if (!pending) {
    pending = api("/price-catalog").catch(() => {
      pending = null;
      return null;
    });
  }
  return pending;
}

function normalize(model) {
  return String(model || "").trim().toLowerCase().replaceAll(".", "-").split("/").pop();
}

// matchPrice 按上游模型名查找参考价，允许带日期后缀，例如 doubao-seed-2.1-pro-260115。
// 和后端一致：先找精确匹配，再找带后缀的最长匹配。
export function matchPrice(catalog, model) {
  const name = normalize(model);
  if (!catalog || !name) return null;
  const exact = [];
  const prefixed = [];
  for (const vendor of catalog.vendors || []) {
    for (const price of vendor.models || []) {
      const entry = { ...price, unit: price.unit || vendor.unit, vendor_id: vendor.id, vendor_name: vendor.name, currency: vendor.currency, source: vendor.source };
      for (const key of [price.model, ...(price.aliases || [])]) {
        const k = normalize(key);
        if (name === k) exact.push(entry);
        else if (name.startsWith(k + "-")) prefixed.push({ keyLen: k.length, ...entry });
      }
    }
  }
  if (exact.length) return exact[0];
  prefixed.sort((a, b) => b.keyLen - a.keyLen);
  return prefixed[0] || null;
}

// 计费单位。文本模型按每百万 token，语音模型按音频小时或每万字符。
const unitText = {
  per_million_tokens: { CNY: "元 / 百万 token", USD: "美元 / 百万 token" },
  per_hour: { CNY: "元 / 小时音频", USD: "美元 / 小时音频" },
  per_10k_characters: { CNY: "元 / 万字符", USD: "美元 / 万字符" },
};

export function billingUnit(row) {
  return row?.cost_unit || row?.unit || "per_million_tokens";
}

export function isFree(row) {
  return row?.input_cost === 0 && (row?.output_cost == null || row.output_cost === 0);
}

// costSummary 给出价格数字。按 token 计费的列出输入、缓存命中和输出，其他单位只有一个单价。
export function costSummary(row) {
  if (row?.input_cost == null && row?.output_cost == null) return "";
  if (isFree(row)) return "免费";
  if (billingUnit(row) !== "per_million_tokens") return String(row.input_cost ?? "—");
  const parts = ["输入 " + (row.input_cost ?? "—")];
  if (row.cached_input_cost != null) parts.push("缓存 " + row.cached_input_cost);
  parts.push("输出 " + (row.output_cost ?? "—"));
  return parts.join(" · ");
}

export function costUnit(row) {
  if (isFree(row)) return "";
  const currency = row?.cost_currency || row?.currency || "";
  return (unitText[billingUnit(row)] || {})[currency] || "";
}

export function unitLabel(unit) {
  return { per_million_tokens: "百万 token", per_hour: "小时音频", per_10k_characters: "万字符" }[unit] || unit;
}
