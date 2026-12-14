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
	"golang.org/x/crypto/bcrypt"
)

// 管理员按令牌预览模型广场时可以用任意账号的令牌；令牌不存在时返回 404。
func TestCatalogPreviewWithAnyToken(t *testing.T) {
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
	userName := "zz-preview-" + stamp
	hash, err := bcrypt.GenerateFromPassword([]byte("preview-pass"), bcrypt.MinCost)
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
	secret := "preview-" + stamp
	api := New(pg, secret, "http://127.0.0.1:8080", "0.2.0", func(context.Context) error { return nil }, nil)
	r := chi.NewRouter()
	api.Routes(r)
	ts := httptest.NewServer(r)
	t.Cleanup(ts.Close)
	adminCookie := sign(secret, 1, "admin", "admin", time.Now().Add(time.Hour))
	userCookie := sign(secret, userID, userName, "user", time.Now().Add(time.Hour))

	token := call(t, ts, userCookie, http.MethodPost, "/tokens", map[string]any{"name": "preview-token"})
	tokenID := int64(token["id"].(float64))
	t.Cleanup(func() {
		_, _ = pg.Pool().Exec(context.Background(), "DELETE FROM tokens WHERE id=$1", tokenID)
		_, _ = pg.Pool().Exec(context.Background(), "DELETE FROM admin_users WHERE username=$1", userName)
	})

	cases := []struct {
		cookie   string
		query    string
		wantCode int
	}{
		{adminCookie, "preview_as_user=1&token_id=" + strconv.FormatInt(tokenID, 10), 200},
		{adminCookie, "token_id=" + strconv.FormatInt(tokenID, 10), 404},
		{userCookie, "token_id=" + strconv.FormatInt(tokenID, 10), 200},
		{adminCookie, "preview_as_user=1&token_id=999999999", 404},
	}
	for _, tc := range cases {
		res := rawCall(t, ts, tc.cookie, http.MethodGet, "/catalog/models?"+tc.query, nil)
		res.Body.Close()
		if res.StatusCode != tc.wantCode {
			t.Fatalf("%s: got %d want %d", tc.query, res.StatusCode, tc.wantCode)
		}
	}
}
