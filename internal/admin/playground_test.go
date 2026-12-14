package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"aihub/internal/auth"
	"aihub/internal/cryptox"
	"aihub/internal/gateway"
	"aihub/internal/store"
	"aihub/internal/usage"

	"github.com/go-chi/chi/v5"
	"golang.org/x/crypto/bcrypt"
)

func TestPlaygroundText(t *testing.T) {
	chat := playgroundText("chat", `{"choices":[{"message":{"content":"你好"}}]}`)
	if chat != "你好" {
		t.Fatalf("chat %q", chat)
	}
	stream := playgroundText("chat", "data: {\"choices\":[{\"delta\":{\"content\":\"你\"}}]}\n\ndata: {\"choices\":[{\"delta\":{\"content\":\"好\"}}]}\n\ndata: [DONE]\n")
	if stream != "你好" {
		t.Fatalf("stream %q", stream)
	}
	msg := playgroundText("messages", `{"content":[{"type":"text","text":"收到"}]}`)
	if msg != "收到" {
		t.Fatalf("messages %q", msg)
	}
}

func TestPlaygroundForwardsAndFallsBack(t *testing.T) {
	ctx := context.Background()
	box, err := cryptox.New("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	pg, err := store.NewPG(ctx, "postgres://aigw:aigw@127.0.0.1:5432/aigw?sslmode=disable", box)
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

	primaryHits := 0
	backupHits := 0
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryHits++
		http.Error(w, "primary down", http.StatusBadGateway)
	}))
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		backupHits++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"兜底成功"},"finish_reason":"stop"}],"usage":{"prompt_tokens":4,"completion_tokens":2,"total_tokens":6}}`))
	}))
	t.Cleanup(primary.Close)
	t.Cleanup(backup.Close)

	name := "zz-play-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	hash, err := bcrypt.GenerateFromPassword([]byte("play-pass"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := pg.CreateAdmin(ctx, name, string(hash)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cctx := context.Background()
		_, _ = pg.Pool().Exec(cctx, `DELETE FROM tokens WHERE name=$1`, name)
		_, _ = pg.Pool().Exec(cctx, `DELETE FROM models WHERE alias=$1`, name)
		_, _ = pg.Pool().Exec(cctx, `DELETE FROM providers WHERE name=$1 OR name=$2`, name+"-a", name+"-b")
		_, _ = pg.Pool().Exec(cctx, `DELETE FROM admin_users WHERE username=$1`, name)
	})

	secret := "playground-test-secret"
	gw := gateway.New(pg, nil, nil, nil, nil, nil, time.Hour, 0, 1<<20, false)
	api := New(pg, secret, "http://127.0.0.1:8080", "0.2.0", func(context.Context) error { return nil }, gw)
	r := chi.NewRouter()
	api.Routes(r)
	ts := httptest.NewServer(r)
	t.Cleanup(ts.Close)

	loginBody, _ := json.Marshal(map[string]string{"username": name, "password": "play-pass"})
	loginRes, err := http.Post(ts.URL+"/login", "application/json", strings.NewReader(string(loginBody)))
	if err != nil {
		t.Fatal(err)
	}
	loginRes.Body.Close()
	if loginRes.StatusCode != 200 || len(loginRes.Cookies()) == 0 {
		t.Fatalf("login %d", loginRes.StatusCode)
	}
	cookie := loginRes.Cookies()[0].Value

	providerA := call(t, ts, cookie, http.MethodPost, "/providers", map[string]any{
		"name": name + "-a", "protocol_family": "openai", "base_url": primary.URL,
		"upstream_key": "k", "supported_endpoints": []string{"chat"}, "status": "active",
	})
	providerB := call(t, ts, cookie, http.MethodPost, "/providers", map[string]any{
		"name": name + "-b", "protocol_family": "openai", "base_url": backup.URL,
		"upstream_key": "k", "supported_endpoints": []string{"chat"}, "status": "active",
	})
	model := call(t, ts, cookie, http.MethodPost, "/models", map[string]any{
		"alias": name, "status": "disabled", "client_protocols": []string{"chat"},
		"routes": []map[string]any{
			{"provider_id": int64(providerA["id"].(float64)), "upstream_model": "primary", "priority": 1, "status": "active"},
			{"provider_id": int64(providerB["id"].(float64)), "upstream_model": "backup", "priority": 2, "status": "active"},
		},
	})
	enableModel(t, ts, cookie, model)
	token := call(t, ts, cookie, http.MethodPost, "/tokens", map[string]any{"name": name})

	got := call(t, ts, cookie, http.MethodPost, "/playground", map[string]any{
		"protocol": "chat",
		"token_id": int64(token["id"].(float64)),
		"body": map[string]any{
			"model":    name,
			"messages": []map[string]string{{"role": "user", "content": "hi"}},
		},
	})
	if got["text"] != "兜底成功" {
		t.Fatalf("text %#v raw %#v", got["text"], got["raw"])
	}
	debug, _ := got["debug"].(map[string]any)
	if debug["status"] != "success" || debug["upstream_model"] != "backup" {
		t.Fatalf("debug %#v", debug)
	}
	if debug["retry_count"].(float64) != 1 {
		t.Fatalf("retry %#v", debug["retry_count"])
	}
	if debug["cost"] == nil {
		t.Fatal("missing cost")
	}
	if primaryHits != 1 || backupHits != 1 {
		t.Fatalf("hits primary %d backup %d", primaryHits, backupHits)
	}
}

type streamEvent struct {
	Event string
	Data  map[string]any
}

func readStreamEvents(t *testing.T, body string) []streamEvent {
	t.Helper()
	var out []streamEvent
	for _, frame := range strings.Split(body, "\n\n") {
		if strings.TrimSpace(frame) == "" {
			continue
		}
		ev := streamEvent{}
		for _, line := range strings.Split(frame, "\n") {
			switch {
			case strings.HasPrefix(line, "event: "):
				ev.Event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev.Data); err != nil {
					t.Fatalf("bad data line %q: %v", line, err)
				}
			}
		}
		out = append(out, ev)
	}
	return out
}

func TestPlaygroundStreamWriterStreamsDeltas(t *testing.T) {
	rec := httptest.NewRecorder()
	sw := newPlaygroundStreamWriter(rec, "chat")
	sw.Header().Set("Content-Type", "text/event-stream")
	sw.WriteHeader(http.StatusOK)
	_, _ = sw.Write([]byte("data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"}}]}\n\n: keepalive\n\n"))
	_, _ = sw.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"你\"}}]}\n\n"))
	_, _ = sw.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"好\"}}]}\n\ndata: [DONE]\n\n"))
	done := sw.finish(map[string]any{"http_status": 200})

	events := readStreamEvents(t, rec.Body.String())
	var kinds []string
	for _, ev := range events {
		kinds = append(kinds, ev.Event)
	}
	if strings.Join(kinds, ",") != "keepalive,delta,delta,done" {
		t.Fatalf("events %v body %s", kinds, rec.Body.String())
	}
	if events[1].Data["text"] != "你" || events[2].Data["text"] != "好" {
		t.Fatalf("deltas %+v", events)
	}
	if events[1].Data["t"].(float64) > events[2].Data["t"].(float64) {
		t.Fatalf("timestamps must increase: %+v", events)
	}
	timing := done["timing"].(map[string]any)
	if timing["deltas"] != 2 || timing["keepalives"] != 1 {
		t.Fatalf("timing %+v", timing)
	}
	if done["text"] != "你好" || !strings.Contains(done["raw"].(string), "data: [DONE]") {
		t.Fatalf("done text %q raw %q", done["text"], done["raw"])
	}
	if rec.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatalf("content type %s", rec.Header().Get("Content-Type"))
	}
}

func TestPlaygroundStreamWriterBuffersJSON(t *testing.T) {
	rec := httptest.NewRecorder()
	sw := newPlaygroundStreamWriter(rec, "chat")
	sw.Header().Set("Content-Type", "application/json")
	sw.WriteHeader(http.StatusBadGateway)
	_, _ = sw.Write([]byte("{\"error\":{\"message\":\"upstream boom\"}}"))
	done := sw.finish(map[string]any{"http_status": 502})
	events := readStreamEvents(t, rec.Body.String())
	if len(events) != 1 || events[0].Event != "done" {
		t.Fatalf("events %+v body %s", events, rec.Body.String())
	}
	if done["text"] != "" || !strings.Contains(done["raw"].(string), "upstream boom") {
		t.Fatalf("done %+v", done)
	}
}

func TestPlaygroundStreamFollowsGatewayStream(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		f := w.(http.Flusher)
		_, _ = w.Write([]byte(": keepalive\n\n"))
		f.Flush()
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"你\"}}]}\n\n"))
		f.Flush()
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"好\"}}]}\n\ndata: [DONE]\n\n"))
	}))
	t.Cleanup(up.Close)

	mem := store.NewMem()
	mem.PutAccount(store.Account{ID: 1, Username: "user", Status: "active"}, auth.HashKey("sk-play"))
	mem.PutModel(store.ResolvedModel{
		ID: 1, Alias: "eva-chat", Protocols: []string{"chat"},
		Routes: []store.Route{{
			ProviderID: 1, ProviderName: "mock", ProtocolFamily: "openai",
			BaseURL: up.URL, UpstreamKey: "k", UpstreamModel: "gpt",
			FirstByte: time.Second, Idle: time.Second, Total: 3 * time.Second,
		}},
	}, nil)
	gw := gateway.New(mem, nil, nil, nil, nil, nil, time.Hour, 0, 1<<20, false)

	rec := httptest.NewRecorder()
	sw := newPlaygroundStreamWriter(rec, "chat")
	gwReq, _ := http.NewRequest(http.MethodPost, "/v1/chat/completions",
		strings.NewReader(`{"model":"eva-chat","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	var urec usage.Record
	gw.HandleConsole(sw, gwReq, "chat", &store.Principal{UserID: 1, TokenID: 1, ModelScopeMode: "all"}, &urec)
	done := sw.finish(map[string]any{"http_status": urec.HTTPStatus})

	events := readStreamEvents(t, rec.Body.String())
	var kinds []string
	for _, ev := range events {
		kinds = append(kinds, ev.Event)
	}
	if strings.Join(kinds, ",") != "keepalive,delta,delta,done" {
		t.Fatalf("events %v body %s", kinds, rec.Body.String())
	}
	if done["text"] != "你好" || urec.Status != "success" || done["http_status"] != 200 {
		t.Fatalf("done text %q status %q http %v", done["text"], urec.Status, done["http_status"])
	}
	if timing := done["timing"].(map[string]any); timing["deltas"] != 2 || timing["keepalives"] != 1 {
		t.Fatalf("timing %+v", timing)
	}
}

func TestSplitProviderURL(t *testing.T) {
	cases := []struct{ base, prefix, wantBase, wantPrefix string }{
		{"https://ark.cn-beijing.volces.com/api/v3/chat/completions", "", "https://ark.cn-beijing.volces.com", "/api/v3"},
		{"https://ark.cn-beijing.volces.com/api/v3/models", "", "https://ark.cn-beijing.volces.com", "/api/v3"},
		{"https://open.bigmodel.cn/api/paas/v4/", "", "https://open.bigmodel.cn", "/api/paas/v4"},
		{"https://api.deepseek.com/v1", "", "https://api.deepseek.com", "/v1"},
		{"https://api.example.com/", "", "https://api.example.com", "/v1"},
		{"https://ark.cn-beijing.volces.com/api/v3", "/api/v3", "https://ark.cn-beijing.volces.com", "/api/v3"},
		{"https://ark.cn-beijing.volces.com", "api/v3", "https://ark.cn-beijing.volces.com", "/api/v3"},
		{"api.example.com", "", "https://api.example.com", "/v1"},
	}
	for _, c := range cases {
		base, prefix := SplitProviderURL(c.base, c.prefix)
		if base != c.wantBase || prefix != c.wantPrefix {
			t.Fatalf("%q + %q = %q, %q; want %q, %q", c.base, c.prefix, base, prefix, c.wantBase, c.wantPrefix)
		}
	}
}

func fakeModelUpstream(t *testing.T, key string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/models" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+key {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"AuthenticationError"}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"doubao-seed-1-6"},{"id":"ep-20250101"}]}`))
	}))
}

func TestProbeUpstreamDetectsPrefixAndKey(t *testing.T) {
	up := fakeModelUpstream(t, "good")
	t.Cleanup(up.Close)
	got := probeUpstream(context.Background(), up.URL, "", "good", "")
	if !got.OK || got.PathPrefix != "/api/v3" || got.ProtocolFamily != "openai" || got.ModelCount != 2 {
		t.Fatalf("probe %+v", got)
	}
	bad := probeUpstream(context.Background(), up.URL, "", "wrong", "")
	if bad.OK || !bad.Reachable || bad.StatusCode != http.StatusUnauthorized || !strings.Contains(bad.Message, "密钥") {
		t.Fatalf("bad key probe %+v", bad)
	}
	missing := probeUpstream(context.Background(), up.URL, "/v9", "good", "")
	if missing.OK || !missing.Reachable || !strings.Contains(missing.Message, "手动添加") {
		t.Fatalf("missing list probe %+v", missing)
	}
}

func TestTestUpstreamAcceptsFullEndpointURL(t *testing.T) {
	up := fakeModelUpstream(t, "good")
	t.Cleanup(up.Close)
	body, _ := json.Marshal(map[string]string{
		"base_url": up.URL + "/api/v3/chat/completions", "upstream_key": "good",
	})
	rec := httptest.NewRecorder()
	(&API{}).testUpstream(rec, httptest.NewRequest(http.MethodPost, "/admin/api/providers/test-upstream", bytes.NewReader(body)))
	var wrap struct {
		Data upstreamTestResult `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &wrap); err != nil {
		t.Fatal(rec.Body.String())
	}
	got := wrap.Data
	if rec.Code != 200 || !got.OK || got.BaseURL != up.URL || got.PathPrefix != "/api/v3" {
		t.Fatalf("%d %+v", rec.Code, got)
	}
}

// 游乐场只能用自己账号的令牌，管理员也不能代用别人的令牌。
func TestPlaygroundRejectsOtherUsersToken(t *testing.T) {
	ctx := context.Background()
	box, err := cryptox.New("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	pg, err := store.NewPG(ctx, "postgres://aigw:aigw@127.0.0.1:5432/aigw?sslmode=disable", box)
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
	stamp := strconv.FormatInt(time.Now().UnixNano(), 10)
	userName := "zz-play-owner-" + stamp
	hash, err := bcrypt.GenerateFromPassword([]byte("play-pass"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pg.AccountID(ctx, "admin"); errors.Is(err, store.ErrNotFound) {
		if _, err := pg.RegisterUser(ctx, "admin", string(hash)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pg.RegisterUser(ctx, userName, string(hash)); err != nil {
		t.Fatal(err)
	}
	userID, err := pg.AccountID(ctx, userName)
	if err != nil {
		t.Fatal(err)
	}
	secret := "play-owner-" + stamp
	gw := gateway.New(pg, nil, nil, nil, nil, nil, time.Hour, 0, 1<<20, false)
	api := New(pg, secret, "http://127.0.0.1:8080", "0.2.0", func(context.Context) error { return nil }, gw)
	r := chi.NewRouter()
	api.Routes(r)
	ts := httptest.NewServer(r)
	t.Cleanup(ts.Close)
	adminCookie := sign(secret, 1, "admin", "admin", time.Now().Add(time.Hour))
	userCookie := sign(secret, userID, userName, "user", time.Now().Add(time.Hour))

	token := call(t, ts, userCookie, http.MethodPost, "/tokens", map[string]any{"name": "owner-token"})
	tokenID := int64(token["id"].(float64))
	t.Cleanup(func() {
		_, _ = pg.Pool().Exec(context.Background(), "DELETE FROM tokens WHERE id=$1", tokenID)
		_, _ = pg.Pool().Exec(context.Background(), "DELETE FROM admin_users WHERE username=$1", userName)
	})

	res := rawCall(t, ts, adminCookie, http.MethodPost, "/playground", map[string]any{
		"token_id": tokenID, "protocol": "chat", "model": "eva-chat",
		"body": map[string]any{"model": "eva-chat", "messages": []map[string]any{{"role": "user", "content": "hi"}}},
	})
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode == 200 {
		t.Fatalf("admin used another user's token: %d %s", res.StatusCode, body)
	}
	if !strings.Contains(string(body), "令牌不存在") {
		t.Fatalf("unexpected error: %s", body)
	}
}
