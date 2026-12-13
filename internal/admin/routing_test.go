package admin

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"aihub/internal/cryptox"
	"aihub/internal/store"

	"github.com/go-chi/chi/v5"
)

func TestRoutingPoliciesDatabase(t *testing.T) {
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
	var prevSort *string
	var prevModel *int64
	var prevBy *string
	globalErr := pg.Pool().QueryRow(ctx, `SELECT sort_strategy, default_model_id, updated_by FROM routing_policies WHERE scope='global'`).Scan(&prevSort, &prevModel, &prevBy)
	t.Cleanup(func() {
		if globalErr != nil {
			_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM routing_policies WHERE scope='global'`)
			return
		}
		_, _ = pg.Pool().Exec(context.Background(), `
			UPDATE routing_policies SET sort_strategy=$1, default_model_id=$2, updated_by=$3 WHERE scope='global'
		`, prevSort, prevModel, prevBy)
	})

	secret := "routing-test-secret"
	api := New(pg, secret, "http://127.0.0.1:8080", "0.2.0", func(context.Context) error { return nil }, nil)
	r := chi.NewRouter()
	api.Routes(r)
	ts := httptest.NewServer(r)
	t.Cleanup(ts.Close)
	adminCookie := sign(secret, 1, "admin", "admin", time.Now().Add(time.Hour))
	userCookie := sign(secret, 2, "user", "user", time.Now().Add(time.Hour))

	name := "zz-route-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	var userCount int
	if err := pg.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM admin_users WHERE username='user'`).Scan(&userCount); err != nil {
		t.Fatal(err)
	}
	if userCount == 0 {
		if err := pg.CreateAdmin(ctx, "user", "unused"); err != nil {
			t.Fatal(err)
		}
	}
	var userID int64
	if err := pg.Pool().QueryRow(ctx, `SELECT id FROM admin_users WHERE username='user'`).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cctx := context.Background()
		_, _ = pg.Pool().Exec(cctx, `DELETE FROM routing_policies WHERE scope='user' AND user_id=$1`, userID)
		_, _ = pg.Pool().Exec(cctx, `DELETE FROM tokens WHERE user_id=$1 AND name='scoped'`, userID)
		_, _ = pg.Pool().Exec(cctx, `DELETE FROM models WHERE alias=$1 OR alias=$2`, name+"-a", name+"-b")
		_, _ = pg.Pool().Exec(cctx, `DELETE FROM providers WHERE name=$1 OR name=$2`, name+"-a", name+"-b")
	})
	providerA := call(t, ts, adminCookie, http.MethodPost, "/providers", map[string]any{
		"name": name + "-a", "protocol_family": "openai", "base_url": "http://127.0.0.1:9",
		"upstream_key": "k", "supported_endpoints": []string{"chat"}, "status": "active",
	})
	providerB := call(t, ts, adminCookie, http.MethodPost, "/providers", map[string]any{
		"name": name + "-b", "protocol_family": "openai", "base_url": "http://127.0.0.1:9",
		"upstream_key": "k", "supported_endpoints": []string{"chat"}, "status": "active",
	})
	modelA := call(t, ts, adminCookie, http.MethodPost, "/models", map[string]any{
		"alias": name + "-a", "status": "active", "client_protocols": []string{"chat"},
		"routes": []map[string]any{
			{"provider_id": int64(providerA["id"].(float64)), "upstream_model": "a", "priority": 1, "status": "active"},
			{"provider_id": int64(providerB["id"].(float64)), "upstream_model": "b", "priority": 20, "status": "active"},
		},
	})
	modelB := call(t, ts, adminCookie, http.MethodPost, "/models", map[string]any{
		"alias": name + "-b", "status": "active", "client_protocols": []string{"chat"},
		"routes": []map[string]any{
			{"provider_id": int64(providerA["id"].(float64)), "upstream_model": "b", "priority": 1, "status": "active"},
		},
	})
	idA := int64(modelA["id"].(float64))
	idB := int64(modelB["id"].(float64))
	enableModel(t, ts, adminCookie, modelA)
	enableModel(t, ts, adminCookie, modelB)
	call(t, ts, userCookie, http.MethodPost, "/tokens", map[string]any{
		"name": "scoped", "model_scope_mode": "allowlist", "allowed_models": []string{name + "-a"},
	})

	res := rawCall(t, ts, userCookie, http.MethodPut, "/routing-policies/self", map[string]any{
		"sort_strategy": "price", "default_model_id": idB,
	})
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 400 || !contains(string(b), "可用范围") {
		t.Fatalf("whitelist %d %s", res.StatusCode, b)
	}

	saved := call(t, ts, userCookie, http.MethodPut, "/routing-policies/self", map[string]any{
		"sort_strategy": "price", "default_model_id": idA,
	})
	if saved["read_only"] == true {
		t.Fatal("user locked their own policy")
	}

	call(t, ts, adminCookie, http.MethodPut, "/routing-policies/global", map[string]any{
		"sort_strategy": "price", "default_model_id": idB,
	})
	listed := call(t, ts, adminCookie, http.MethodGet, "/routing-policies?page_size=100", nil)
	row := findAccount(t, listed, userID)
	if row["sort_strategy"].(map[string]any)["source"] != "user" {
		t.Fatalf("user override lost %#v", row)
	}

	call(t, ts, adminCookie, http.MethodPut, "/routing-policies/users/"+strconv.FormatInt(userID, 10), map[string]any{
		"sort_strategy": nil, "default_model_id": nil,
	})
	listed = call(t, ts, adminCookie, http.MethodGet, "/routing-policies?page_size=100", nil)
	row = findAccount(t, listed, userID)
	model := row["default_model"].(map[string]any)
	if model["source"] != "global" || int64(model["id"].(float64)) != idB {
		t.Fatalf("inherit %#v", model)
	}
	call(t, ts, adminCookie, http.MethodPut, "/routing-policies/users/"+strconv.FormatInt(userID, 10), map[string]any{
		"sort_strategy": "price", "default_model_id": idA,
	})
	res = rawCall(t, ts, userCookie, http.MethodPut, "/routing-policies/self", map[string]any{
		"sort_strategy": "price", "default_model_id": idA,
	})
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Fatalf("admin lock %d", res.StatusCode)
	}

	audits := call(t, ts, adminCookie, http.MethodGet, "/audit-logs?page_size=30", nil)
	found := false
	for _, item := range audits["items"].([]any) {
		if item.(map[string]any)["action"] == "routing_policy.update" {
			found = true
		}
	}
	if !found {
		t.Fatal("missing routing audit")
	}

	resolved, err := pg.ResolveModel(ctx, name+"-a")
	if err != nil {
		t.Fatal(err)
	}
	if len(resolved.Routes) != 2 {
		t.Fatal(len(resolved.Routes))
	}
	expensive := resolved.Routes[0].ID
	cheap := resolved.Routes[1].ID
	if _, err := pg.Pool().Exec(ctx, `INSERT INTO route_upstream_costs (model_route_id, input_cost) VALUES ($1, 9), ($2, 1)`, expensive, cheap); err != nil {
		t.Fatal(err)
	}
	resolved, err = pg.ResolveModel(ctx, name+"-a")
	if err != nil {
		t.Fatal(err)
	}
	if store.OrderRoutes(resolved.Routes, "price") != "price" || resolved.Routes[0].ID != cheap {
		t.Fatalf("ordered %d want %d", resolved.Routes[0].ID, cheap)
	}
}

func enableModel(t *testing.T, ts *httptest.Server, cookie string, model map[string]any) {
	t.Helper()
	id := int64(model["id"].(float64))
	call(t, ts, cookie, http.MethodPost, "/models/"+strconv.FormatInt(id, 10)+"/prices", map[string]any{
		"input_price": 1, "output_price": 2, "effective_from": time.Now().UTC().Format(time.RFC3339),
	})
	model["status"] = "active"
	call(t, ts, cookie, http.MethodPut, "/models/"+strconv.FormatInt(id, 10), model)
}

func findAccount(t *testing.T, listed map[string]any, id int64) map[string]any {
	t.Helper()
	for _, item := range listed["users"].([]any) {
		row := item.(map[string]any)
		if int64(row["user_id"].(float64)) == id {
			return row
		}
	}
	t.Fatalf("account %d missing", id)
	return nil
}

func contains(s, part string) bool {
	return len(s) >= len(part) && (s == part || len(part) == 0 || (len(s) > 0 && (indexOf(s, part) >= 0)))
}

func indexOf(s, part string) int {
	for i := 0; i+len(part) <= len(s); i++ {
		if s[i:i+len(part)] == part {
			return i
		}
	}
	return -1
}
