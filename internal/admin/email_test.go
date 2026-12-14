package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"aihub/internal/cryptox"
	"aihub/internal/store"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"
)

type fakeSender struct {
	calls int
	fail  bool
	last  string
	email string
	scene string
}

func (f *fakeSender) SendCode(_ context.Context, toEmail, code, scene string) error {
	f.calls++
	f.email = toEmail
	f.scene = scene
	f.last = code
	if f.fail {
		return errors.New("ses down")
	}
	return nil
}

func emailTestAPI(t *testing.T, sender *fakeSender) (*API, http.Handler, *store.PG) {
	t.Helper()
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
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	api := New(pg, "email-test-secret", "http://127.0.0.1:8080", "test", func(context.Context) error { return nil }, nil)
	api.SetEmailLogin(rdb, "aigw:", sender, EmailLoginConfig{})
	r := chi.NewRouter()
	api.Routes(r)
	return api, r, pg
}

func postJSON(t *testing.T, h http.Handler, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "203.0.113.8:1234"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeData(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var payload struct {
		Data  map[string]any `json:"data"`
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("json: %v body %s", err, rec.Body.String())
	}
	if rec.Code >= 400 {
		return map[string]any{"code": payload.Error.Code, "message": payload.Error.Message}
	}
	return payload.Data
}

func TestEmailCodeRateLimitAndSendFailure(t *testing.T) {
	sender := &fakeSender{}
	_, h, _ := emailTestAPI(t, sender)
	email := fmt.Sprintf("rate-%d@example.com", time.Now().UnixNano())

	first := postJSON(t, h, "/email/send-code", map[string]string{"email": email, "scene": "login"})
	if first.Code != http.StatusOK {
		t.Fatalf("first send %d %s", first.Code, first.Body.String())
	}
	second := postJSON(t, h, "/email/send-code", map[string]string{"email": email, "scene": "login"})
	if second.Code != http.StatusTooManyRequests {
		t.Fatalf("second send %d %s", second.Code, second.Body.String())
	}
	got := decodeData(t, second)
	if got["code"] != "rate_limited" {
		t.Fatalf("code %v", got)
	}

	failing := &fakeSender{fail: true}
	_, h2, _ := emailTestAPI(t, failing)
	failEmail := fmt.Sprintf("fail-%d@example.com", time.Now().UnixNano())
	failed := postJSON(t, h2, "/email/send-code", map[string]string{"email": failEmail, "scene": "login"})
	if failed.Code != http.StatusBadGateway {
		t.Fatalf("ses failure %d %s", failed.Code, failed.Body.String())
	}
	failing.fail = false
	retry := postJSON(t, h2, "/email/send-code", map[string]string{"email": failEmail, "scene": "login"})
	if retry.Code != http.StatusOK {
		t.Fatalf("retry after ses failure %d %s", retry.Code, retry.Body.String())
	}
}

func TestEmailCodeAttemptsAndSingleUse(t *testing.T) {
	sender := &fakeSender{}
	_, h, _ := emailTestAPI(t, sender)
	email := fmt.Sprintf("once-%d@example.com", time.Now().UnixNano())
	if rec := postJSON(t, h, "/email/send-code", map[string]string{"email": email, "scene": "login"}); rec.Code != http.StatusOK {
		t.Fatalf("send %d %s", rec.Code, rec.Body.String())
	}
	for i := 0; i < 5; i++ {
		rec := postJSON(t, h, "/email/login", map[string]string{"email": email, "code": "000000"})
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("attempt %d status %d %s", i+1, rec.Code, rec.Body.String())
		}
	}
	locked := postJSON(t, h, "/email/login", map[string]string{"email": email, "code": sender.last})
	msg := decodeData(t, locked)["message"]
	if locked.Code != http.StatusBadRequest || msg != "验证码已失效，请重新获取" {
		t.Fatalf("locked %d %v", locked.Code, msg)
	}

	email2 := fmt.Sprintf("used-%d@example.com", time.Now().UnixNano())
	if rec := postJSON(t, h, "/email/send-code", map[string]string{"email": email2, "scene": "login"}); rec.Code != http.StatusOK {
		t.Fatalf("send %d %s", rec.Code, rec.Body.String())
	}
	ok := postJSON(t, h, "/email/login", map[string]string{"email": email2, "code": sender.last})
	if ok.Code != http.StatusOK {
		t.Fatalf("login %d %s", ok.Code, ok.Body.String())
	}
	again := postJSON(t, h, "/email/login", map[string]string{"email": email2, "code": sender.last})
	if again.Code != http.StatusBadRequest || decodeData(t, again)["message"] != "验证码不存在或已过期" {
		t.Fatalf("reuse %d %s", again.Code, again.Body.String())
	}
}

func TestEmailLoginCreatesUserAndRejectsDisabled(t *testing.T) {
	sender := &fakeSender{}
	_, h, pg := emailTestAPI(t, sender)
	email := fmt.Sprintf("New.User-%d@Example.com", time.Now().UnixNano())
	if rec := postJSON(t, h, "/email/send-code", map[string]string{"email": email, "scene": "login"}); rec.Code != http.StatusOK {
		t.Fatalf("send %d %s", rec.Code, rec.Body.String())
	}
	login := postJSON(t, h, "/email/login", map[string]string{"email": email, "code": sender.last})
	if login.Code != http.StatusOK {
		t.Fatalf("login %d %s", login.Code, login.Body.String())
	}
	if login.Result().Cookies()[0].Name != "aigw_session" {
		t.Fatalf("cookie %v", login.Result().Cookies())
	}
	data := decodeData(t, login)
	if data["role"] != "user" {
		t.Fatalf("role %v", data)
	}
	acc, err := pg.AccountByEmail(context.Background(), email)
	if err != nil {
		t.Fatal(err)
	}
	if acc.Role != "user" || acc.Username != data["username"] {
		t.Fatalf("account %+v", acc)
	}
	var stored string
	if err := pg.Pool().QueryRow(context.Background(), `SELECT email FROM admin_users WHERE id=$1`, acc.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != normalizeMust(email) {
		t.Fatalf("stored email %s", stored)
	}
	req := httptest.NewRequest(http.MethodGet, "/me", nil)
	req.AddCookie(login.Result().Cookies()[0])
	me := httptest.NewRecorder()
	h.ServeHTTP(me, req)
	if me.Code != http.StatusOK {
		t.Fatalf("me %d %s", me.Code, me.Body.String())
	}
	info := decodeData(t, me)
	if info["email"] != normalizeMust(email) {
		t.Fatalf("me email %v", info)
	}
	if info["daily_spend_limit"] != 0.5 || info["total_spend_limit"] != 1.0 || info["currency"] != "CNY" {
		t.Fatalf("me quota %v", info)
	}
}

func normalizeMust(email string) string {
	got, ok := normalizeEmail(email)
	if !ok {
		return email
	}
	return got
}

func TestExistingAndDisabledEmailLogin(t *testing.T) {
	sender := &fakeSender{}
	_, h, pg := emailTestAPI(t, sender)
	ctx := context.Background()
	email := fmt.Sprintf("exists-%d@example.com", time.Now().UnixNano())
	hash, err := bcrypt.GenerateFromPassword([]byte("password1"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	username := fmt.Sprintf("exist%d", time.Now().UnixNano()%100000000)
	if _, err := pg.CreateEmailUser(ctx, username, email, string(hash)); err != nil {
		t.Fatal(err)
	}
	if rec := postJSON(t, h, "/email/send-code", map[string]string{"email": email, "scene": "login"}); rec.Code != http.StatusOK {
		t.Fatalf("send %d %s", rec.Code, rec.Body.String())
	}
	login := postJSON(t, h, "/email/login", map[string]string{"email": email, "code": sender.last})
	if login.Code != http.StatusOK {
		t.Fatalf("login %d %s", login.Code, login.Body.String())
	}
	if decodeData(t, login)["username"] != username {
		t.Fatalf("username changed %s", login.Body.String())
	}
	var n int
	if err := pg.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM admin_users WHERE lower(email)=lower($1)`, email).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("created extra user %d", n)
	}

	disabledEmail := fmt.Sprintf("disabled-%d@example.com", time.Now().UnixNano())
	id, err := pg.CreateEmailUser(ctx, fmt.Sprintf("dis%d", time.Now().UnixNano()%100000000), disabledEmail, string(hash))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Pool().Exec(ctx, `UPDATE admin_users SET status='disabled' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if rec := postJSON(t, h, "/email/send-code", map[string]string{"email": disabledEmail, "scene": "login"}); rec.Code != http.StatusOK {
		t.Fatalf("disabled send %d %s", rec.Code, rec.Body.String())
	}
	denied := postJSON(t, h, "/email/login", map[string]string{"email": disabledEmail, "code": sender.last})
	if denied.Code != http.StatusForbidden || decodeData(t, denied)["message"] != "账号已被禁用" {
		t.Fatalf("disabled %d %s", denied.Code, denied.Body.String())
	}
	if len(denied.Result().Cookies()) != 0 {
		t.Fatalf("disabled set cookie")
	}
}

func TestResetPasswordAntiEnumerationAndLogin(t *testing.T) {
	sender := &fakeSender{}
	_, h, pg := emailTestAPI(t, sender)
	ctx := context.Background()
	unknown := fmt.Sprintf("missing-%d@example.com", time.Now().UnixNano())
	missing := postJSON(t, h, "/email/send-code", map[string]string{"email": unknown, "scene": "reset_password"})
	if missing.Code != http.StatusOK || sender.calls != 0 {
		t.Fatalf("unknown reset send %d calls %d %s", missing.Code, sender.calls, missing.Body.String())
	}
	knownEmail := fmt.Sprintf("reset-%d@example.com", time.Now().UnixNano())
	hash, err := bcrypt.GenerateFromPassword([]byte("old-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	username := fmt.Sprintf("rst%d", time.Now().UnixNano()%100000000)
	if _, err := pg.CreateEmailUser(ctx, username, knownEmail, string(hash)); err != nil {
		t.Fatal(err)
	}
	sent := postJSON(t, h, "/email/send-code", map[string]string{"email": knownEmail, "scene": "reset_password"})
	if sent.Code != http.StatusOK || sender.calls != 1 {
		t.Fatalf("known reset send %d calls %d %s", sent.Code, sender.calls, sent.Body.String())
	}
	if missing.Body.String() != sent.Body.String() {
		t.Fatalf("responses differ\n%s\n%s", missing.Body.String(), sent.Body.String())
	}
	reset := postJSON(t, h, "/password/reset", map[string]string{
		"email": knownEmail, "code": sender.last, "new_password": "new-password",
	})
	if reset.Code != http.StatusOK {
		t.Fatalf("reset %d %s", reset.Code, reset.Body.String())
	}
	login := postJSON(t, h, "/login", map[string]string{"username": username, "password": "new-password"})
	if login.Code != http.StatusOK {
		t.Fatalf("password login %d %s", login.Code, login.Body.String())
	}
}

func TestSendCodeWithoutSES(t *testing.T) {
	sender := &fakeSender{}
	api, h, pg := emailTestAPI(t, sender)
	api.sender = nil
	rec := postJSON(t, h, "/email/send-code", map[string]string{"email": "nobody@example.com", "scene": "login"})
	if rec.Code != http.StatusServiceUnavailable || decodeData(t, rec)["message"] != "邮件服务未配置" {
		t.Fatalf("unconfigured %d %s", rec.Code, rec.Body.String())
	}
	hash, err := bcrypt.GenerateFromPassword([]byte("password1"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	username := fmt.Sprintf("pw%d", time.Now().UnixNano()%100000000)
	if err := pg.CreateAdmin(context.Background(), username, string(hash)); err != nil {
		t.Fatal(err)
	}
	login := postJSON(t, h, "/login", map[string]string{"username": username, "password": "password1"})
	if login.Code != http.StatusOK {
		t.Fatalf("password login %d %s", login.Code, login.Body.String())
	}
}
