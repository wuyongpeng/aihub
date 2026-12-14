package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"aihub/internal/cryptox"
	"aihub/internal/store"

	"github.com/go-chi/chi/v5"
)

// 上游没有返回报价时，导入模型要用价格目录补上参考成本，并标明来源和币种。
func TestImportModelsFillsCostFromCatalog(t *testing.T) {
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
	secret := "catalog-cost-" + stamp
	api := New(pg, secret, "http://127.0.0.1:8080", "0.2.0", func(context.Context) error { return nil }, nil)
	r := chi.NewRouter()
	api.Routes(r)
	ts := httptest.NewServer(r)
	t.Cleanup(ts.Close)
	adminCookie := sign(secret, 1, "admin", "admin", time.Now().Add(time.Hour))
	userCookie := sign(secret, 2, "someone", "user", time.Now().Add(time.Hour))

	provider := call(t, ts, adminCookie, http.MethodPost, "/providers", map[string]any{
		"name": "zz-price-" + stamp, "protocol_family": "openai", "base_url": "https://ark.cn-beijing.volces.com",
		"path_prefix": "/api/v3", "upstream_key": "test-upstream-key", "supported_endpoints": []string{"chat"}, "status": "active",
	})
	providerID := int64(provider["id"].(float64))

	result := call(t, ts, adminCookie, http.MethodPost, "/models/import", map[string]any{
		"provider_id": providerID,
		"items":       []map[string]any{{"upstream_model": "doubao-seed-2.1-pro-260115"}},
	})
	items := result["items"].([]any)
	if got := items[0].(map[string]any)["status"]; got != "created" {
		t.Fatalf("import status %v", got)
	}

	models := call(t, ts, adminCookie, http.MethodGet, "/models", nil)["items"].([]any)
	var found map[string]any
	for _, raw := range models {
		m := raw.(map[string]any)
		if m["upstream_model"] == "doubao-seed-2.1-pro-260115" {
			found = m
		}
	}
	if found == nil {
		t.Fatal("imported model not listed")
	}
	if found["input_cost"] != 6.0 || found["output_cost"] != 30.0 || found["cost_source"] != "catalog" || found["cost_currency"] != "CNY" || found["cost_unit"] != "per_million_tokens" {
		t.Fatalf("catalog cost not applied: %v", found)
	}
	if cached, ok := found["cached_input_cost"].(float64); !ok || cached != 1.2 {
		t.Fatalf("cached cost %v", found["cached_input_cost"])
	}

	for _, cookie := range []string{adminCookie, userCookie} {
		res := rawCall(t, ts, cookie, http.MethodGet, "/price-catalog", nil)
		var wrap struct {
			Data struct {
				UpdatedAt string           `json:"updated_at"`
				Vendors   []map[string]any `json:"vendors"`
			} `json:"data"`
		}
		if err := json.NewDecoder(res.Body).Decode(&wrap); err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 200 || wrap.Data.UpdatedAt == "" || len(wrap.Data.Vendors) == 0 {
			t.Fatalf("price-catalog: status %d body %+v", res.StatusCode, wrap.Data)
		}
	}
}
