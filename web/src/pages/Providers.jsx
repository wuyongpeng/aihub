import React, { useEffect, useState } from "react";
import { Alert, Button, Drawer, Form, Input, Modal, Popconfirm, Select, Space, Table, Tag, message } from "antd";
import { api } from "../api";
import { DrawerFooter, StatusTag, drawerWidth } from "../ui";
import { presetFor, providerPresets } from "../providerPresets";
import { costSummary, costUnit } from "../priceCatalog";

const blank = { status: "active" };

export default function Providers() {
  const [items, setItems] = useState([]);
  const [err, setErr] = useState("");
  const [view, setView] = useState("current");
  const [editing, setEditing] = useState(null);
  const [detail, setDetail] = useState(null);
  const [listing, setListing] = useState(null);
  const [models, setModels] = useState([]);
  const [listErr, setListErr] = useState("");
  const [listLoading, setListLoading] = useState(false);
  // 上游没有模型列表接口时，改为在抽屉里手动添加模型名。
  const [unsupported, setUnsupported] = useState(false);
  const [manualModel, setManualModel] = useState("");
  const [adding, setAdding] = useState(false);
  const [form] = Form.useForm();
  const [saving, setSaving] = useState(false);
  const [testing, setTesting] = useState(false);
  const [testResult, setTestResult] = useState(null);
  const keyValue = Form.useWatch("upstream_key", form);

  const load = () => api("/providers").then((d) => setItems(d.items || [])).catch((e) => setErr(e.message));
  useEffect(() => { load(); }, []);

  const rows = items.filter((row) => (view === "archived" ? row.status === "archived" : row.status !== "archived"));

  const open = (row) => {
    const value = row
      ? { ...row, path_prefix: row.path_prefix || "/v1", preset: presetFor(row), upstream_key: "" }
      : { ...blank, preset: "custom", path_prefix: "" };
    setEditing(value);
    setTestResult(null);
    form.setFieldsValue(value);
  };

  // 用表单里当前填写的地址、前缀和密钥做一次连通性测试，成功后把识别出的结果写回表单。
  const runTest = async () => {
    const v = await form.validateFields(["base_url", "upstream_key"]);
    setTesting(true);
    setTestResult(null);
    try {
      const d = await api("/providers/test-upstream", {
        method: "POST",
        body: {
          base_url: v.base_url.trim(),
          path_prefix: (form.getFieldValue("path_prefix") || "").trim(),
          upstream_key: v.upstream_key,
          protocol_family: form.getFieldValue("protocol_family") || "",
        },
      });
      setTestResult(d);
      if (d.reachable) {
        form.setFieldsValue({ base_url: d.base_url, path_prefix: d.path_prefix, protocol_family: d.protocol_family });
      }
    } catch (e) {
      setTestResult({ ok: false, reachable: false, message: e.message, base_url: "", path_prefix: "", protocol_family: "", latency_ms: 0 });
    } finally {
      setTesting(false);
    }
  };

  const saveStatus = async (row, status) => {
    try {
      await api(`/providers/${row.id}`, { method: "PUT", body: { name: row.name, base_url: row.base_url, path_prefix: row.path_prefix, status } });
      load();
    } catch (e) { message.error(e.message); }
  };

  const fetchModels = async (row) => {
    setListing(row);
    setModels([]);
    setListErr("");
    setUnsupported(false);
    setManualModel("");
    setListLoading(true);
    try {
      const d = await api(`/providers/${row.id}/model-list`, { method: "POST", body: { timeout_ms: 15000 } });
      setModels(d.items || []);
      setUnsupported(!!d.unsupported);
      if (!d.ok && !d.unsupported) setListErr(d.error || "读取失败");
    } catch (e) {
      setListErr(e.message);
    } finally {
      setListLoading(false);
    }
  };

  const addManualModel = async () => {
    const name = manualModel.trim();
    if (!name) {
      message.error("先填写上游模型名");
      return;
    }
    setAdding(true);
    try {
      const d = await api("/models/import", {
        method: "POST",
        body: {
          provider_id: listing.id,
          client_protocols: listing.protocol_family === "anthropic" ? ["messages"] : ["chat"],
          items: [{ upstream_model: name, display_name: name }],
        },
      });
      const item = (d.items || [])[0] || {};
      if (item.status === "error") {
        message.error(item.message || "添加失败");
        return;
      }
      message.success(item.status === "exists" ? `模型已存在：${item.public_id}` : `已添加 ${item.public_id}，启用前请在模型页设置售价`);
      setManualModel("");
      setModels((prev) => [...prev, { upstream_model: name, public_id: item.public_id, exists: true }]);
    } catch (e) {
      message.error(e.message);
    } finally {
      setAdding(false);
    }
  };

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1>供应商</h1>
          <p>新建时先选厂商，地址和接口前缀会自动填写，也可以自定义地址。保存前可以在弹窗里测试连通性。停用后不再调用，归档会保留配置。</p>
        </div>
        <Button type="primary" onClick={() => open(null)}>新建</Button>
      </div>
      {err ? <Alert type="error" showIcon message={err} style={{ marginBottom: 12 }} /> : null}
      <div className="toolbar">
        <Select
          value={view}
          style={{ width: 140 }}
          onChange={setView}
          options={[{ value: "current", label: "使用中" }, { value: "archived", label: "已归档" }]}
        />
      </div>
      <Table
        className="compact-table"
        rowKey="id"
        size="small"
        pagination={false}
        dataSource={rows}
        tableLayout="fixed"
        columns={[
          { title: "名称", dataIndex: "name", width: 160 },
          { title: "协议", dataIndex: "protocol_family", width: 100, render: (v) => v || "—" },
          { title: "模型数", dataIndex: "model_count", width: 80 },
          { title: "地址", dataIndex: "base_url", ellipsis: true },
          { title: "接口前缀", dataIndex: "path_prefix", width: 150, render: (v) => v || "/v1" },
          { title: "上游密钥", dataIndex: "upstream_key_masked", width: 120 },
          { title: "状态", dataIndex: "status", width: 90, render: (v) => <StatusTag value={v} /> },
          { title: "熔断", dataIndex: "circuit_state_text", width: 90, render: (v, row) => v || ({ closed: "正常", open: "熔断中", half_open: "试探中" }[row.circuit_state] || "正常") },
          {
            title: "操作",
            width: 360,
            render: (_, row) => (
              <Space size={4} wrap>
                <Button size="small" onClick={() => setDetail(row)}>详情</Button>
                {row.status === "archived" ? (
                  <Button size="small" onClick={() => saveStatus(row, "disabled")}>恢复</Button>
                ) : (
                  <Button size="small" onClick={() => saveStatus(row, row.status === "active" ? "disabled" : "active")}>
                    {row.status === "active" ? "禁用" : "启用"}
                  </Button>
                )}
                <Button size="small" onClick={() => fetchModels(row)}>模型列表</Button>
                <Button size="small" onClick={() => open(row)}>编辑</Button>
                <Button size="small" onClick={async () => {
                  try {
                    const d = await api(`/providers/${row.id}/test-upstream`, { method: "POST" });
                    message.open({ type: d.ok ? "success" : (d.reachable ? "warning" : "error"), content: `${d.message}（${d.latency_ms} ms）`, duration: 6 });
                  } catch (e) { message.error(e.message); }
                }}>测试</Button>
                {row.status !== "archived" ? (
                  <Popconfirm
                    title="归档这个供应商？"
                    description="归档后不再参与调用，配置和模型都会保留。"
                    okText="归档"
                    cancelText="取消"
                    onConfirm={async () => {
                      try { await api(`/providers/${row.id}`, { method: "DELETE" }); load(); }
                      catch (e) { message.error(e.message); }
                    }}
                  >
                    <Button size="small">归档</Button>
                  </Popconfirm>
                ) : null}
              </Space>
            ),
          },
        ]}
      />

      <Drawer
        title={detail ? `${detail.name}` : "供应商"}
        width={drawerWidth}
        open={!!detail}
        onClose={() => setDetail(null)}
        extra={detail ? <Button onClick={() => { const row = detail; setDetail(null); open(row); }}>编辑</Button> : null}
      >
        {detail ? (
          <dl className="detail-list">
            <dt>名称</dt><dd>{detail.name}</dd>
            <dt>标识</dt><dd>{detail.slug || "—"}</dd>
            <dt>状态</dt><dd><StatusTag value={detail.status} /></dd>
            <dt>连接地址</dt><dd>{detail.base_url}</dd>
            <dt>接口前缀</dt><dd>{detail.path_prefix || "/v1"}</dd>
            <dt>上游密钥</dt><dd>{detail.upstream_key_masked || "—"}</dd>
            <dt>协议</dt><dd>{detail.protocol_family || "—"}</dd>
            <dt>支持的接口</dt><dd>{(detail.supported_endpoints || []).join("，") || "—"}</dd>
            <dt>已挂模型</dt><dd>{detail.model_count ?? 0}</dd>
            <dt>首字节超时</dt><dd>{detail.timeout_first_byte_s ?? "—"} 秒</dd>
            <dt>空闲超时</dt><dd>{detail.timeout_idle_s ?? "—"} 秒</dd>
            <dt>总超时</dt><dd>{detail.timeout_total_s ?? "—"} 秒</dd>
          </dl>
        ) : null}
      </Drawer>

      <Modal
        title={editing?.id ? "编辑供应商" : "新建供应商"}
        width={640}
        open={!!editing}
        onCancel={() => setEditing(null)}
        destroyOnClose
        okText="保存"
        cancelText="取消"
        confirmLoading={saving}
        onOk={() => form.submit()}
      >
        <Form
          form={form}
          layout="vertical"
          initialValues={editing || blank}
          onFinish={async (v) => {
            setSaving(true);
            try {
              const body = {
                name: v.name.trim(),
                base_url: v.base_url.trim(),
                path_prefix: (v.path_prefix || "").trim(),
                upstream_key: v.upstream_key,
                protocol_family: ["openai", "anthropic"].includes(v.protocol_family) ? v.protocol_family : "",
                supported_endpoints: v.supported_endpoints,
                status: v.status || editing.status,
              };
              if (editing.id) await api(`/providers/${editing.id}`, { method: "PUT", body });
              else await api("/providers", { method: "POST", body });
              setEditing(null);
              load();
            } catch (e) { message.error(e.message); } finally { setSaving(false); }
          }}
        >
          {!editing?.id ? (
            <Form.Item name="preset" label="厂商">
              <Select
                placeholder="先选厂商，地址和接口前缀会自动填写"
                options={providerPresets.map((p) => ({
                  value: p.key,
                  label: (
                    <Space size={8}>
                      {p.logo ? <img src={p.logo} alt="" style={{ width: 16, height: 16, objectFit: "contain" }} /> : null}
                      <span>{p.name}</span>
                    </Space>
                  ),
                }))}
                onChange={(key) => {
                  const preset = providerPresets.find((p) => p.key === key) || providerPresets[providerPresets.length - 1];
                  const current = form.getFieldValue("name");
                  const nameWasPreset = providerPresets.some((p) => p.name === current);
                  form.setFieldsValue({
                    name: nameWasPreset || !current ? (preset.key === "custom" ? "" : preset.name) : current,
                    base_url: preset.base_url,
                    path_prefix: preset.path_prefix,
                    protocol_family: preset.protocol_family || "",
                    supported_endpoints: preset.supported_endpoints,
                  });
                  setTestResult(null);
                }}
              />
            </Form.Item>
          ) : null}
          <Form.Item name="protocol_family" hidden><Input /></Form.Item>
          <Form.Item name="supported_endpoints" hidden><Input /></Form.Item>
          <Form.Item name="name" label="名称" rules={[{ required: true, message: "填写供应商名称" }]}><Input placeholder="例如 豆包方舟" /></Form.Item>
          <Form.Item
            name="base_url"
            label="连接地址"
            extra="填站点地址即可，也可以直接粘贴完整的接口地址，保存时会自动拆出接口前缀。"
            rules={[{ required: true, message: "填写连接地址" }]}
          >
            <Input placeholder="https://ark.cn-beijing.volces.com" onChange={() => setTestResult(null)} />
          </Form.Item>
          <Form.Item
            name="path_prefix"
            label="接口前缀"
            extra="OpenAI 兼容接口通常是 /v1。豆包方舟是 /api/v3，智谱是 /api/paas/v4，千帆是 /v2。留空按 /v1 处理。"
          >
            <Input placeholder="/v1" onChange={() => setTestResult(null)} />
          </Form.Item>
          <Form.Item name="upstream_key" label={editing?.id ? "API Key（留空则保持原值）" : "API Key"} rules={editing?.id ? [] : [{ required: true, message: "填写 API Key" }]}>
            <Input.Password onChange={() => setTestResult(null)} />
          </Form.Item>
          {editing?.id ? (
            <Form.Item name="status" label="状态">
              <Select options={[
                { value: "active", label: "启用" },
                { value: "disabled", label: "停用" },
                { value: "archived", label: "已归档" },
              ]} />
            </Form.Item>
          ) : null}
          <Form.Item label="连通性测试" extra="用上面填写的地址、前缀和密钥请求模型列表，不会保存任何内容。">
            <Space direction="vertical" style={{ width: "100%" }}>
              <Button loading={testing} onClick={runTest} disabled={!keyValue}>
                测试连接
              </Button>
              {!keyValue ? <span className="hint">测试需要先填写 API Key，编辑时留空的密钥不会用于测试。</span> : null}
              {testResult ? (
                <Alert
                  type={testResult.ok ? "success" : (testResult.reachable ? "warning" : "error")}
                  showIcon
                  message={testResult.message}
                  description={
                    <Space size={16} wrap>
                      <span>{testResult.base_url}{testResult.path_prefix}</span>
                      <span>协议 {testResult.protocol_family}</span>
                      <span>{testResult.latency_ms} ms</span>
                      {testResult.status_code ? <span>HTTP {testResult.status_code}</span> : null}
                    </Space>
                  }
                />
              ) : null}
            </Space>
          </Form.Item>
        </Form>
      </Modal>


      <Drawer
        title={listing ? `${listing.name} 的模型列表` : "模型列表"}
        width={drawerWidth}
        open={!!listing}
        onClose={() => setListing(null)}
        extra={listing ? <Button loading={listLoading} onClick={() => fetchModels(listing)}>重试</Button> : null}
      >
        <p className="hint">参考价来自上游模型列表的报价或厂商价格目录，每百万 token 计，只用于估算成本。</p>
        {listErr ? <Alert type="error" showIcon message={listErr} style={{ marginBottom: 12 }} /> : null}
        {unsupported ? (
          <>
            <Alert
              type="info"
              showIcon
              style={{ marginBottom: 12 }}
              message="这家上游没有模型列表接口"
              description="豆包方舟等厂商不提供模型列表，需要在厂商控制台查看模型 ID 或接入点 ID，然后在这里手动添加。添加后到模型页设置售价并启用。"
            />
            <Space.Compact style={{ width: "100%", marginBottom: 12 }}>
              <Input
                placeholder="上游模型名，例如 doubao-seed-1-6-250615 或 ep-20250101xxxxxx"
                value={manualModel}
                onChange={(e) => setManualModel(e.target.value)}
                onPressEnter={addManualModel}
              />
              <Button type="primary" loading={adding} onClick={addManualModel}>添加模型</Button>
            </Space.Compact>
          </>
        ) : null}
        <Table
          size="small"
          rowKey="upstream_model"
          loading={listLoading}
          pagination={false}
          dataSource={models}
          columns={[
            { title: "上游模型名", dataIndex: "upstream_model" },
            { title: "对外 ID", dataIndex: "public_id" },
            { title: "作者", dataIndex: "vendor", render: (v) => v || "—" },
            {
              title: "参考价",
              render: (_, row) => (costSummary(row) ? (
                <span>{costSummary(row)} <span className="hint">{costUnit(row)}</span>{row.price_source === "catalog" ? <Tag style={{ marginLeft: 4 }}>目录</Tag> : null}</span>
              ) : <span className="hint">未收录</span>),
            },
            { title: "是否已添加", dataIndex: "exists", width: 110, render: (v) => (v ? "已存在" : "未添加") },
          ]}
        />
      </Drawer>
    </div>
  );
}
