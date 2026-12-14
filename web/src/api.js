export class ApiError extends Error {
  constructor(status, message) {
    super(message);
    this.status = status;
  }
}

export async function api(path, { method = "GET", body, query } = {}) {
  const url = new URL("/admin/api" + path, window.location.origin);
  if (query) {
    for (const [k, v] of Object.entries(query)) {
      if (v !== undefined && v !== null && v !== "") url.searchParams.set(k, String(v));
    }
  }
  const res = await fetch(url.pathname + url.search, {
    method,
    credentials: "include",
    headers: body ? { "Content-Type": "application/json" } : undefined,
    body: body ? JSON.stringify(body) : undefined,
  });
  const text = await res.text();
  let data = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = { error: text };
    }
  }
  if (!res.ok) {
    const message = data?.error?.message || (typeof data?.error === "string" ? data.error : res.statusText);
    throw new ApiError(res.status, message);
  }
  if (data && Object.prototype.hasOwnProperty.call(data, "data")) return data.data;
  return data;
}

// streamApi 读取控制台的 SSE 接口（fetch + POST，EventSource 不支持 POST）。
// 每个事件按 event / data 解析后交给对应的回调。
export async function streamApi(path, body, { onMeta, onDelta, onKeepalive, onDone } = {}) {
  const res = await fetch("/admin/api" + path, {
    method: "POST",
    credentials: "include",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  if (!res.ok) {
    const text = await res.text();
    let data = null;
    try {
      data = JSON.parse(text);
    } catch {
      data = { error: text };
    }
    throw new ApiError(res.status, data?.error?.message || res.statusText);
  }
  const dispatch = (frame) => {
    let event = "message";
    const dataLines = [];
    for (const line of frame.split("\n")) {
      if (line.startsWith("event:")) event = line.slice(6).trim();
      else if (line.startsWith("data:")) dataLines.push(line.slice(5).trimStart());
    }
    if (!dataLines.length) return;
    let data;
    try {
      data = JSON.parse(dataLines.join("\n"));
    } catch {
      return;
    }
    if (event === "meta") onMeta?.(data);
    else if (event === "delta") onDelta?.(data);
    else if (event === "keepalive") onKeepalive?.(data);
    else if (event === "done") onDone?.(data);
  };
  const reader = res.body.getReader();
  const decoder = new TextDecoder();
  let buffer = "";
  for (;;) {
    const { value, done } = await reader.read();
    if (done) break;
    buffer += decoder.decode(value, { stream: true });
    let idx;
    while ((idx = buffer.indexOf("\n\n")) >= 0) {
      dispatch(buffer.slice(0, idx));
      buffer = buffer.slice(idx + 2);
    }
  }
  if (buffer.trim()) dispatch(buffer);
}
