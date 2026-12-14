package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"aihub/internal/cryptox"
	"aihub/internal/store"

	"github.com/go-chi/chi/v5"
)

// 自动识别出 OpenAI 兼容协议后，厂商预设声明的原生接口（例如 Responses）要保留下来。
func TestCreateProviderKeepsRequestedEndpoints(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{\"data\":[{\"id\":\"mimo-v2.6-pro\",\"object\":\"model\",\"owned_by\":\"xiaomi\"}]}"))
	}))
	t.Cleanup(upstream.Close)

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
	secret := "endpoints-" + stamp
	api := New(pg, secret, "http://127.0.0.1:8080", "0.2.0", func(context.Context) error { return nil }, nil)
	r := chi.NewRouter()
	api.Routes(r)
	ts := httptest.NewServer(r)
	t.Cleanup(ts.Close)
	adminCookie := sign(secret, 1, "admin", "admin", time.Now().Add(time.Hour))

	created := call(t, ts, adminCookie, http.MethodPost, "/providers", map[string]any{
		"name": "zz-mimo-" + stamp, "base_url": upstream.URL, "path_prefix": "/v1", "upstream_key": "test-key",
		"supported_endpoints": []string{"chat", "responses"}, "status": "active",
	})
	if got := created["protocol_family"]; got != "openai" {
		t.Fatalf("protocol %v", got)
	}
	endpoints := created["supported_endpoints"].([]any)
	if len(endpoints) != 2 || endpoints[0] != "chat" || endpoints[1] != "responses" {
		t.Fatalf("endpoints %v", endpoints)
	}
	if created["supports_responses"] != true {
		t.Fatalf("supports_responses %v", created["supports_responses"])
	}

	detected := call(t, ts, adminCookie, http.MethodPost, "/providers", map[string]any{
		"name": "zz-plain-" + stamp, "base_url": upstream.URL, "path_prefix": "/v1", "upstream_key": "test-key", "status": "active",
	})
	if eps := detected["supported_endpoints"].([]any); len(eps) != 1 || eps[0] != "chat" {
		t.Fatalf("default endpoints %v", eps)
	}

	t.Cleanup(func() {
		_, _ = pg.Pool().Exec(context.Background(), "DELETE FROM providers WHERE name IN ($1,$2)", "zz-mimo-"+stamp, "zz-plain-"+stamp)
	})
}
