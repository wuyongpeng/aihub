package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"aihub/internal/auth"
	"aihub/internal/breaker"
	"aihub/internal/ratelimit"
	"aihub/internal/store"
	"aihub/internal/usage"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/redis/go-redis/v9"
)

type sink struct {
	mu   sync.Mutex
	rows []usage.Record
}

func (s *sink) Enqueue(r usage.Record) {
	s.mu.Lock()
	s.rows = append(s.rows, r)
	s.mu.Unlock()
}

func (s *sink) last() usage.Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rows[len(s.rows)-1]
}

type pinger struct{ err error }

func (p pinger) Ping(context.Context) error { return p.err }

func TestGatewayAuthErrorShapeAndRequestID(t *testing.T) {
	ts, _, _ := boot(t, func(w http.ResponseWriter, r *http.Request) {}, 100, 5)
	res := post(t, ts.URL+"/v1/chat/completions", "", `{"model":"eva-chat"}`, map[string]string{"X-Request-Id": "client-rid"})
	if res.StatusCode != 401 || res.Header.Get("X-Request-Id") != "client-rid" || res.Header.Get("X-Trace-Url") != "/trace/client-rid" {
		t.Fatal(res.StatusCode, res.Header.Get("X-Request-Id"), res.Header.Get("X-Trace-Url"))
	}
	var body struct {
		Error struct {
			Code, RequestID string `json:"code"`
		} `json:"error"`
	}
	// proper decode
	var full struct {
		Error struct {
			Code      string `json:"code"`
			RequestID string `json:"request_id"`
		} `json:"error"`
	}
	_ = json.NewDecoder(res.Body).Decode(&full)
	if full.Error.Code != "invalid_api_key" || full.Error.RequestID != "client-rid" {
		t.Fatalf("%+v", full)
	}
	_ = body

	res = post(t, ts.URL+"/v1/messages", "", `{"model":"eva-chat"}`, nil)
	var anth struct {
		Type  string `json:"type"`
		Error struct {
			Type string `json:"type"`
		} `json:"error"`
		RequestID string `json:"request_id"`
	}
	_ = json.NewDecoder(res.Body).Decode(&anth)
	if res.StatusCode != 401 || anth.Type != "error" || anth.Error.Type != "invalid_api_key" || anth.RequestID == "" {
		t.Fatalf("%d %+v", res.StatusCode, anth)
	}
}

func TestGatewaySuccessRecordsUsage(t *testing.T) {
	ts, sk, _ := boot(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Request-Id") != "rid-ok" {
			t.Errorf("request id %s", r.Header.Get("X-Request-Id"))
		}
		if r.Header.Get("X-End-User-Id") != "" {
			t.Errorf("end user leaked")
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":4,"total_tokens":14}}`))
	}, 100, 5)
	res := post(t, ts.URL+"/v1/chat/completions", "sk-test", `{"model":"eva-chat","messages":[{"role":"user","content":"hi"}]}`, map[string]string{
		"X-Request-Id":  "rid-ok",
		"X-End-User-Id": "u1",
		"X-Session-Id":  "s1",
	})
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 || !strings.Contains(string(b), "hi") {
		t.Fatalf("%d %s", res.StatusCode, b)
	}
	rec := sk.last()
	if rec.Status != "success" || rec.RequestID != "rid-ok" || rec.SessionID != "s1" || rec.EndUserID == nil {
		t.Fatalf("%+v", rec)
	}
	if rec.InputTokens == nil || *rec.InputTokens != 10 || rec.Cost == nil || *rec.Cost == 0 {
		t.Fatalf("usage/cost %+v", rec)
	}
	if rec.Trace == nil || len(rec.Trace.Attempts) != 1 || rec.Trace.Attempts[0].Provider != "mock" {
		t.Fatalf("trace %+v", rec.Trace)
	}
	// 10 * 2 + 4 * 8 = 52 per million
	want := (10*2 + 4*8) / 1_000_000.0
	if *rec.Cost != want {
		t.Fatalf("cost %v want %v", *rec.Cost, want)
	}
}

func TestModelProtocolMismatch(t *testing.T) {
	ts, _, _ := boot(t, func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("upstream should not be called")
	}, 100, 5)
	res := post(t, ts.URL+"/v1/messages", "sk-test", `{"model":"eva-chat","messages":[]}`, nil)
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != 400 || !strings.Contains(string(b), "protocol_not_supported_for_model") || !strings.Contains(string(b), "chat") {
		t.Fatalf("%d %s", res.StatusCode, b)
	}
}

func TestRateLimitAndReleaseAfterUpstreamError(t *testing.T) {
	var calls int
	ts, _, lim := boot(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		http.Error(w, "bad", 500)
	}, 1, 2)
	res := post(t, ts.URL+"/v1/chat/completions", "sk-test", `{"model":"eva-chat"}`, nil)
	if res.StatusCode != 502 {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("status %d %s", res.StatusCode, b)
	}
	res = post(t, ts.URL+"/v1/chat/completions", "sk-test", `{"model":"eva-chat"}`, nil)
	if res.StatusCode != 429 {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("want 429 got %d %s", res.StatusCode, b)
	}
	n, err := lim.Conc(context.Background(), 1)
	if err != nil || n != 0 {
		t.Fatalf("concurrency leaked: %d %v", n, err)
	}
}

func TestConcurrencyHoldAndRedisDown(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan struct{})
	upstreamDone := make(chan struct{})
	ts, _, lim := boot(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"x\"}}]}\n\n"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		close(entered)
		<-r.Context().Done()
		close(upstreamDone)
	}, 100, 1)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/v1/chat/completions", strings.NewReader(`{"model":"eva-chat","stream":true}`))
		req.Header.Set("Authorization", "Bearer sk-test")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return
		}
		_, _ = io.Copy(io.Discard, res.Body)
		res.Body.Close()
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("not entered")
	}
	res := post(t, ts.URL+"/v1/chat/completions", "sk-test", `{"model":"eva-chat"}`, nil)
	if res.StatusCode != 429 {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("concurrency %d %s", res.StatusCode, b)
	}
	cancel()
	select {
	case <-upstreamDone:
	case <-time.After(2 * time.Second):
		t.Fatal("upstream not canceled after client disconnect")
	}
	deadline := time.Now().Add(2 * time.Second)
	var n int64
	for time.Now().Before(deadline) {
		ctx, ccancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		n, _ = lim.Conc(ctx, 1)
		ccancel()
		if n == 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if n != 0 {
		t.Fatal("not released", n)
	}
	close(release)
}

func TestRedisDegrade(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer up.Close()
	mem := seed(up.URL, 1, 1)
	lim := ratelimit.New(rdb, "aigw:", time.Minute, time.Minute, time.Minute, nil)
	br := breaker.New(rdb, "aigw:", 5, time.Minute, time.Hour, nil)
	sk := &sink{}
	gw := New(mem, lim, br, sk, pinger{}, nil, time.Hour, 0, 1<<20, false)
	r := chi.NewRouter()
	gw.Routes(r)
	ts := httptest.NewServer(r)
	defer ts.Close()
	mr.Close()
	res := post(t, ts.URL+"/v1/chat/completions", "sk-test", `{"model":"eva-chat"}`, nil)
	if res.StatusCode != 200 {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("degraded request failed: %d %s", res.StatusCode, b)
	}
}

func TestCircuitOpen(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	var hits int
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		http.Error(w, "x", 500)
	}))
	defer up.Close()
	mem := seed(up.URL, 100, 5)
	lim := ratelimit.New(rdb, "aigw:", time.Minute, time.Minute, time.Minute, nil)
	br := breaker.New(rdb, "aigw:", 1, time.Hour, time.Hour, nil)
	gw := New(mem, lim, br, &sink{}, pinger{}, nil, time.Hour, 0, 1<<20, false)
	rt := chi.NewRouter()
	gw.Routes(rt)
	ts := httptest.NewServer(rt)
	defer ts.Close()
	res := post(t, ts.URL+"/v1/chat/completions", "sk-test", `{"model":"eva-chat"}`, nil)
	if res.StatusCode != 502 {
		t.Fatal(res.StatusCode)
	}
	res = post(t, ts.URL+"/v1/chat/completions", "sk-test", `{"model":"eva-chat"}`, nil)
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != 503 || !strings.Contains(string(b), "provider_circuit_open") {
		t.Fatalf("%d %s hits %d", res.StatusCode, b, hits)
	}
	if hits != 1 {
		t.Fatal(hits)
	}
}

func TestHealthz(t *testing.T) {
	mem := store.NewMem()
	gw := New(mem, nil, nil, &sink{}, pinger{}, nil, time.Hour, 0, 1024, false)
	r := chi.NewRouter()
	gw.Routes(r)
	ts := httptest.NewServer(r)
	defer ts.Close()
	res, err := http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]string
	_ = json.NewDecoder(res.Body).Decode(&body)
	if res.StatusCode != 200 || body["status"] != "ok" {
		t.Fatalf("%d %+v", res.StatusCode, body)
	}
	gw.redis = pinger{err: context.DeadlineExceeded}
	res, _ = http.Get(ts.URL + "/healthz")
	_ = json.NewDecoder(res.Body).Decode(&body)
	if res.StatusCode != 200 || body["status"] != "degraded" || body["redis"] != "error" {
		t.Fatalf("%d %+v", res.StatusCode, body)
	}
	mem.PingErr = context.DeadlineExceeded
	res, _ = http.Get(ts.URL + "/healthz")
	if res.StatusCode != 503 {
		t.Fatal(res.StatusCode)
	}
}

func boot(t *testing.T, h http.HandlerFunc, rpm, conc int) (*httptest.Server, *sink, *ratelimit.Limiter) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	up := httptest.NewServer(h)
	t.Cleanup(up.Close)
	mem := seed(up.URL, rpm, conc)
	lim := ratelimit.New(rdb, "aigw:", time.Minute, 2*time.Minute, time.Minute, nil)
	br := breaker.New(rdb, "aigw:", 100, time.Minute, time.Hour, nil)
	sk := &sink{}
	gw := New(mem, lim, br, sk, pinger{}, nil, time.Hour, 0, 1<<20, false)
	r := chi.NewRouter()
	gw.Routes(r)
	ts := httptest.NewServer(r)
	t.Cleanup(ts.Close)
	return ts, sk, lim
}

func seed(base string, rpm, conc int) *store.Mem {
	mem := store.NewMem()
	mem.PutAccount(store.Account{
		ID: 1, Username: "user", Status: "active", RPMLimit: rpm, TPMLimit: 100000, Concurrency: conc,
	}, auth.HashKey("sk-test"))
	mem.PutModel(store.ResolvedModel{
		ID: 1, Alias: "eva-chat", Protocols: []string{"chat"},
		Routes: []store.Route{{
			ProviderID: 1, ProviderName: "mock", ProtocolFamily: "openai",
			BaseURL: base, UpstreamKey: "k", UpstreamModel: "gpt",
			FirstByte: time.Second, Idle: time.Second, Total: 3 * time.Second,
		}},
	}, &store.Price{Input: 2, Output: 8})
	return mem
}

func TestExpiredTokenAndAllowlistUseInvalidKeyShape(t *testing.T) {
	mem := seed("http://127.0.0.1:1", 100, 2)
	past := time.Now().Add(-time.Minute)
	mem.SetTokenPolicy(&past, "all", nil)
	ts := serveMem(t, mem)
	res := post(t, ts.URL+"/v1/chat/completions", "sk-test", `{"model":"eva-chat","messages":[]}`, nil)
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != 401 || !strings.Contains(string(body), "invalid_api_key") || strings.Contains(string(body), "eva-chat") {
		t.Fatalf("expired: %d %s", res.StatusCode, body)
	}

	mem = seed("http://127.0.0.1:1", 100, 2)
	mem.SetTokenPolicy(nil, "allowlist", nil)
	ts = serveMem(t, mem)
	res = post(t, ts.URL+"/v1/chat/completions", "sk-test", `{"model":"eva-chat","messages":[]}`, nil)
	defer res.Body.Close()
	body, _ = io.ReadAll(res.Body)
	if res.StatusCode != 401 || !strings.Contains(string(body), "invalid_api_key") || strings.Contains(string(body), "not found") {
		t.Fatalf("allowlist: %d %s", res.StatusCode, body)
	}
}

func TestMissingModelUsesDefaultAndWrongModelDoesNotFallback(t *testing.T) {
	hit := 0
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit++
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	t.Cleanup(up.Close)
	mem := seed(up.URL, 100, 5)
	mem.SetRouting(1, store.RoutingDecision{SortStrategy: "throughput", ModelAlias: "eva-chat", ModelStatus: "active"})
	sk := &sink{}
	gw := New(mem, nil, nil, sk, pinger{}, nil, time.Hour, 0, 1<<20, false)
	r := chi.NewRouter()
	gw.Routes(r)
	ts := httptest.NewServer(r)
	t.Cleanup(ts.Close)

	res := post(t, ts.URL+"/v1/chat/completions", "sk-test", `{"messages":[{"role":"user","content":"hi"}]}`, nil)
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || hit != 1 {
		t.Fatalf("default %d hit %d %s", res.StatusCode, hit, body)
	}
	if sk.last().SortStrategy != "price" || sk.last().ModelAlias != "eva-chat" {
		t.Fatalf("%+v", sk.last())
	}

	res = post(t, ts.URL+"/v1/chat/completions", "sk-test", `{"model":"missing-model"}`, nil)
	body, _ = io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 404 || !strings.Contains(string(body), "model_not_found") || hit != 1 {
		t.Fatalf("fallback %d hit %d %s", res.StatusCode, hit, body)
	}

	mem.SetRouting(1, store.RoutingDecision{ModelAlias: "eva-chat", ModelStatus: "disabled"})
	res = post(t, ts.URL+"/v1/chat/completions", "sk-test", `{}`, nil)
	body, _ = io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 404 || !strings.Contains(string(body), "model_not_found") || hit != 1 {
		t.Fatalf("disabled %d hit %d %s", res.StatusCode, hit, body)
	}
}

func TestConsoleCallUsesGatewayPathWithoutAPIKey(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer k" {
			t.Errorf("upstream auth %s", r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"console"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`))
	}))
	t.Cleanup(up.Close)
	mem := seed(up.URL, 100, 5)
	sk := &sink{}
	gw := New(mem, nil, nil, sk, pinger{}, nil, time.Hour, 0, 1<<20, false)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"eva-chat","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	var got usage.Record
	gw.HandleConsole(rec, req, "chat", &store.Principal{UserID: 1, Name: "user", TokenID: 9, ModelScopeMode: "all"}, &got)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "console") {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if got.Status != "success" || got.Provider != "mock" || got.TokenID == nil || *got.TokenID != 9 || got.Cost == nil {
		t.Fatalf("%+v", got)
	}
	if sk.last().RequestID == "" || sk.last().RequestID != got.RequestID {
		t.Fatalf("usage not recorded: %+v", sk.last())
	}
}

func TestSpendLimitRejectsCall(t *testing.T) {
	mem := seed("http://127.0.0.1:1", 100, 2)
	mem.PutAccount(store.Account{
		ID: 1, Username: "user", Status: "active", RPMLimit: 100, TPMLimit: 100000, Concurrency: 2,
		DailySpend: 0.5, TotalSpend: 1,
	}, auth.HashKey("sk-test"))
	cost := 0.5
	userID := int64(1)
	if err := mem.InsertUsage(context.Background(), []usage.Record{{UserID: &userID, Cost: &cost, CreatedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	ts := serveMem(t, mem)
	res := post(t, ts.URL+"/v1/chat/completions", "sk-test", `{"model":"eva-chat","messages":[{"role":"user","content":"hi"}]}`, nil)
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != 429 || !strings.Contains(string(body), "今日费用额度已用完") {
		t.Fatalf("%d %s", res.StatusCode, body)
	}
}

func serveMem(t *testing.T, mem *store.Mem) *httptest.Server {
	t.Helper()
	gw := New(mem, nil, nil, &sink{}, pinger{}, nil, time.Hour, 0, 1<<20, false)
	r := chi.NewRouter()
	gw.Routes(r)
	ts := httptest.NewServer(r)
	t.Cleanup(ts.Close)
	return ts
}

func TestTPDExceededKeepsProtocolErrorAndTraceHeader(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	t.Cleanup(up.Close)
	mem := seed(up.URL, 100, 5)
	mem.PutAccount(store.Account{ID: 1, Username: "user", Status: "active", RPMLimit: 100, TPMLimit: 100000, TPDLimit: 1, Concurrency: 5}, auth.HashKey("sk-test"))
	lim := ratelimit.New(rdb, "aigw:", time.Minute, 2*time.Minute, time.Minute, nil)
	gw := New(mem, lim, breaker.New(rdb, "aigw:", 100, time.Minute, time.Hour, nil), &sink{}, pinger{}, nil, time.Hour, 0, 1<<20, false)
	r := chi.NewRouter()
	gw.Routes(r)
	ts := httptest.NewServer(r)
	t.Cleanup(ts.Close)

	res := post(t, ts.URL+"/v1/chat/completions", "sk-test", `{"model":"eva-chat","messages":[]}`, map[string]string{"X-Request-Id": "tpd-rid"})
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != 429 || res.Header.Get("X-Trace-Url") != "/trace/tpd-rid" {
		t.Fatalf("%d %s %s", res.StatusCode, res.Header.Get("X-Trace-Url"), body)
	}
	if !strings.Contains(string(body), "rate_limit_exceeded") || !strings.Contains(string(body), "今日 Token 额度已用完，将于次日零点恢复") {
		t.Fatalf("%s", body)
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatal(err)
	}
	errObj, _ := payload["error"].(map[string]any)
	if _, ok := errObj["trace"]; ok {
		t.Fatalf("error body gained a field: %s", body)
	}
}

func TestTraceRecordingTTFT(t *testing.T) {
	up := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
		time.Sleep(2 * time.Millisecond)
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"b\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
	})
	onP50, onP95 := measureTTFT(t, up, true)
	offP50, offP95 := measureTTFT(t, up, false)
	t.Logf("trace on p50=%s p95=%s; trace off p50=%s p95=%s; p95 delta=%s", onP50, onP95, offP50, offP95, onP95-offP95)
}

func measureTTFT(t *testing.T, h http.HandlerFunc, trace bool) (time.Duration, time.Duration) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	up := httptest.NewServer(h)
	t.Cleanup(up.Close)
	mem := seed(up.URL, 1000, 50)
	lim := ratelimit.New(rdb, "aigw:", time.Minute, 2*time.Minute, time.Minute, nil)
	gw := New(mem, lim, breaker.New(rdb, "aigw:", 100, time.Minute, time.Hour, nil), &sink{}, pinger{}, nil, time.Hour, 0, 1<<20, false)
	gw.SetTrace(trace)
	r := chi.NewRouter()
	gw.Routes(r)
	ts := httptest.NewServer(r)
	t.Cleanup(ts.Close)
	const n = 40
	samples := make([]time.Duration, 0, n)
	for i := 0; i < n; i++ {
		start := time.Now()
		res := post(t, ts.URL+"/v1/chat/completions", "sk-test", `{"model":"eva-chat","stream":true,"messages":[{"role":"user","content":"hi"}]}`, nil)
		buf := make([]byte, 1)
		_, _ = res.Body.Read(buf)
		samples = append(samples, time.Since(start))
		_, _ = io.Copy(io.Discard, res.Body)
		res.Body.Close()
		if res.StatusCode != 200 {
			t.Fatalf("status %d", res.StatusCode)
		}
	}
	sortDurations(samples)
	return samples[len(samples)/2], samples[(len(samples)*95)/100]
}

func sortDurations(items []time.Duration) {
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && items[j] < items[j-1]; j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}
}

func post(t *testing.T, url, key, body string, hdr map[string]string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestModelsListHonorsTokenAllowlist(t *testing.T) {
	mem := seed("http://127.0.0.1:1", 100, 2)
	mem.PutModel(store.ResolvedModel{ID: 2, Alias: "eva-other", Protocols: []string{"chat"}}, nil)
	mem.SetTokenPolicy(nil, "allowlist", []string{"eva-chat"})
	ts := serveMem(t, mem)
	res := get(t, ts.URL+"/v1/models")
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(body), "eva-chat") || strings.Contains(string(body), "eva-other") {
		t.Fatalf("allowlist: %d %s", res.StatusCode, body)
	}

	mem.SetTokenPolicy(nil, "all", nil)
	res = get(t, ts.URL+"/v1/models")
	body, _ = io.ReadAll(res.Body)
	res.Body.Close()
	if !strings.Contains(string(body), "eva-other") {
		t.Fatalf("all: %s", body)
	}
}

func TestSlowRequestBodyIsCutOff(t *testing.T) {
	mem := seed("http://127.0.0.1:1", 100, 2)
	gw := New(mem, nil, nil, &sink{}, pinger{}, nil, time.Hour, 0, 1<<20, false)
	gw.SetBodyReadTimeout(200 * time.Millisecond)
	r := chi.NewRouter()
	gw.Routes(r)
	ts := httptest.NewServer(r)
	t.Cleanup(ts.Close)

	conn, err := net.Dial("tcp", strings.TrimPrefix(ts.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	// 只声明长度，不把正文发完。
	_, _ = fmt.Fprintf(conn, "POST /v1/chat/completions HTTP/1.1\r\nHost: gateway\r\nContent-Type: application/json\r\nAuthorization: Bearer sk-test\r\nContent-Length: 80\r\n\r\n{\"model\":\"eva-chat\",")
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 1024)
	n, err := conn.Read(buf)
	if err != nil || !strings.Contains(string(buf[:n]), "400") {
		t.Fatalf("no 400 after body timeout: n=%d err=%v body=%q", n, err, buf[:n])
	}
}

func get(t *testing.T, url string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer sk-test")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}
