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

	"aihub/internal/auth"
	"aihub/internal/breaker"
	"aihub/internal/cryptox"
	"aihub/internal/gateway"
	"aihub/internal/ratelimit"
	"aihub/internal/store"
	"aihub/internal/usage"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"
)

func TestTracePermissionAndHiddenFields(t *testing.T) {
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
	ownerName := "zz-trace-owner-" + stamp
	otherName := "zz-trace-other-" + stamp
	hash, err := bcrypt.GenerateFromPassword([]byte("trace-pass"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pg.RegisterUser(ctx, ownerName, string(hash)); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.RegisterUser(ctx, otherName, string(hash)); err != nil {
		t.Fatal(err)
	}
	ownerID, err := pg.AccountID(ctx, ownerName)
	if err != nil {
		t.Fatal(err)
	}
	otherID, err := pg.AccountID(ctx, otherName)
	if err != nil {
		t.Fatal(err)
	}

	secret := "trace-test-secret"
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	lim := ratelimit.New(rdb, "aigw:", time.Minute, 2*time.Minute, time.Minute, nil)
	rec := usage.NewRecorder(pg, 100, 10, 20*time.Millisecond, nil)
	t.Cleanup(func() {
		sh, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = rec.Shutdown(sh)
	})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"error":"upstream boom"}`))
	}))
	t.Cleanup(up.Close)

	gw := gateway.New(pg, lim, breaker.New(rdb, "aigw:", 100, time.Minute, time.Hour, nil), rec, nil, nil, time.Hour, 0, 1<<20, false)
	api := New(pg, secret, "http://127.0.0.1:8080", "0.2.0", func(context.Context) error { return nil }, gw)
	api.SetObserve(lim, 0.30, 0.10, "../../trace_messages.yaml")
	root := chi.NewRouter()
	gw.Routes(root)
	api.Routes(root)
	ts := httptest.NewServer(root)
	t.Cleanup(ts.Close)

	adminCookie := sign(secret, 1, "admin", "admin", time.Now().Add(time.Hour))
	ownerCookie := sign(secret, ownerID, ownerName, "user", time.Now().Add(time.Hour))
	otherCookie := sign(secret, otherID, otherName, "user", time.Now().Add(time.Hour))

	modelName := "zz-trace-model-" + stamp
	providerName := "DeepSeek-" + stamp
	provider := call(t, ts, adminCookie, http.MethodPost, "/providers", map[string]any{
		"name": providerName, "protocol_family": "openai", "base_url": up.URL,
		"upstream_key": "sk-secret-trace", "supported_endpoints": []string{"chat"}, "status": "active",
	})
	model := call(t, ts, adminCookie, http.MethodPost, "/models", map[string]any{
		"alias": modelName, "status": "disabled", "client_protocols": []string{"chat"},
		"routes": []map[string]any{{
			"provider_id": int64(provider["id"].(float64)), "upstream_model": "deepseek-chat-very-long-upstream-name", "priority": 1, "status": "active",
		}},
	})
	enableModel(t, ts, adminCookie, model)
	plain, prefix, keyHash, err := auth.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pg.InsertTokenFull(ctx, ownerID, "trace-token", prefix, keyHash, "all", nil, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cctx := context.Background()
		_, _ = pg.Pool().Exec(cctx, `DELETE FROM request_traces WHERE request_id LIKE $1`, "zz-trace-%"+stamp)
		_, _ = pg.Pool().Exec(cctx, `DELETE FROM usage_records WHERE request_id LIKE $1`, "zz-trace-%"+stamp)
		_, _ = pg.Pool().Exec(cctx, `DELETE FROM tokens WHERE user_id=$1`, ownerID)
		_, _ = pg.Pool().Exec(cctx, `DELETE FROM models WHERE alias=$1`, modelName)
		_, _ = pg.Pool().Exec(cctx, `DELETE FROM providers WHERE name=$1`, providerName)
		_, _ = pg.Pool().Exec(cctx, `DELETE FROM admin_users WHERE username=$1 OR username=$2`, ownerName, otherName)
	})

	reqID := "zz-trace-" + stamp
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/chat/completions", strings.NewReader(`{"model":"`+modelName+`","messages":[]}`))
	req.Header.Set("Authorization", "Bearer "+plain)
	req.Header.Set("X-Request-Id", reqID)
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.Header.Get("X-Trace-Url") != "/trace/"+reqID {
		t.Fatalf("header %s body %s", res.Header.Get("X-Trace-Url"), raw)
	}

	var traceRaw []byte
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		got := rawCall(t, ts, ownerCookie, http.MethodGet, "/traces/"+reqID, nil)
		traceRaw, _ = io.ReadAll(got.Body)
		got.Body.Close()
		if got.StatusCode == 200 {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !strings.Contains(string(traceRaw), "连接上游") {
		t.Fatalf("trace %s", traceRaw)
	}
	var wrap struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(traceRaw, &wrap); err != nil {
		t.Fatal(err)
	}
	for _, key := range catalogJSONKeys(traceRaw) {
		switch key {
		case "cost", "input_cost", "output_cost", "upstream_key", "base_url", "upstream_error", "upstream_error_summary":
			t.Fatalf("leaked key %s in %s", key, traceRaw)
		}
	}
	if !strings.Contains(string(traceRaw), providerName) || !strings.Contains(string(traceRaw), "deepseek-chat-very-long-upstream-name") {
		t.Fatalf("provider hidden: %s", traceRaw)
	}
	if strings.Contains(string(traceRaw), "sk-secret-trace") || strings.Contains(string(traceRaw), up.URL) || strings.Contains(string(traceRaw), "upstream boom") {
		t.Fatalf("upstream secret leaked: %s", traceRaw)
	}
	stages, _ := wrap.Data["stages"].([]any)
	if len(stages) != 9 {
		t.Fatalf("stages %d %s", len(stages), traceRaw)
	}

	foreign := rawCall(t, ts, otherCookie, http.MethodGet, "/traces/"+reqID, nil)
	foreign.Body.Close()
	if foreign.StatusCode != http.StatusNotFound {
		t.Fatalf("foreign %d", foreign.StatusCode)
	}
	missing := rawCall(t, ts, ownerCookie, http.MethodGet, "/traces/missing-"+stamp, nil)
	missing.Body.Close()
	if missing.StatusCode != http.StatusNotFound {
		t.Fatalf("missing %d", missing.StatusCode)
	}

	limits := rawCall(t, ts, otherCookie, http.MethodGet, "/rate-limits?account_id="+strconv.FormatInt(ownerID, 10), nil)
	limits.Body.Close()
	if limits.StatusCode != http.StatusNotFound {
		t.Fatalf("rate limit scope %d", limits.StatusCode)
	}
	own := call(t, ts, ownerCookie, http.MethodGet, "/rate-limits", nil)
	items, _ := own["items"].([]any)
	if len(items) != 4 {
		t.Fatalf("limits %#v", own)
	}
}

func TestTraceOverwriteGuard(t *testing.T) {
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
	hash, err := bcrypt.GenerateFromPassword([]byte("guard-pass"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, name := range []string{"zz-guard-a-" + stamp, "zz-guard-b-" + stamp} {
		if _, err := pg.RegisterUser(ctx, name, string(hash)); err != nil {
			t.Fatal(err)
		}
		id, err := pg.AccountID(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	t.Cleanup(func() {
		cctx := context.Background()
		_, _ = pg.Pool().Exec(cctx, `DELETE FROM request_traces WHERE request_id LIKE $1`, "zz-guard-%"+stamp)
		_, _ = pg.Pool().Exec(cctx, `DELETE FROM admin_users WHERE username LIKE $1`, "zz-guard-%"+stamp)
	})
	owner, other := ids[0], ids[1]
	row := func(requestID string, userID *int64, provider string) usage.Record {
		return usage.Record{RequestID: requestID, CreatedAt: time.Now(), Trace: &usage.TraceDoc{
			RequestID: requestID, UserID: userID, Status: "success", Provider: provider, CreatedAt: time.Now(),
		}}
	}
	write := func(r usage.Record) {
		if err := pg.InsertTraces(ctx, []usage.Record{r}); err != nil {
			t.Fatal(err)
		}
	}

	// 别的账号、以及没有账号的请求，都不能覆盖已有账号的记录。
	id := "zz-guard-owned-" + stamp
	write(row(id, &owner, "owner"))
	write(row(id, &other, "attacker"))
	write(row(id, nil, "anonymous"))
	got, err := pg.GetTrace(ctx, id)
	if err != nil || got.Provider != "owner" || got.UserID == nil || *got.UserID != owner {
		t.Fatalf("owned trace overwritten: %+v err %v", got, err)
	}

	// 无账号的失败记录先占了 ID，本人之后的请求可以认领它。
	id = "zz-guard-anon-" + stamp
	write(row(id, nil, "anonymous"))
	write(row(id, &owner, "owner"))
	got, err = pg.GetTrace(ctx, id)
	if err != nil || got.Provider != "owner" || got.UserID == nil || *got.UserID != owner {
		t.Fatalf("anonymous trace could not be claimed: %+v err %v", got, err)
	}

	// 本人可以更新自己的记录。
	write(row(id, &owner, "owner-again"))
	got, err = pg.GetTrace(ctx, id)
	if err != nil || got.Provider != "owner-again" {
		t.Fatalf("owner update rejected: %+v err %v", got, err)
	}
}

