package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"aihub/internal/cryptox"
	"aihub/internal/store"

	"github.com/go-chi/chi/v5"
	"golang.org/x/crypto/bcrypt"
)

func TestProviderTimeoutBounds(t *testing.T) {
	body := []byte(`{"name":"n","base_url":"http://127.0.0.1","protocol_family":"openai","timeout_total_s":601}`)
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	if _, ok := decodeProvider(rec, req); ok || rec.Code != 400 {
		t.Fatalf("status %d ok %v body %s", rec.Code, ok, rec.Body.String())
	}
}

func TestAdminPhase2Database(t *testing.T) {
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
	secret := "phase2-test-secret"
	api := New(pg, secret, "http://127.0.0.1:8080", "0.2.0", func(context.Context) error { return nil }, nil)
	r := chi.NewRouter()
	api.Routes(r)
	ts := httptest.NewServer(r)
	t.Cleanup(ts.Close)
	cookie := sign(secret, 1, "admin", "admin", time.Now().Add(time.Hour))
	var adminCount int
	if err := pg.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM admin_users WHERE username='admin'`).Scan(&adminCount); err != nil {
		t.Fatal(err)
	}
	if adminCount == 0 {
		hash, err := bcrypt.GenerateFromPassword([]byte("admin123"), bcrypt.DefaultCost)
		if err != nil {
			t.Fatal(err)
		}
		if err := pg.CreateAdmin(ctx, "admin", string(hash)); err != nil {
			t.Fatal(err)
		}
	}

	name := "zz-phase2-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	t.Cleanup(func() {
		_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM tokens WHERE name='scoped' AND user_id=(SELECT id FROM admin_users WHERE username='admin')`)
		_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM models WHERE alias=$1`, name)
		_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM providers WHERE name=$1`, name)
	})

	token := call(t, ts, cookie, http.MethodPost, "/tokens", map[string]any{
		"name": "scoped", "model_scope_mode": "allowlist", "allowed_models": []string{},
	})
	if token["plaintext"] == nil || token["plaintext"] == "" {
		t.Fatal("plaintext missing")
	}
	if token["model_scope_mode"] != "allowlist" {
		t.Fatalf("scope %v", token["model_scope_mode"])
	}

	endpoint := call(t, ts, cookie, http.MethodGet, "/gateway-endpoint", nil)
	old := rawCall(t, ts, cookie, http.MethodGet, "/endpoint", nil)
	old.Body.Close()
	if old.StatusCode != http.StatusNotFound {
		t.Fatalf("old endpoint path %d", old.StatusCode)
	}
	if endpoint["source"] != "config" || endpoint["base_url"] != "http://127.0.0.1:8080" {
		t.Fatalf("%#v", endpoint)
	}

	provider := call(t, ts, cookie, http.MethodPost, "/providers", map[string]any{
		"name": name, "protocol_family": "openai", "base_url": "http://127.0.0.1:9",
		"upstream_key": "secret-value", "supported_endpoints": []string{"chat"},
		"timeout_first_byte_s": 30, "timeout_idle_s": 60, "timeout_total_s": 300, "status": "active",
	})
	if int(provider["timeout_first_byte_s"].(float64)) != 30 {
		t.Fatalf("seconds %v", provider["timeout_first_byte_s"])
	}
	if _, ok := provider["upstream_key"]; ok {
		t.Fatal("upstream key leaked")
	}
	provid := int64(provider["id"].(float64))

	model := call(t, ts, cookie, http.MethodPost, "/models", map[string]any{
		"alias": name, "status": "active", "client_protocols": []string{"chat"},
		"routes": []map[string]any{{"provider_id": provid, "upstream_model": "m", "priority": 10, "status": "active"}},
	})
	mid := int64(model["id"].(float64))
	now := time.Now().UTC().Format(time.RFC3339)
	later := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	call(t, ts, cookie, http.MethodPost, "/models/"+strconv.FormatInt(mid, 10)+"/prices", map[string]any{
		"input_price": 1, "output_price": 2, "effective_from": now,
	})
	res := rawCall(t, ts, cookie, http.MethodPost, "/models/"+strconv.FormatInt(mid, 10)+"/prices", map[string]any{
		"input_price": 3, "output_price": 4, "effective_from": later,
	})
	defer res.Body.Close()
	if res.StatusCode != 409 {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("overlap %d %s", res.StatusCode, b)
	}

	listed := call(t, ts, cookie, http.MethodGet, "/tokens?page_size=100", nil)
	items, _ := listed["items"].([]any)
	foundToken := false
	for _, item := range items {
		if item.(map[string]any)["name"] == "scoped" {
			foundToken = true
		}
	}
	if !foundToken {
		t.Fatalf("tokens %#v", listed)
	}
	audits := call(t, ts, cookie, http.MethodGet, "/audit-logs?page_size=20", nil)
	found := false
	for _, item := range audits["items"].([]any) {
		row := item.(map[string]any)
		if row["action"] == "price.create" && row["result"] == "error" {
			found = true
		}
	}
	if !found {
		t.Fatal("missing failed price audit")
	}

	archivedModel := call(t, ts, cookie, http.MethodDelete, "/models/"+strconv.FormatInt(mid, 10), nil)
	if archivedModel["status"] != "archived" {
		t.Fatalf("model archive %#v", archivedModel)
	}
	var modelStatus string
	if err := pg.Pool().QueryRow(ctx, `SELECT status FROM models WHERE id=$1`, mid).Scan(&modelStatus); err != nil || modelStatus != "archived" {
		t.Fatalf("model row %s %v", modelStatus, err)
	}
	archivedProvider := call(t, ts, cookie, http.MethodDelete, "/providers/"+strconv.FormatInt(provid, 10), nil)
	if archivedProvider["status"] != "archived" {
		t.Fatalf("provider archive %#v", archivedProvider)
	}
	var providerStatus string
	if err := pg.Pool().QueryRow(ctx, `SELECT status FROM providers WHERE id=$1`, provid).Scan(&providerStatus); err != nil || providerStatus != "archived" {
		t.Fatalf("provider row %s %v", providerStatus, err)
	}
}

func call(t *testing.T, ts *httptest.Server, cookie, method, path string, body any) map[string]any {
	t.Helper()
	res := rawCall(t, ts, cookie, method, path, body)
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode >= 300 {
		t.Fatalf("%s %s %d %s", method, path, res.StatusCode, raw)
	}
	var wrap struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &wrap); err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(wrap.Data, &obj); err != nil {
		t.Fatalf("%s %s", path, wrap.Data)
	}
	return obj
}

func rawCall(t *testing.T, ts *httptest.Server, cookie, method, path string, body any) *http.Response {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req, err := http.NewRequest(method, ts.URL+path, &buf)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.AddCookie(&http.Cookie{Name: cookieName, Value: cookie})
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestUserRoleBlocksAdminAPI(t *testing.T) {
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
	hash, err := bcrypt.GenerateFromPassword([]byte("user123"), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := pg.CreateAdmin(ctx, "user", string(hash)); err != nil {
		t.Fatal(err)
	}
	secret := "phase2-test-secret"
	api := New(pg, secret, "http://127.0.0.1:8080", "0.2.0", func(context.Context) error { return nil }, nil)
	r := chi.NewRouter()
	api.Routes(r)
	ts := httptest.NewServer(r)
	t.Cleanup(ts.Close)
	cookie := sign(secret, 2, "user", "user", time.Now().Add(time.Hour))
	res := rawCall(t, ts, cookie, http.MethodGet, "/providers", nil)
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("providers %d", res.StatusCode)
	}
	res = rawCall(t, ts, cookie, http.MethodGet, "/overview", nil)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("overview %d", res.StatusCode)
	}
}
