package proxy

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPassthroughBytes(t *testing.T) {
	payload := []byte("data: {\"choices\":[{\"delta\":{\"content\":\"ab\"}}]}\n\ndata: [DONE]\n\n")
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		f := w.(http.Flusher)
		for i := 0; i < len(payload); i++ {
			_, _ = w.Write(payload[i : i+1])
			f.Flush()
		}
	}))
	defer up.Close()
	rec := httptest.NewRecorder()
	out := New(nil, nil, time.Hour).Serve(chatInput(t, up.URL, rec, `{"model":"alias","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	if out.ErrorCode != "" {
		t.Fatal(out.ErrorCode, out.ErrorMessage)
	}
	if !bytes.Equal(rec.Body.Bytes(), payload) {
		t.Fatalf("got %q\nwant %q", rec.Body.Bytes(), payload)
	}
	if !out.HasUpstreamTTFT || !out.HasGatewayTTFT || !out.HasFirstContent {
		t.Fatalf("%+v", out)
	}
	if out.InputTokens != nil {
		t.Fatal("usage should be unknown without the extra chunk")
	}
}

func TestStripInjectedUsage(t *testing.T) {
	content := "data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"}}]}\n\ndata: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n"
	usage := "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":4,\"completion_tokens\":2,\"total_tokens\":6}}\n\n"
	done := "data: [DONE]\n\n"
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(b), `"include_usage":true`) || !strings.Contains(string(b), `"model":"gpt-up"`) {
			t.Errorf("upstream body %s", b)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(content + usage + done))
	}))
	defer up.Close()
	rec := httptest.NewRecorder()
	out := New(nil, nil, time.Hour).Serve(chatInput(t, up.URL, rec, `{"model":"alias","stream":true}`))
	if out.ErrorCode != "" {
		t.Fatal(out.ErrorCode, out.ErrorMessage)
	}
	if string(rec.Body.Bytes()) != content+done {
		t.Fatalf("body %q", rec.Body.Bytes())
	}
	if out.InputTokens == nil || *out.InputTokens != 4 || out.OutputTokens == nil || *out.OutputTokens != 2 {
		t.Fatalf("usage %+v", out)
	}
}

func TestKeepUsageWhenClientAsked(t *testing.T) {
	usage := "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1,\"total_tokens\":2}}\n\n"
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if strings.Count(string(b), "include_usage") != 1 {
			t.Errorf("body %s", b)
		}
		w.WriteHeader(200)
		_, _ = w.Write([]byte(usage))
	}))
	defer up.Close()
	rec := httptest.NewRecorder()
	body := `{"model":"alias","stream":true,"stream_options":{"include_usage":true}}`
	out := New(nil, nil, time.Hour).Serve(chatInput(t, up.URL, rec, body))
	if out.ErrorCode != "" {
		t.Fatal(out.ErrorCode, out.ErrorMessage)
	}
	if string(rec.Body.Bytes()) != usage {
		t.Fatalf("stripped client usage: %q", rec.Body.Bytes())
	}
}

func TestThreeTimeouts(t *testing.T) {
	t.Run("first-byte", func(t *testing.T) {
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(300 * time.Millisecond)
			w.WriteHeader(200)
		}))
		defer up.Close()
		rec := httptest.NewRecorder()
		in := chatInput(t, up.URL, rec, `{"model":"alias","stream":true}`)
		in.Routes[0].FirstByteTimeout = 40 * time.Millisecond
		in.Routes[0].IdleTimeout = time.Second
		in.Routes[0].TotalTimeout = time.Second
		out := New(nil, nil, time.Hour).Serve(in)
		if out.ErrorCode != "upstream_timeout_first_byte" || out.Written {
			t.Fatalf("%+v", out)
		}
		if !strings.Contains(rec.Body.String(), "upstream_timeout_first_byte") {
			t.Fatal(rec.Body.String())
		}
	})
	t.Run("idle", func(t *testing.T) {
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(200)
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"x\"}}]}\n\n"))
			w.(http.Flusher).Flush()
			time.Sleep(300 * time.Millisecond)
		}))
		defer up.Close()
		rec := httptest.NewRecorder()
		in := chatInput(t, up.URL, rec, `{"model":"alias","stream":true}`)
		in.Routes[0].FirstByteTimeout = time.Second
		in.Routes[0].IdleTimeout = 40 * time.Millisecond
		in.Routes[0].TotalTimeout = time.Second
		out := New(nil, nil, time.Hour).Serve(in)
		if out.ErrorCode != "upstream_timeout_idle" || !out.Written {
			t.Fatalf("%+v body %s", out, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "upstream_timeout_idle") {
			t.Fatal(rec.Body.String())
		}
	})
	t.Run("total", func(t *testing.T) {
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(200)
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"x\"}}]}\n\n"))
			w.(http.Flusher).Flush()
			time.Sleep(300 * time.Millisecond)
		}))
		defer up.Close()
		rec := httptest.NewRecorder()
		in := chatInput(t, up.URL, rec, `{"model":"alias","stream":true}`)
		in.Routes[0].FirstByteTimeout = time.Second
		in.Routes[0].IdleTimeout = time.Second
		in.Routes[0].TotalTimeout = 40 * time.Millisecond
		out := New(nil, nil, time.Hour).Serve(in)
		if out.ErrorCode != "upstream_timeout_total" {
			t.Fatalf("%+v", out)
		}
	})
}

func TestFailoverBeforeFirstByte(t *testing.T) {
	var second atomic.Int32
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", 500)
	}))
	defer bad.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		second.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Request-Id", "up-9")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":2,"completion_tokens":1,"total_tokens":3}}`))
	}))
	defer good.Close()
	rec := httptest.NewRecorder()
	in := chatInput(t, bad.URL, rec, `{"model":"alias","stream":false}`)
	in.Routes = append(in.Routes, in.Routes[0])
	in.Routes[1].BaseURL = good.URL
	in.Routes[1].ProviderID = 2
	in.Routes[1].ProviderName = "backup"
	var attempts []AttemptTrace
	in.OnAttempt = func(item AttemptTrace) { attempts = append(attempts, item) }
	out := New(nil, nil, time.Hour).Serve(in)
	if out.ErrorCode != "" || second.Load() != 1 || out.RetryCount != 1 || out.Provider != "backup" {
		t.Fatalf("%+v second=%d body=%s", out, second.Load(), rec.Body.String())
	}
	if out.UpstreamRequestID != "up-9" || out.InputTokens == nil || *out.InputTokens != 2 {
		t.Fatalf("%+v", out)
	}
	if !strings.Contains(rec.Body.String(), `"content":"ok"`) {
		t.Fatal(rec.Body.String())
	}
	if len(attempts) != 2 || attempts[0].ErrorCode == "" || attempts[0].SwitchedTo != "backup" || attempts[1].Provider != "backup" || attempts[1].ErrorCode != "" {
		t.Fatalf("attempts %+v", attempts)
	}
}

func TestNoFailoverAfterWrite(t *testing.T) {
	var second atomic.Int32
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Fatal("no hijack")
		}
		conn, buf, err := hj.Hijack()
		if err != nil {
			t.Fatal(err)
		}
		_, _ = buf.WriteString("HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\n\r\n")
		_, _ = buf.WriteString("data: {\"choices\":[{\"delta\":{\"content\":\"x\"}}]}\n\n")
		_ = buf.Flush()
		if tc, ok := conn.(*net.TCPConn); ok {
			_ = tc.SetLinger(0)
		}
		_ = conn.Close()
	}))
	defer bad.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		second.Add(1)
		w.WriteHeader(200)
	}))
	defer good.Close()
	rec := httptest.NewRecorder()
	in := chatInput(t, bad.URL, rec, `{"model":"alias","stream":true}`)
	in.Routes = append(in.Routes, in.Routes[0])
	in.Routes[1].BaseURL = good.URL
	in.Routes[1].ProviderName = "backup"
	out := New(nil, nil, time.Hour).Serve(in)
	if second.Load() != 0 {
		t.Fatal("failover after first byte")
	}
	if out.ErrorCode != "upstream_error" || !out.Written {
		t.Fatalf("%+v body %s", out, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "upstream_error") || !strings.Contains(rec.Body.String(), `"content":"x"`) {
		t.Fatal(rec.Body.String())
	}
}

func TestClientDisconnectCancelsUpstream(t *testing.T) {
	entered := make(chan struct{})
	canceled := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"x\"}}]}\n\n"))
		w.(http.Flusher).Flush()
		close(entered)
		<-r.Context().Done()
		close(canceled)
	}))
	defer up.Close()
	ctx, cancel := context.WithCancel(context.Background())
	rec := httptest.NewRecorder()
	in := chatInput(t, up.URL, rec, `{"model":"alias","stream":true}`)
	in.Context = ctx
	done := make(chan Output, 1)
	go func() {
		done <- New(nil, nil, time.Hour).Serve(in)
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("upstream not entered")
	}
	cancel()
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("upstream not canceled")
	}
	out := <-done
	if !out.ClientDisconnected || out.ErrorCode != "client_disconnected" {
		t.Fatalf("%+v", out)
	}
}

func TestAnthropicUsageAndVersion(t *testing.T) {
	stream := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":5,\"output_tokens\":1}}}\n\n" +
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"hi\"}}\n\n" +
		"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"max_tokens\"},\"usage\":{\"output_tokens\":9}}\n\n"
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Errorf("path %s", r.URL.Path)
		}
		if r.Header.Get("x-api-key") != "ant-key" || r.Header.Get("anthropic-version") != "2023-06-01" {
			t.Errorf("headers %v", r.Header)
		}
		if r.Header.Get("X-Request-Id") != "req-ant" {
			t.Errorf("request id %s", r.Header.Get("X-Request-Id"))
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(stream))
	}))
	defer up.Close()
	rec := httptest.NewRecorder()
	in := Input{
		Context:    context.Background(),
		Response:   rec,
		Protocol:   "messages",
		Body:       []byte(`{"model":"alias","stream":true,"messages":[{"role":"user","content":"hi"}]}`),
		ModelAlias: "alias",
		RequestID:  "req-ant",
		Header:     http.Header{"Anthropic-Version": []string{"2023-06-01"}},
		Routes: []Route{{
			ProviderID: 1, ProviderName: "anth", ProtocolFamily: "anthropic",
			BaseURL: up.URL, UpstreamKey: "ant-key", UpstreamModel: "claude",
			FirstByteTimeout: time.Second, IdleTimeout: time.Second, TotalTimeout: 2 * time.Second,
		}},
		Started:   time.Now(),
		Keepalive: time.Hour,
	}
	out := New(nil, nil, time.Hour).Serve(in)
	if out.ErrorCode != "" {
		t.Fatal(out.ErrorCode, out.ErrorMessage, rec.Body.String())
	}
	if string(rec.Body.Bytes()) != stream {
		t.Fatalf("rewritten\n%s", rec.Body.String())
	}
	if out.InputTokens == nil || *out.InputTokens != 5 || out.OutputTokens == nil || *out.OutputTokens != 9 {
		t.Fatalf("%+v", out)
	}
	if out.FinishReason != "length" || !out.HasFirstContent {
		t.Fatalf("%+v", out)
	}
}

func TestResponsesUsage(t *testing.T) {
	stream := "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"yo\"}\n\n" +
		"event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":3,\"output_tokens\":1,\"total_tokens\":4}}}\n\n"
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" {
			t.Errorf("path %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(stream))
	}))
	defer up.Close()
	rec := httptest.NewRecorder()
	in := Input{
		Context: context.Background(), Response: rec, Protocol: "responses",
		Body: []byte(`{"model":"alias","stream":true,"input":"hi"}`), ModelAlias: "alias", RequestID: "r",
		Routes: []Route{{
			ProviderID: 1, ProviderName: "oa", ProtocolFamily: "openai", SupportsResponses: true,
			BaseURL: up.URL, UpstreamKey: "k", UpstreamModel: "gpt",
			FirstByteTimeout: time.Second, IdleTimeout: time.Second, TotalTimeout: time.Second,
		}},
		Started: time.Now(), Keepalive: time.Hour,
	}
	out := New(nil, nil, time.Hour).Serve(in)
	if out.ErrorCode != "" || out.InputTokens == nil || *out.InputTokens != 3 || !out.HasFirstContent {
		t.Fatalf("%+v %s", out, rec.Body.String())
	}
}

func TestResponsesToChatConversion(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("path %s", r.URL.Path)
		}
		b, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(b), `"content":"hello"`) {
			t.Errorf("body %s", b)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"pong"},"finish_reason":"stop"}],"usage":{"prompt_tokens":2,"completion_tokens":1,"total_tokens":3}}`))
	}))
	defer up.Close()
	rec := httptest.NewRecorder()
	in := Input{
		Context: context.Background(), Response: rec, Protocol: "responses",
		Body: []byte(`{"model":"alias","input":"hello"}`), ModelAlias: "alias", RequestID: "conv",
		Routes: []Route{{
			ProviderID: 1, ProviderName: "oa", ProtocolFamily: "openai", SupportsResponses: false,
			BaseURL: up.URL, UpstreamKey: "k", UpstreamModel: "gpt",
			FirstByteTimeout: time.Second, IdleTimeout: time.Second, TotalTimeout: time.Second,
		}},
		Started: time.Now(), Keepalive: time.Hour,
	}
	out := New(nil, nil, time.Hour).Serve(in)
	if out.ErrorCode != "" {
		t.Fatal(out.ErrorCode, out.ErrorMessage)
	}
	if !strings.Contains(rec.Body.String(), `"output_text"`) || !strings.Contains(rec.Body.String(), "pong") {
		t.Fatal(rec.Body.String())
	}
	if out.InputTokens == nil || *out.InputTokens != 2 {
		t.Fatalf("%+v", out)
	}
}

func TestConversionUnsupported(t *testing.T) {
	rec := httptest.NewRecorder()
	in := Input{
		Context: context.Background(), Response: rec, Protocol: "responses",
		Body: []byte(`{"model":"alias","input":"hello","tools":[{"type":"function"}]}`), ModelAlias: "alias", RequestID: "x",
		Routes: []Route{{
			ProviderID: 1, ProviderName: "oa", ProtocolFamily: "openai",
			BaseURL: "http://127.0.0.1:1", UpstreamKey: "k", UpstreamModel: "gpt",
			FirstByteTimeout: time.Second, IdleTimeout: time.Second, TotalTimeout: time.Second,
		}},
		Started: time.Now(),
	}
	out := New(nil, nil, time.Hour).Serve(in)
	if out.ErrorCode != "protocol_conversion_unsupported" || rec.Code != 400 {
		t.Fatalf("%+v %d %s", out, rec.Code, rec.Body.String())
	}
}

func TestProtocolNotSupported(t *testing.T) {
	rec := httptest.NewRecorder()
	in := Input{
		Context: context.Background(), Response: rec, Protocol: "messages",
		Body: []byte(`{"model":"alias","messages":[]}`), ModelAlias: "alias", RequestID: "x",
		Routes: []Route{{
			ProviderID: 1, ProviderName: "oa", ProtocolFamily: "openai", SupportsResponses: true,
			BaseURL: "http://127.0.0.1:1", UpstreamModel: "gpt",
			FirstByteTimeout: time.Second, IdleTimeout: time.Second, TotalTimeout: time.Second,
		}},
	}
	out := New(nil, nil, time.Hour).Serve(in)
	if out.ErrorCode != "protocol_not_supported_for_model" {
		t.Fatal(out.ErrorCode, rec.Body.String())
	}
}

func TestKeepalive(t *testing.T) {
	release := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"z\"}}]}\n\n"))
		w.(http.Flusher).Flush()
		<-release
	}))
	defer up.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pr, pw := io.Pipe()
	w := &pipeResponse{pw: pw, h: http.Header{}}
	in := chatInput(t, up.URL, w, `{"model":"alias","stream":true}`)
	in.Context = ctx
	in.Keepalive = 30 * time.Millisecond
	in.Routes[0].IdleTimeout = time.Second
	in.Routes[0].TotalTimeout = time.Second
	go func() {
		_ = New(nil, nil, 30*time.Millisecond).Serve(in)
		_ = pw.Close()
	}()
	chunks := make(chan []byte, 16)
	go func() {
		tmp := make([]byte, 128)
		for {
			n, err := pr.Read(tmp)
			if n > 0 {
				b := make([]byte, n)
				copy(b, tmp[:n])
				chunks <- b
			}
			if err != nil {
				return
			}
		}
	}()
	var buf []byte
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for !strings.Contains(string(buf), ": keepalive") {
		select {
		case b := <-chunks:
			buf = append(buf, b...)
		case <-timer.C:
			close(release)
			t.Fatalf("no keepalive, buf %q", buf)
		}
	}
	close(release)
	cancel()
}

type pipeResponse struct {
	pw      *io.PipeWriter
	h       http.Header
	code    int
	written bool
}

func (p *pipeResponse) Header() http.Header { return p.h }
func (p *pipeResponse) WriteHeader(c int) {
	p.code = c
	p.written = true
}
func (p *pipeResponse) Write(b []byte) (int, error) {
	p.written = true
	return p.pw.Write(b)
}
func (p *pipeResponse) Flush() {}

func chatInput(t *testing.T, base string, w http.ResponseWriter, body string) Input {
	t.Helper()
	return Input{
		Context:    context.Background(),
		Response:   w,
		Protocol:   "chat",
		Body:       []byte(body),
		ModelAlias: "alias",
		RequestID:  "req-1",
		Routes: []Route{{
			ProviderID: 1, ProviderName: "primary", ProtocolFamily: "openai",
			BaseURL: base, UpstreamKey: "k", UpstreamModel: "gpt-up",
			FirstByteTimeout: time.Second, IdleTimeout: time.Second, TotalTimeout: 2 * time.Second,
		}},
		Started:   time.Now(),
		Keepalive: time.Hour,
	}
}

func TestStreamRejectsNonSSEBodyAndFailsOver(t *testing.T) {
	sse := "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n"
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(200)
		_, _ = w.Write([]byte("{\"error\":{\"message\":\"boom\"}}"))
	}))
	t.Cleanup(bad.Close)
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(sse))
	}))
	t.Cleanup(good.Close)

	rec := httptest.NewRecorder()
	in := chatInput(t, bad.URL, rec, `{"model":"alias","stream":true}`)
	in.Routes = append(in.Routes, in.Routes[0])
	in.Routes[1].BaseURL = good.URL
	in.Routes[1].ProviderID = 2
	in.Routes[1].ProviderName = "backup"
	out := New(nil, nil, time.Hour).Serve(in)
	if out.ErrorCode != "" || out.Provider != "backup" || out.RetryCount != 1 || rec.Body.String() != sse {
		t.Fatalf("failover: %+v body %q", out, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	out = New(nil, nil, time.Hour).Serve(chatInput(t, bad.URL, rec, `{"model":"alias","stream":true}`))
	if out.ErrorCode != "upstream_error" || rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "upstream_error") {
		t.Fatalf("single route: %+v code %d body %s", out, rec.Code, rec.Body.String())
	}
	if strings.HasPrefix(rec.Body.String(), "data:") || strings.HasPrefix(rec.Body.String(), "{\"error\":{\"message\":\"boom\"}}") {
		t.Fatalf("json error body leaked as a stream: %q", rec.Body.String())
	}
}

func TestJoinURLUsesProviderPrefix(t *testing.T) {
	cases := []struct{ base, prefix, path, want string }{
		{"https://ark.cn-beijing.volces.com", "/api/v3", "/chat/completions", "https://ark.cn-beijing.volces.com/api/v3/chat/completions"},
		{"https://ark.cn-beijing.volces.com/api/v3", "/api/v3", "/chat/completions", "https://ark.cn-beijing.volces.com/api/v3/chat/completions"},
		{"https://api.example.com/", "", "/chat/completions", "https://api.example.com/v1/chat/completions"},
		{"https://api.example.com", "v2", "/models", "https://api.example.com/v2/models"},
	}
	for _, c := range cases {
		if got := JoinURL(c.base, c.prefix, c.path); got != c.want {
			t.Fatalf("%q + %q + %q = %q, want %q", c.base, c.prefix, c.path, got, c.want)
		}
	}
}

func TestStreamFollowsProviderPrefix(t *testing.T) {
	var hit string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit = r.URL.Path
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n"))
	}))
	t.Cleanup(up.Close)
	rec := httptest.NewRecorder()
	in := chatInput(t, up.URL, rec, `{"model":"alias","stream":true}`)
	in.Routes[0].PathPrefix = "/api/v3"
	out := New(nil, nil, time.Hour).Serve(in)
	if out.ErrorCode != "" || hit != "/api/v3/chat/completions" {
		t.Fatalf("hit %q out %+v", hit, out)
	}
}
