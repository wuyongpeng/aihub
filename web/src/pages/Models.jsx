import React, { useEffect, useState } from "react";
import { Alert, Button, Form, Input, InputNumber, Modal, Select, Space, Switch, Table, Tag, message } from "antd";
import { api } from "../api";
import { when } from "../format";

export default function Models() {
  const [providers, setProviders] = useState([]);
  const [models, setModels] = useState([]);
  const [err, setErr] = useState("");
  const [prov, setProv] = useState(null);
  const [model, setModel] = useState(null);
  const [prices, setPrices] = useState([]);
  const [priceFor, setPriceFor] = useState(null);
  const [pform] = Form.useForm();
  const [mform] = Form.useForm();
  const [priceForm] = Form.useForm();

  const load = async () => {
    try {
      const [p, m] = await Promise.all([api("/providers"), api("/models")]);
      setProviders(p.items || []);
      setModels(m.items || []);
    } catch (e) {
      setErr(e.message);
    }
  };
  useEffect(() => { load(); }, []);

  const showPrices = async (row) => {
    setPriceFor(row);
    const d = await api(`/models/${row.id}/prices`);
    setPrices(d.items || []);
  };

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1>模型</h1>
          <p>供应商 Key 只显示掩码。模型别名按优先级挂多条上游，价格按生效时间取最新一条。</p>
        </div>
      </div>
      {err ? <Alert type="error" showIcon message={err} style={{ marginBottom: 12 }} /> : null}

      <div className="page-head">
        <h3 style={{ margin: 0 }}>供应商</h3>
        <Button type="primary" onClick={() => {
          const v = { protocol_family: "openai", status: "active", timeout_first_byte_ms: 30000, timeout_idle_ms: 60000, timeout_total_ms: 300000, supports_responses: false };
          setProv(v);
          pform.setFieldsValue(v);
        }}>新建供应商</Button>
      </div>
      <Table
        rowKey="id"
        size="small"
        pagination={false}
        dataSource={providers}
        style={{ marginBottom: 24 }}
        columns={[
          { title: "名称", dataIndex: "name" },
          { title: "协议族", dataIndex: "protocol_family" },
          { title: "Responses", dataIndex: "supports_responses", render: (v) => v ? "支持" : "不支持" },
          { title: "地址", dataIndex: "base_url" },
          { title: "上游密钥", dataIndex: "upstream_key_masked" },
          { title: "状态", dataIndex: "status", render: (v) => <Tag>{v}</Tag> },
          { title: "", render: (_, row) => (
            <Space>
              <Button size="small" onClick={() => { setProv(row); pform.setFieldsValue({ ...row, upstream_key: "" }); }}>编辑</Button>
              <Button size="small" danger onClick={async () => {
                try { await api(`/providers/${row.id}`, { method: "DELETE" }); load(); }
                catch (e) { message.error(e.message); }
              }}>删除</Button>
            </Space>
          ) },
        ]}
      />

      <div className="page-head">
        <h3 style={{ margin: 0 }}>模型别名</h3>
        <Button type="primary" onClick={() => {
          const v = { alias: "", status: "active", client_protocols: ["chat"], routes: [{ provider_id: providers[0]?.id, upstream_model: "", priority: 10, status: "active" }] };
          setModel(v);
          mform.setFieldsValue(v);
        }}>新建别名</Button>
      </div>
      <Table
        rowKey="id"
        size="small"
        pagination={false}
        dataSource={models}
        columns={[
          { title: "别名", dataIndex: "alias" },
          { title: "客户端协议", dataIndex: "client_protocols", render: (v) => (v || []).join(", ") },
          { title: "上游", render: (_, row) => (row.routes || []).map((r) => `${r.priority}:${r.provider_name || r.provider_id}/${r.upstream_model}`).join("  ") },
          { title: "状态", dataIndex: "status", render: (v) => <Tag>{v}</Tag> },
          { title: "", render: (_, row) => (
            <Space>
              <Button size="small" onClick={() => { setModel(row); mform.setFieldsValue(row); }}>编辑</Button>
              <Button size="small" onClick={() => showPrices(row)}>价格</Button>
              <Button size="small" danger onClick={async () => { await api(`/models/${row.id}`, { method: "DELETE" }); load(); }}>删除</Button>
            </Space>
          ) },
        ]}
      />

      <Modal title={prov?.id ? "编辑供应商" : "新建供应商"} open={!!prov} onCancel={() => setProv(null)} onOk={() => pform.submit()} destroyOnClose width={560}>
        <Form form={pform} layout="vertical" onFinish={async (v) => {
          try {
            if (prov.id) await api(`/providers/${prov.id}`, { method: "PUT", body: v });
            else await api("/providers", { method: "POST", body: v });
            setProv(null);
            load();
          } catch (e) { message.error(e.message); }
        }}>
          <Form.Item name="name" label="名称" rules={[{ required: true }]}><Input /></Form.Item>
          <Form.Item name="protocol_family" label="协议族" rules={[{ required: true }]}>
            <Select options={[{ value: "openai", label: "openai" }, { value: "anthropic", label: "anthropic" }]} />
          </Form.Item>
          <Form.Item name="supports_responses" label="支持 Responses" valuePropName="checked"><Switch /></Form.Item>
          <Form.Item name="base_url" label="Base URL" rules={[{ required: true }]}><Input /></Form.Item>
          <Form.Item name="upstream_key" label={prov?.id ? "API Key（留空则保持原值）" : "API Key"} rules={prov?.id ? [] : [{ required: true }]}><Input.Password /></Form.Item>
          <Space>
            <Form.Item name="timeout_first_byte_ms" label="首包超时 ms"><InputNumber min={1} /></Form.Item>
            <Form.Item name="timeout_idle_ms" label="空闲超时 ms"><InputNumber min={1} /></Form.Item>
            <Form.Item name="timeout_total_ms" label="总超时 ms"><InputNumber min={1} /></Form.Item>
          </Space>
          <Form.Item name="status" label="状态"><Input /></Form.Item>
        </Form>
      </Modal>

      <Modal title={model?.id ? "编辑别名" : "新建别名"} open={!!model} onCancel={() => setModel(null)} onOk={() => mform.submit()} destroyOnClose width={680}>
        <Form form={mform} layout="vertical" onFinish={async (v) => {
          try {
            if (model.id) await api(`/models/${model.id}`, { method: "PUT", body: v });
            else await api("/models", { method: "POST", body: v });
            setModel(null);
            load();
          } catch (e) { message.error(e.message); }
        }}>
          <Form.Item name="alias" label="别名" rules={[{ required: true }]}><Input /></Form.Item>
          <Form.Item name="client_protocols" label="客户端协议" rules={[{ required: true }]}>
            <Select mode="multiple" options={["chat", "responses", "messages"].map((v) => ({ value: v, label: v }))} />
          </Form.Item>
          <Form.Item name="status" label="状态"><Input /></Form.Item>
          <Form.List name="routes">
            {(fields, { add, remove }) => (
              <div>
                {fields.map((field) => (
                  <Space key={field.key} align="baseline" style={{ display: "flex", marginBottom: 8 }}>
                    <Form.Item name={[field.name, "provider_id"]} rules={[{ required: true }]}>
                      <Select style={{ width: 180 }} placeholder="供应商" options={providers.map((p) => ({ value: p.id, label: p.name }))} />
                    </Form.Item>
                    <Form.Item name={[field.name, "upstream_model"]} rules={[{ required: true }]}><Input placeholder="上游模型" /></Form.Item>
                    <Form.Item name={[field.name, "priority"]}><InputNumber placeholder="优先级" /></Form.Item>
                    <Button onClick={() => remove(field.name)}>移除</Button>
                  </Space>
                ))}
                <Button onClick={() => add({ priority: 100, status: "active" })}>添加上游</Button>
              </div>
            )}
          </Form.List>
        </Form>
      </Modal>

      <Modal title={priceFor ? `${priceFor.alias} 的价格` : "价格"} open={!!priceFor} onCancel={() => setPriceFor(null)} footer={null} destroyOnClose>
        <Form form={priceForm} layout="inline" style={{ marginBottom: 12 }} onFinish={async (v) => {
          try {
            await api(`/models/${priceFor.id}/prices`, {
              method: "POST",
              body: { input_price: v.input_price, output_price: v.output_price, effective_at: new Date(v.effective_at).toISOString() },
            });
            showPrices(priceFor);
            priceForm.resetFields();
          } catch (e) { message.error(e.message); }
        }}>
          <Form.Item name="input_price" rules={[{ required: true }]}><InputNumber placeholder="输入价 / 百万" step={0.01} /></Form.Item>
          <Form.Item name="output_price" rules={[{ required: true }]}><InputNumber placeholder="输出价 / 百万" step={0.01} /></Form.Item>
          <Form.Item name="effective_at" rules={[{ required: true }]}><Input type="datetime-local" /></Form.Item>
          <Button htmlType="submit" type="primary">添加</Button>
        </Form>
        <Table size="small" rowKey="id" pagination={false} dataSource={prices} columns={[
          { title: "输入价", dataIndex: "input_price" },
          { title: "输出价", dataIndex: "output_price" },
          { title: "生效时间", dataIndex: "effective_at", render: when },
        ]} />
      </Modal>
    </div>
  );
}
