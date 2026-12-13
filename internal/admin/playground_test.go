package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"aihub/internal/cryptox"
	"aihub/internal/gateway"
	"aihub/internal/store"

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
