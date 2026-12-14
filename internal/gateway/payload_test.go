package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
)

// 打开正文采集后，记录里带有客户端的请求正文和流式响应拼回的文本，转发内容不变。
func TestPayloadCapture(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"你\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"好\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	t.Cleanup(up.Close)

	run := func(mode string) (*sink, string) {
		mem := seed(up.URL, 100, 2)
		sk := &sink{}
		gw := New(mem, nil, nil, sk, pinger{}, nil, time.Hour, 0, 1<<20, false)
		gw.SetPayloadCapture(mode, 1024)
		gw.SetBodyReadTimeout(time.Second)
		r := chi.NewRouter()
		gw.Routes(r)
		ts := httptest.NewServer(r)
		t.Cleanup(ts.Close)
		res := post(t, ts.URL+"/v1/chat/completions", "sk-test", `{"model":"eva-chat","stream":true,"messages":[{"role":"user","content":"hi sk-abcdef123456"}]}`, nil)
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		time.Sleep(30 * time.Millisecond)
		return sk, string(body)
	}

	sk, body := run("all")
	if !strings.Contains(body, "[DONE]") {
		t.Fatalf("client body changed: %q", body)
	}
	rec := sk.last()
	if rec.Payload == nil {
		t.Fatal("payload not captured")
	}
	if !strings.Contains(string(rec.Payload.Request), "hi sk-abcdef123456") {
		t.Fatalf("request %q", rec.Payload.Request)
	}
	// 网关只复制 SSE 原始帧，拼回文本在写入存储时完成。
	if got := string(rec.Payload.Response); !strings.Contains(got, "你") || !strings.Contains(got, "好") || rec.Payload.ResponseContentType != "text/event-stream" {
		t.Fatalf("raw response %q %q", got, rec.Payload.ResponseContentType)
	}

	sk, _ = run("off")
	if rec := sk.last(); rec.Payload != nil {
		t.Fatal("payload captured while off")
	}
}
