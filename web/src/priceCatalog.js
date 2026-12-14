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
      const entry = { ...price, vendor_id: vendor.id, vendor_name: vendor.name, currency: vendor.currency, source: vendor.source };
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

export function costSummary(row) {
  if (row?.input_cost == null && row?.output_cost == null) return "";
  const parts = ["输入 " + (row.input_cost ?? "—")];
  if (row.cached_input_cost != null) parts.push("缓存 " + row.cached_input_cost);
  parts.push("输出 " + (row.output_cost ?? "—"));
  return parts.join(" · ");
}

export function costUnit(row) {
  const currency = row?.cost_currency || row?.currency || "";
  if (currency === "CNY") return "元 / 百万 token";
  if (currency === "USD") return "美元 / 百万 token";
  return "/ 百万 token";
}
