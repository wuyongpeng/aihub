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

func TestAccountSpendLimitsCanBeUpdated(t *testing.T) {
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
	name := "zz-spend-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	var id int64
	if err := pg.Pool().QueryRow(ctx, `
		INSERT INTO admin_users (username, password_hash, role, status)
		VALUES ($1, 'x', 'user', 'active') RETURNING id
	`, name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM admin_users WHERE id=$1`, id)
	})

	secret := "spend-test-secret"
	api := New(pg, secret, "http://127.0.0.1:8080", "test", func(context.Context) error { return nil }, nil)
	r := chi.NewRouter()
	api.Routes(r)
	ts := httptest.NewServer(r)
	t.Cleanup(ts.Close)
	cookie := sign(secret, 1, "admin", "admin", time.Now().Add(time.Hour))

	items := call(t, ts, cookie, http.MethodGet, "/accounts", nil)["items"].([]any)
	var found map[string]any
	for _, raw := range items {
		row := raw.(map[string]any)
		if int64(row["id"].(float64)) == id {
			found = row
		}
	}
	if found == nil {
		t.Fatal("account missing")
	}
	if found["daily_spend_limit"] != 0.5 || found["total_spend_limit"] != 1.0 {
		t.Fatalf("defaults %v", found)
	}

	updated := call(t, ts, cookie, http.MethodPut, "/accounts/"+strconv.FormatInt(id, 10), map[string]any{
		"status": "active", "rpm_limit": 0, "tpm_limit": 0, "concurrency_limit": 0,
		"daily_spend_limit": 2, "total_spend_limit": 8,
	})
	if updated["daily_spend_limit"] != 2.0 || updated["total_spend_limit"] != 8.0 {
		t.Fatalf("updated %v", updated)
	}
}
