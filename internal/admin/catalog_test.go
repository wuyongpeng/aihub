package admin

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"aihub/internal/cryptox"
	"aihub/internal/store"

	"github.com/go-chi/chi/v5"
	"golang.org/x/crypto/bcrypt"
)

func TestCatalogHidesUpstreamFields(t *testing.T) {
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
	userName := "zz-catalog-" + stamp
	hash, err := bcrypt.GenerateFromPassword([]byte("catalog-pass"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pg.RegisterUser(ctx, userName, string(hash)); err != nil {
		t.Fatal(err)
	}
	userID, err := pg.AccountID(ctx, userName)
	if err != nil {
		t.Fatal(err)
	}

	secret := "catalog-test-secret"
	api := New(pg, secret, "http://127.0.0.1:8080", "0.2.0", func(context.Context) error { return nil }, nil)
	r := chi.NewRouter()
	api.Routes(r)
	ts := httptest.NewServer(r)
	t.Cleanup(ts.Close)

	adminCookie := sign(secret, 1, "admin", "admin", time.Now().Add(time.Hour))
	userCookie := sign(secret, userID, userName, "user", time.Now().Add(time.Hour))
	modelName := "zz-catalog-model-" + stamp
	provider := call(t, ts, adminCookie, http.MethodPost, "/providers", map[string]any{
		"name": modelName, "protocol_family": "openai", "base_url": "http://127.0.0.1:9",
		"upstream_key": "secret-upstream", "supported_endpoints": []string{"chat"}, "status": "active",
	})
	model := call(t, ts, adminCookie, http.MethodPost, "/models", map[string]any{
		"alias": modelName, "display_name": "目录模型", "status": "disabled", "client_protocols": []string{"chat"},
		"routes": []map[string]any{{
			"provider_id": int64(provider["id"].(float64)), "upstream_model": "hidden-upstream", "priority": 7, "status": "active",
		}},
	})
	enableModel(t, ts, adminCookie, model)
	disabled := call(t, ts, adminCookie, http.MethodPost, "/models", map[string]any{
		"alias": modelName + "-off", "display_name": "停用模型", "status": "disabled", "client_protocols": []string{"chat"},
		"routes": []map[string]any{{
			"provider_id": int64(provider["id"].(float64)), "upstream_model": "hidden-off", "priority": 3, "status": "active",
		}},
	})
	token := call(t, ts, userCookie, http.MethodPost, "/tokens", map[string]any{
		"name": "scoped", "model_scope_mode": "allowlist", "allowed_models": []string{"some-other-model"},
	})
	other := call(t, ts, adminCookie, http.MethodPost, "/tokens", map[string]any{"name": "admin-token-" + stamp})

	t.Cleanup(func() {
		cctx := context.Background()
		_, _ = pg.Pool().Exec(cctx, `DELETE FROM tokens WHERE user_id=$1 OR name=$2`, userID, "admin-token-"+stamp)
		_, _ = pg.Pool().Exec(cctx, `DELETE FROM models WHERE alias=$1 OR alias=$2`, modelName, modelName+"-off")
		_, _ = pg.Pool().Exec(cctx, `DELETE FROM providers WHERE name=$1`, modelName)
		_, _ = pg.Pool().Exec(cctx, `DELETE FROM admin_users WHERE username=$1`, userName)
	})

	res := rawCall(t, ts, userCookie, http.MethodGet, "/catalog/models?q="+modelName+"&token_id="+strconv.FormatInt(int64(token["id"].(float64)), 10), nil)
	raw, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("catalog %d %s", res.StatusCode, raw)
	}
	for _, key := range catalogJSONKeys(raw) {
		switch key {
		case "provider_id", "provider_slug", "upstream_model", "cost", "input_cost", "output_cost", "priority", "routes":
			t.Fatalf("leaked key %s in %s", key, raw)
		}
	}
	// 对外 ID 本身可以带上游路径，这是调用时使用的模型 ID。禁止的是独立字段和供应商密钥。
	if strings.Contains(string(raw), "secret-upstream") {
		t.Fatalf("upstream key leaked: %s", raw)
	}
	var wrap struct {
		Data struct {
			Items []map[string]any `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &wrap); err != nil {
		t.Fatal(err)
	}
	if len(wrap.Data.Items) != 1 || wrap.Data.Items[0]["display_name"] != "目录模型" {
		t.Fatalf("items %#v", wrap.Data.Items)
	}
	if wrap.Data.Items[0]["available_for_token"] != false {
		t.Fatalf("scope %#v", wrap.Data.Items[0])
	}
	if wrap.Data.Items[0]["status"] != "available" {
		t.Fatalf("status %#v", wrap.Data.Items[0])
	}
	prices, _ := wrap.Data.Items[0]["provider_prices"].([]any)
	if len(prices) != 1 {
		t.Fatalf("provider prices %#v", wrap.Data.Items[0]["provider_prices"])
	}
	priceRow := prices[0].(map[string]any)
	if priceRow["input_price"] != float64(1) || priceRow["output_price"] != float64(2) {
		t.Fatalf("price %#v", priceRow)
	}
	if priceRow["state_text"] != "正常" {
		t.Fatalf("quality %#v", priceRow)
	}
	if _, ok := wrap.Data.Items[0]["description"]; !ok {
		t.Fatalf("description %#v", wrap.Data.Items[0])
	}
	filtered := rawCall(t, ts, userCookie, http.MethodGet, "/catalog/models?category=text&q="+modelName, nil)
	filteredRaw, _ := io.ReadAll(filtered.Body)
	filtered.Body.Close()
	if filtered.StatusCode != 200 || strings.Contains(string(filteredRaw), "目录模型") {
		t.Fatalf("category filter %d %s", filtered.StatusCode, filteredRaw)
	}

	all := rawCall(t, ts, userCookie, http.MethodGet, "/catalog/models?status=all&q="+modelName, nil)
	allRaw, _ := io.ReadAll(all.Body)
	all.Body.Close()
	if all.StatusCode != 200 || !strings.Contains(string(allRaw), "停用模型") {
		t.Fatalf("all %d %s", all.StatusCode, allRaw)
	}
	_ = disabled

	missing := rawCall(t, ts, userCookie, http.MethodGet, "/catalog/models?token_id=999999991", nil)
	missing.Body.Close()
	foreign := rawCall(t, ts, userCookie, http.MethodGet, "/catalog/models?token_id="+strconv.FormatInt(int64(other["id"].(float64)), 10), nil)
	foreignBody, _ := io.ReadAll(foreign.Body)
	foreign.Body.Close()
	if missing.StatusCode != http.StatusNotFound || foreign.StatusCode != http.StatusNotFound {
		t.Fatalf("token status missing %d foreign %d %s", missing.StatusCode, foreign.StatusCode, foreignBody)
	}
}
