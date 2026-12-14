package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"aihub/internal/cryptox"
	"aihub/internal/usage"
)

// 正文加密落库，读取时解密并脱敏；流式响应拼回文本。按请求能查到用量和延迟分位数。
func TestPayloadRoundTripAndLatencyStats(t *testing.T) {
	ctx := context.Background()
	box, err := cryptox.New("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	pg, err := NewPG(ctx, "postgres://aigw:aigw@127.0.0.1:5432/aigw?sslmode=disable", box)
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(pg.Close)
	if err := pg.Ping(ctx); err != nil {
		t.Skip(err)
	}
	if err := pg.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	in, out := int64(12), int64(9)
	rec := usage.Record{
		RequestID: "zz-payload-" + now.Format("150405.000000000"), Protocol: "chat", Status: "success", ErrorCode: "",
		CreatedAt: now, ModelAlias: "zz-payload-model", Provider: "mock", UpstreamModel: "m",
		IsStream: true, InputTokens: &in, OutputTokens: &out, TotalTokens: &in,
		GatewayTTFTMs: &in, TotalDurationMs: 120,
		Trace: &usage.TraceDoc{RequestID: "zz-payload-" + now.Format("150405.000000000"), Status: "success", CreatedAt: now},
		Payload: &usage.Payload{
			Request:             []byte(`{"model":"x","messages":[{"role":"user","content":"我的手机 13812345678"}]}`),
			Response:            []byte("data: {\"choices\":[{\"delta\":{\"content\":\"答\"}}]}\n\ndata: [DONE]\n\n"),
			ResponseContentType: "text/event-stream",
		},
	}
	rec.Trace.RequestID = rec.RequestID
	if err := pg.InsertUsage(ctx, []usage.Record{rec}); err != nil {
		t.Fatal(err)
	}
	if err := pg.InsertTraces(ctx, []usage.Record{rec}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pg.pool.Exec(ctx, "DELETE FROM request_payloads WHERE request_id=$1", rec.RequestID)
		_, _ = pg.pool.Exec(ctx, "DELETE FROM request_traces WHERE request_id=$1", rec.RequestID)
		_, _ = pg.pool.Exec(ctx, "DELETE FROM usage_records WHERE request_id=$1", rec.RequestID)
	})

	got, err := pg.GetPayload(ctx, rec.RequestID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Request, "我的手机") || strings.Contains(got.Request, "13812345678") {
		t.Fatalf("request not redacted: %q", got.Request)
	}
	if got.Response != "答" {
		t.Fatalf("response %q", got.Response)
	}

	u, err := pg.UsageByRequest(ctx, rec.RequestID)
	if got, ok := u["input_tokens"].(*int64); err != nil || !ok || *got != in {
		t.Fatalf("usage %v %v", u, err)
	}
	rows, err := pg.LatencyStats(ctx, now.Add(-time.Minute), now.Add(time.Minute), 0)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, row := range rows {
		if row["model"] == "zz-payload-model" && row["requests"] == int64(1) {
			found = true
		}
	}
	if !found {
		t.Fatalf("latency stats %+v", rows)
	}
}
