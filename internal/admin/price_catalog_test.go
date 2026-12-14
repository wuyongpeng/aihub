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
		for _, vendor := range wrap.Data.Vendors {
			if vendor["currency"] != "CNY" {
				t.Fatalf("price catalog currency %v", vendor["currency"])
			}
			models, _ := vendor["models"].([]any)
			for _, rawModel := range models {
				model, _ := rawModel.(map[string]any)
				switch model["model"] {
				case "mimo-v2.6-pro":
					if model["input"] != 3.0 || model["output"] != 6.0 || model["cached_input"] != 0.025 {
						t.Fatalf("mimo pro catalog price %+v", model)
					}
				case "mimo-v2.6-flash":
					if model["input"] != 1.0 || model["output"] != 2.0 || model["cached_input"] != 0.02 {
						t.Fatalf("mimo flash catalog price %+v", model)
					}
				case "doubao-seed-evolving":
					if model["input"] != 6.0 || model["output"] != 30.0 || model["cached_input"] != 1.2 {
						t.Fatalf("doubao evolving catalog price %+v", model)
					}
				case "deepseek-flash":
					if model["input"] != 2.0 || model["cached_input"] != 0.04 || model["output"] != 8.0 {
						t.Fatalf("deepseek catalog price %+v", model)
					}
				case "deepseek-v4-pro":
					if model["input"] != 9.0 || model["cached_input"] != 0.3 || model["output"] != 27.0 {
						t.Fatalf("deepseek pro catalog price %+v", model)
					}
				}
			}
		}
	}
}

// 价格目录更新前导入的模型没有成本记录，启动时的回填要按供应商地址补上，语音模型带计费单位。
func TestBackfillCatalogCosts(t *testing.T) {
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
	name := "zz-backfill-" + stamp
	secret := "backfill-" + stamp
	api := New(pg, secret, "http://127.0.0.1:8080", "0.2.0", func(context.Context) error { return nil }, nil)
	r := chi.NewRouter()
	api.Routes(r)
	ts := httptest.NewServer(r)
	t.Cleanup(ts.Close)
	adminCookie := sign(secret, 1, "admin", "admin", time.Now().Add(time.Hour))

	provider := call(t, ts, adminCookie, http.MethodPost, "/providers", map[string]any{
		"name": name, "base_url": "https://api.xiaomimimo.com", "path_prefix": "/v1", "upstream_key": "k", "status": "active",
	})
	providerID := int64(provider["id"].(float64))
	t.Cleanup(func() {
		_, _ = pg.Pool().Exec(context.Background(), "DELETE FROM models WHERE alias LIKE $1", name+"%")
		_, _ = pg.Pool().Exec(context.Background(), "DELETE FROM providers WHERE id=$1", providerID)
	})

	// 模拟目录更新前导入的模型：只有模型和路由，没有成本记录。
	for _, upstream := range []string{"mimo-v2.5-asr", "mimo-v2.5-tts", "mimo-unknown"} {
		alias := name + "-" + upstream
		if _, err := pg.Pool().Exec(ctx, `
			WITH m AS (
				INSERT INTO models (alias, public_id, provider_id, upstream_model, vendor, model_name, display_name, client_protocols, status)
				VALUES ($1,$1,$2,$3,'xiaomi',$3,$1,'{rerank}','disabled') RETURNING id
			)
			INSERT INTO model_routes (model_id, provider_id, upstream_model, priority, status)
			SELECT id, $2, $3, 10, 'active' FROM m
		`, alias, providerID, upstream); err != nil {
			t.Fatal(err)
		}
	}

	n, err := pg.BackfillCatalogCosts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n < 2 {
		t.Fatalf("backfilled %d, want at least 2", n)
	}
	if again, _ := pg.BackfillCatalogCosts(ctx); again != 0 {
		t.Fatalf("second backfill changed %d rows", again)
	}

	models := call(t, ts, adminCookie, http.MethodGet, "/models", nil)["items"].([]any)
	got := map[string]map[string]any{}
	for _, raw := range models {
		m := raw.(map[string]any)
		if strings.HasPrefix(m["alias"].(string), name) {
			got[m["upstream_model"].(string)] = m
		}
	}
	asr := got["mimo-v2.5-asr"]
	if asr == nil || asr["input_cost"] != 0.5 || asr["cost_unit"] != "per_hour" || asr["cost_currency"] != "CNY" {
		t.Fatalf("asr cost %+v", asr)
	}
	tts := got["mimo-v2.5-tts"]
	if tts == nil || tts["input_cost"] != 0.0 || tts["cost_source"] != "catalog" {
		t.Fatalf("tts cost %+v", tts)
	}
	if unknown := got["mimo-unknown"]; unknown == nil || unknown["input_cost"] != nil {
		t.Fatalf("unknown model should stay without cost: %+v", unknown)
	}
}

func TestPlaceholderSellPriceUsesCatalog(t *testing.T) {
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
	name := "zz-sell-" + stamp
	var providerID, modelID int64
	if err := pg.Pool().QueryRow(ctx, `
		INSERT INTO providers (name, slug, protocol_family, base_url, path_prefix, upstream_key_enc, status)
		VALUES ($1, $1, 'openai', 'https://ark.cn-beijing.volces.com', '/api/v3', '\x00', 'active')
		RETURNING id
	`, name).Scan(&providerID); err != nil {
		t.Fatal(err)
	}
	if err := pg.Pool().QueryRow(ctx, `
		INSERT INTO models (alias, public_id, provider_id, upstream_model, vendor, model_name, display_name, client_protocols, status)
		VALUES ($1, $1, $2, 'doubao-seed-2.1-pro-260115', 'doubao', 'doubao-seed-2.1-pro-260115', $1, '{chat}', 'active')
		RETURNING id
	`, name, providerID).Scan(&modelID); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Pool().Exec(ctx, `
		INSERT INTO model_routes (model_id, provider_id, upstream_model, priority, status)
		VALUES ($1, $2, 'doubao-seed-2.1-pro-260115', 10, 'active')
	`, modelID, providerID); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Pool().Exec(ctx, `
		INSERT INTO model_prices (model_id, input_price, output_price, currency, effective_at)
		VALUES ($1, 1, 1, 'USD', now() - interval '1 hour')
	`, modelID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM models WHERE id=$1`, modelID)
		_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM providers WHERE id=$1`, providerID)
	})

	n, err := pg.BackfillPlaceholderSellPrices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n < 1 {
		t.Fatalf("replaced %d", n)
	}
	price, ok, err := pg.CurrentPrice(ctx, modelID, time.Now())
	if err != nil || !ok {
		t.Fatalf("price ok=%v err=%v", ok, err)
	}
	if price.Input != 6 || price.Output != 30 {
		t.Fatalf("catalog sell price %+v", price)
	}
	if again, err := pg.BackfillPlaceholderSellPrices(ctx); err != nil || again != 0 {
		t.Fatalf("second backfill %d %v", again, err)
	}
}

func TestCNYCatalogPriceIsNotScaledAsUSD(t *testing.T) {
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
	name := "zz-cny-" + stamp
	var providerID, modelID int64
	if err := pg.Pool().QueryRow(ctx, `
		INSERT INTO providers (name, slug, protocol_family, base_url, path_prefix, upstream_key_enc, status)
		VALUES ($1, $1, 'openai', 'https://api.xiaomimimo.com', '/v1', '\x00', 'active')
		RETURNING id
	`, name).Scan(&providerID); err != nil {
		t.Fatal(err)
	}
	if err := pg.Pool().QueryRow(ctx, `
		INSERT INTO models (alias, public_id, provider_id, upstream_model, vendor, model_name, display_name, client_protocols, status)
		VALUES ($1, $1, $2, 'mimo-v2.6-pro', 'xiaomi', 'mimo-v2.6-pro', $1, '{chat}', 'active')
		RETURNING id
	`, name, providerID).Scan(&modelID); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Pool().Exec(ctx, `
		INSERT INTO model_routes (model_id, provider_id, upstream_model, priority, status)
		VALUES ($1, $2, 'mimo-v2.6-pro', 10, 'active')
	`, modelID, providerID); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Pool().Exec(ctx, `
		INSERT INTO model_prices (model_id, input_price, output_price, cached_input_price, currency, effective_at)
		VALUES ($1, 21.6, 43.2, 0.18, 'CNY', now() - interval '1 hour')
	`, modelID); err != nil {
		t.Fatal(err)
	}
	if err := pg.SaveUpstreamCost(ctx, modelID, ptr(21.6), ptr(0.18), ptr(43.2), "CNY", "per_million_tokens", "catalog"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM models WHERE id=$1`, modelID)
		_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM providers WHERE id=$1`, providerID)
	})

	n, err := pg.BackfillCNYCatalogPrices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n < 2 {
		t.Fatalf("corrected %d", n)
	}
	price, ok, err := pg.CurrentPrice(ctx, modelID, time.Now())
	if err != nil || !ok {
		t.Fatalf("price ok=%v err=%v", ok, err)
	}
	if price.Input != 3 || price.Output != 6 || price.CachedInput == nil || *price.CachedInput != 0.025 {
		t.Fatalf("sell price %+v", price)
	}
	if again, err := pg.BackfillCNYCatalogPrices(ctx); err != nil || again != 0 {
		t.Fatalf("second backfill %d %v", again, err)
	}
}

func ptr(v float64) *float64 { return &v }
