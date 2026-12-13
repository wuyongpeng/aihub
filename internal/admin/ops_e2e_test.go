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

func TestOpsScopeAndAggregates(t *testing.T) {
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
	ownerName := "zz-ops-owner-" + stamp
	otherName := "zz-ops-other-" + stamp
	hash, err := bcrypt.GenerateFromPassword([]byte("ops-pass"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pg.RegisterUser(ctx, ownerName, string(hash)); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.RegisterUser(ctx, otherName, string(hash)); err != nil {
		t.Fatal(err)
	}
	ownerID, _ := pg.AccountID(ctx, ownerName)
	otherID, _ := pg.AccountID(ctx, otherName)
	providerName := "zz-ops-provider-" + stamp
	var providerID int64
	if err := pg.Pool().QueryRow(ctx, `
		INSERT INTO providers (name, slug, protocol_family, base_url, upstream_key_enc, status)
		VALUES ($1, $1, 'openai', 'http://127.0.0.1:9', '\x00', 'active') RETURNING id
	`, providerName).Scan(&providerID); err != nil {
		t.Fatal(err)
	}
	endID, err := pg.UpsertEndUser(ctx, ownerID, "ext-"+stamp)
	if err != nil {
		t.Fatal(err)
	}
	sessionID := "sess-" + stamp
	if err := pg.UpsertSession(ctx, ownerID, &endID, sessionID); err != nil {
		t.Fatal(err)
	}
	var sessPK int64
	if err := pg.Pool().QueryRow(ctx, `SELECT id FROM sessions WHERE user_id=$1 AND external_session_id=$2`, ownerID, sessionID).Scan(&sessPK); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for i, status := range []string{"success", "error"} {
		_, err := pg.Pool().Exec(ctx, `
			INSERT INTO usage_records (request_id, protocol, user_id, session_id, model_alias, provider, provider_id, upstream_model, is_stream, status, total_tokens, total_duration_ms, upstream_ttft_ms, cost, created_at)
			VALUES ($1, 'chat', $2, $3, 'm', $4, $5, 'up-model', false, $6, 3, 20, 8, 0.1, $7)
		`, "zz-ops-"+stamp+"-"+strconv.Itoa(i), ownerID, sessionID, providerName, providerID, status, now)
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		cctx := context.Background()
		_, _ = pg.Pool().Exec(cctx, `DELETE FROM usage_records WHERE request_id LIKE $1`, "zz-ops-"+stamp+"%")
		_, _ = pg.Pool().Exec(cctx, `DELETE FROM sessions WHERE user_id=$1`, ownerID)
		_, _ = pg.Pool().Exec(cctx, `DELETE FROM end_users WHERE user_id=$1`, ownerID)
		_, _ = pg.Pool().Exec(cctx, `DELETE FROM providers WHERE id=$1`, providerID)
		_, _ = pg.Pool().Exec(cctx, `DELETE FROM admin_users WHERE username=$1 OR username=$2`, ownerName, otherName)
	})

	secret := "ops-secret"
	api := New(pg, secret, "http://127.0.0.1:8080", "0.2.0", func(context.Context) error { return nil }, nil)
	r := chi.NewRouter()
	api.Routes(r)
	ts := httptest.NewServer(r)
	t.Cleanup(ts.Close)
	ownerCookie := sign(secret, ownerID, ownerName, "user", time.Now().Add(time.Hour))
	otherCookie := sign(secret, otherID, otherName, "user", time.Now().Add(time.Hour))

	adminCookie := sign(secret, 1, "admin", "admin", time.Now().Add(time.Hour))
	modelName := "zz-ops-model-" + stamp
	model := call(t, ts, adminCookie, http.MethodPost, "/models", map[string]any{
		"alias": modelName, "display_name": modelName, "status": "disabled", "client_protocols": []string{"chat"},
		"routes": []map[string]any{{"provider_id": providerID, "upstream_model": "up-model", "priority": 1, "status": "active"}},
	})
	modelID := int64(model["id"].(float64))
	if _, err := pg.Pool().Exec(ctx, `UPDATE usage_records SET model_id=$1, model_alias=$2 WHERE request_id LIKE $3`, modelID, modelName, "zz-ops-"+stamp+"%"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM models WHERE id=$1`, modelID)
	})
	catalog := call(t, ts, ownerCookie, http.MethodGet, "/catalog/models?status=all&q="+modelName, nil)
	items, _ := catalog["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("catalog %#v", catalog)
	}
	prices, _ := items[0].(map[string]any)["provider_prices"].([]any)
	if len(prices) != 1 {
		t.Fatalf("prices %#v", items[0])
	}
	found := prices[0].(map[string]any)
	var requests, errors int64
	if err := pg.Pool().QueryRow(ctx, `
		SELECT COUNT(*), COUNT(*) FILTER (WHERE status <> 'success')
		FROM usage_records WHERE model_id=$1 AND provider_id=$2 AND created_at >= now() - interval '24 hours'
	`, modelID, providerID).Scan(&requests, &errors); err != nil {
		t.Fatal(err)
	}
	if int64(found["requests"].(float64)) != requests {
		t.Fatalf("quality %#v db %d", found, requests)
	}
	if requests > 0 && found["error_rate"].(float64) != float64(errors)/float64(requests) {
		t.Fatalf("error rate %#v db %d/%d", found, errors, requests)
	}
	rawHealth, _ := json.Marshal(catalog)
	for _, key := range []string{"base_url", "upstream_key", "input_cost", "output_cost", "provider_id"} {
		if containsKey(rawHealth, key) {
			t.Fatalf("catalog leaked %s: %s", key, rawHealth)
		}
	}
	gone := rawCall(t, ts, ownerCookie, http.MethodGet, "/provider-health?window=24h", nil)
	gone.Body.Close()
	if gone.StatusCode != http.StatusNotFound && gone.StatusCode != http.StatusForbidden {
		t.Fatalf("provider health still mounted %d", gone.StatusCode)
	}

	foreign := rawCall(t, ts, otherCookie, http.MethodGet, "/sessions/"+strconv.FormatInt(sessPK, 10)+"/records", nil)
	foreign.Body.Close()
	if foreign.StatusCode != http.StatusNotFound {
		t.Fatalf("foreign session %d", foreign.StatusCode)
	}
	res := rawCall(t, ts, ownerCookie, http.MethodGet, "/sessions/"+strconv.FormatInt(sessPK, 10)+"/records", nil)
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("session %d %s", res.StatusCode, body)
	}
	var wrap struct {
		Data struct {
			Total int              `json:"total"`
			Items []map[string]any `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &wrap); err != nil {
		t.Fatal(err)
	}
	var logCount int
	if err := pg.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM usage_records WHERE user_id=$1 AND session_id=$2`, ownerID, sessionID).Scan(&logCount); err != nil {
		t.Fatal(err)
	}
	if wrap.Data.Total != logCount || len(wrap.Data.Items) != logCount {
		t.Fatalf("session count %d log %d", wrap.Data.Total, logCount)
	}
	for _, key := range catalogJSONKeys(body) {
		switch key {
		case "cost", "input_cost", "output_cost", "upstream_key", "base_url":
			t.Fatalf("session leaked %s: %s", key, body)
		}
	}
	if !strings.Contains(string(body), providerName) || !strings.Contains(string(body), "up-model") {
		t.Fatalf("session hid provider: %s", body)
	}
	users := rawCall(t, ts, ownerCookie, http.MethodGet, "/end-users", nil)
	userBody, _ := io.ReadAll(users.Body)
	users.Body.Close()
	if users.StatusCode != 200 {
		t.Fatalf("end users %d %s", users.StatusCode, userBody)
	}
	for _, key := range catalogJSONKeys(userBody) {
		if key == "cost" || key == "input_cost" || key == "output_cost" {
			t.Fatalf("end users leaked %s: %s", key, userBody)
		}
	}
	foreignUsers := rawCall(t, ts, otherCookie, http.MethodGet, "/end-users/"+strconv.FormatInt(endID, 10)+"/sessions", nil)
	foreignUsers.Body.Close()
	if foreignUsers.StatusCode != http.StatusNotFound {
		t.Fatalf("foreign end user %d", foreignUsers.StatusCode)
	}
}

func containsKey(raw []byte, key string) bool {
	for _, got := range catalogJSONKeys(raw) {
		if got == key {
			return true
		}
	}
	return false
}
