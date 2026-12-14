package admin

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	mailer "aihub/internal/mail"
	"aihub/internal/store"

	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"
)

var emailCodePattern = regexp.MustCompile(`^\d{6}$`)

// EmailLoginConfig 控制验证码有效期、发送间隔和校验次数。
type EmailLoginConfig struct {
	ExpireMinutes    int
	RateLimitSeconds int
	MaxPerHour       int
	MaxAttempts      int
}

func (c EmailLoginConfig) withDefaults() EmailLoginConfig {
	if c.ExpireMinutes <= 0 {
		c.ExpireMinutes = 5
	}
	if c.RateLimitSeconds <= 0 {
		c.RateLimitSeconds = 60
	}
	if c.MaxPerHour <= 0 {
		c.MaxPerHour = 10
	}
	if c.MaxAttempts <= 0 {
		c.MaxAttempts = 5
	}
	return c
}

// SetEmailLogin 注入验证码登录所需的 Redis、发信器和配置。
func (a *API) SetEmailLogin(rdb *redis.Client, prefix string, sender mailer.Sender, cfg EmailLoginConfig) {
	a.redis = rdb
	if prefix == "" {
		prefix = "aigw:"
	}
	a.redisPrefix = prefix
	a.sender = sender
	a.emailCfg = cfg.withDefaults()
}

func (a *API) mailConfigured() bool {
	if a.sender == nil {
		return false
	}
	if configured, ok := a.sender.(interface{ Configured() bool }); ok {
		return configured.Configured()
	}
	return true
}

func (a *API) sendEmailCode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email string `json:"email"`
		Scene string `json:"scene"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	email, ok := normalizeEmail(req.Email)
	if !ok {
		writeErr(w, http.StatusBadRequest, "邮箱格式不正确")
		return
	}
	if req.Scene != "login" && req.Scene != "reset_password" {
		writeErr(w, http.StatusBadRequest, "scene 只能是 login 或 reset_password")
		return
	}
	if !a.mailConfigured() || a.redis == nil {
		writeErr(w, http.StatusServiceUnavailable, "邮件服务未配置")
		return
	}
	cfg := a.emailCfg.withDefaults()

	sendMail := true
	if req.Scene == "reset_password" {
		acc, err := a.store.AccountByEmail(r.Context(), email)
		if errors.Is(err, store.ErrNotFound) {
			sendMail = false
		} else if err != nil {
			writeErr(w, http.StatusInternalServerError, "internal error")
			return
		} else if acc.Status == "disabled" {
			sendMail = false
		}
	}

	rateKey := a.redisPrefix + "email_code_rate:" + req.Scene + ":" + email
	hourKey := a.redisPrefix + "email_code_hour:" + req.Scene + ":" + email
	ok, err := a.redis.SetNX(r.Context(), rateKey, "1", time.Duration(cfg.RateLimitSeconds)*time.Second).Result()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, "邮件服务未配置")
		return
	}
	if !ok {
		ttl, _ := a.redis.TTL(r.Context(), rateKey).Result()
		seconds := int(ttl.Seconds())
		if seconds < 1 {
			seconds = 1
		}
		writeErr(w, http.StatusTooManyRequests, fmt.Sprintf("发送过于频繁，请 %d 秒后再试", seconds))
		return
	}

	count, err := a.redis.Incr(r.Context(), hourKey).Result()
	if err != nil {
		_ = a.redis.Del(r.Context(), rateKey).Err()
		writeErr(w, http.StatusServiceUnavailable, "邮件服务未配置")
		return
	}
	if count == 1 {
		_ = a.redis.Expire(r.Context(), hourKey, time.Hour).Err()
	}
	if count > int64(cfg.MaxPerHour) {
		_ = a.redis.Del(r.Context(), rateKey).Err()
		ttl, _ := a.redis.TTL(r.Context(), hourKey).Result()
		seconds := int(ttl.Seconds())
		if seconds < 1 {
			seconds = 1
		}
		writeErr(w, http.StatusTooManyRequests, fmt.Sprintf("发送过于频繁，请 %d 秒后再试", seconds))
		return
	}

	if !sendMail {
		writeData(w, http.StatusOK, map[string]any{
			"message":            "验证码已发送，请查收邮件",
			"expires_in_seconds": cfg.ExpireMinutes * 60,
			"rate_limit_seconds": cfg.RateLimitSeconds,
		})
		return
	}

	code, err := randomDigits(6)
	if err != nil {
		a.releaseEmailSlot(r.Context(), rateKey, hourKey)
		writeErr(w, http.StatusInternalServerError, "internal error")
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(code), bcrypt.DefaultCost)
	if err != nil {
		a.releaseEmailSlot(r.Context(), rateKey, hourKey)
		writeErr(w, http.StatusInternalServerError, "internal error")
		return
	}
	id, err := a.store.InsertEmailCode(r.Context(), email, string(hash), req.Scene, time.Now().Add(time.Duration(cfg.ExpireMinutes)*time.Minute))
	if err != nil {
		a.releaseEmailSlot(r.Context(), rateKey, hourKey)
		writeErr(w, http.StatusInternalServerError, "internal error")
		return
	}
	sendCtx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if err := a.sender.SendCode(sendCtx, email, code, req.Scene); err != nil {
		_ = a.store.DeleteEmailCode(r.Context(), id)
		a.releaseEmailSlot(r.Context(), rateKey, hourKey)
		if errors.Is(err, mailer.ErrNotConfigured) {
			writeErr(w, http.StatusServiceUnavailable, "邮件服务未配置")
			return
		}
		writeErr(w, http.StatusBadGateway, "验证码邮件发送失败")
		return
	}
	writeData(w, http.StatusOK, map[string]any{
		"message":            "验证码已发送，请查收邮件",
		"expires_in_seconds": cfg.ExpireMinutes * 60,
		"rate_limit_seconds": cfg.RateLimitSeconds,
	})
}

func (a *API) releaseEmailSlot(ctx context.Context, rateKey, hourKey string) {
	if a.redis == nil {
		return
	}
	_ = a.redis.Del(ctx, rateKey).Err()
	n, err := a.redis.Decr(ctx, hourKey).Result()
	if err == nil && n <= 0 {
		_ = a.redis.Del(ctx, hourKey).Err()
	}
}

func (a *API) emailLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email string `json:"email"`
		Code  string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	email, ok := normalizeEmail(req.Email)
	if !ok || !emailCodePattern.MatchString(req.Code) {
		writeErr(w, http.StatusBadRequest, "请输入邮箱和 6 位数字验证码")
		return
	}
	ip := clientIP(r)
	if a.loginBlocked(r.Context(), ip) {
		writeErr(w, http.StatusTooManyRequests, "登录尝试过于频繁，请稍后再试")
		return
	}
	if err := a.verifyEmailCode(r.Context(), email, "login", req.Code); err != nil {
		a.noteLoginFail(r.Context(), ip)
		writeCodeErr(w, err)
		return
	}
	a.clearLoginFail(r.Context(), ip)

	acc, err := a.store.AccountByEmail(r.Context(), email)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusInternalServerError, "internal error")
		return
	}
	if err == nil && acc.Status == "disabled" {
		writeErr(w, http.StatusForbidden, "账号已被禁用")
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		acc, err = a.registerEmailUser(r.Context(), email)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "internal error")
			return
		}
	}
	setCookie(w, a.secret, acc.ID, acc.Username, acc.Role)
	a.auditUser(r, acc.Username, "login", "admin", acc.Username, "ok", nil, map[string]string{
		"username": acc.Username, "role": acc.Role, "method": "email_code",
	}, nil)
	writeData(w, http.StatusOK, map[string]any{"username": acc.Username, "role": acc.Role})
}

func (a *API) resetPassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email       string `json:"email"`
		Code        string `json:"code"`
		NewPassword string `json:"new_password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	email, ok := normalizeEmail(req.Email)
	if !ok || !emailCodePattern.MatchString(req.Code) {
		writeErr(w, http.StatusBadRequest, "请输入邮箱和 6 位数字验证码")
		return
	}
	n := utf8.RuneCountInString(req.NewPassword)
	if n < 8 || n > 72 {
		writeErr(w, http.StatusBadRequest, "密码需要 8 到 72 位")
		return
	}
	if err := a.verifyEmailCode(r.Context(), email, "reset_password", req.Code); err != nil {
		writeCodeErr(w, err)
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal error")
		return
	}
	err = a.store.UpdatePasswordByEmail(r.Context(), email, string(hash))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeData(w, http.StatusOK, map[string]any{"message": "密码重置成功，请使用新密码登录"})
}

type codeError struct {
	status int
	msg    string
}

func (e codeError) Error() string { return e.msg }

func writeCodeErr(w http.ResponseWriter, err error) {
	var ce codeError
	if errors.As(err, &ce) {
		writeErr(w, ce.status, ce.msg)
		return
	}
	writeErr(w, http.StatusInternalServerError, "internal error")
}

func (a *API) verifyEmailCode(ctx context.Context, email, scene, code string) error {
	cfg := a.emailCfg.withDefaults()
	rec, err := a.store.LatestEmailCode(ctx, email, scene)
	if errors.Is(err, store.ErrNotFound) {
		return codeError{http.StatusBadRequest, "验证码不存在或已过期"}
	}
	if err != nil {
		return err
	}
	if rec.VerifyAttempts >= cfg.MaxAttempts {
		return codeError{http.StatusBadRequest, "验证码已失效，请重新获取"}
	}
	if bcrypt.CompareHashAndPassword([]byte(rec.CodeHash), []byte(code)) != nil {
		attempts, err := a.store.IncrementEmailCodeAttempts(ctx, rec.ID)
		if err != nil {
			return err
		}
		if attempts >= cfg.MaxAttempts {
			return codeError{http.StatusBadRequest, "验证码已失效，请重新获取"}
		}
		return codeError{http.StatusBadRequest, fmt.Sprintf("验证码错误，还可尝试 %d 次", cfg.MaxAttempts-attempts)}
	}
	return a.store.MarkEmailCodeUsed(ctx, rec.ID)
}

func (a *API) registerEmailUser(ctx context.Context, email string) (store.EmailAccount, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return store.EmailAccount{}, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(hex.EncodeToString(raw)), bcrypt.DefaultCost)
	if err != nil {
		return store.EmailAccount{}, err
	}
	for i := 0; i < 20; i++ {
		username, err := a.usernameAvailable(ctx, email)
		if err != nil {
			return store.EmailAccount{}, err
		}
		id, err := a.store.CreateEmailUser(ctx, username, email, string(hash))
		if errors.Is(err, store.ErrConflict) {
			if acc, lookupErr := a.store.AccountByEmail(ctx, email); lookupErr == nil {
				return acc, nil
			}
			continue
		}
		if err != nil {
			return store.EmailAccount{}, err
		}
		return store.EmailAccount{ID: id, Username: username, Role: "user", Status: "active"}, nil
	}
	return store.EmailAccount{}, errors.New("username exhausted")
}

func usernameFromEmail(email string, attempt int) (string, error) {
	local := email
	if i := strings.IndexByte(email, '@'); i >= 0 {
		local = email[:i]
	}
	local = strings.ToLower(local)
	var b strings.Builder
	for _, r := range local {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	name := b.String()
	if name == "" || name[0] < 'a' || name[0] > 'z' {
		name = "u" + name
	}
	if len(name) > 28 {
		name = name[:28]
	}
	if len(name) < 3 {
		n, err := rand.Int(rand.Reader, big.NewInt(10000))
		if err != nil {
			return "", err
		}
		name = fmt.Sprintf("user%04d", n.Int64())
	}
	if name == "admin" || attempt > 0 {
		suffix := attempt + 1
		if name == "admin" {
			suffix = attempt + 2
		}
		base := name
		for {
			tail := fmt.Sprintf("%d", suffix)
			candidate := base + tail
			if len(candidate) > 32 {
				keep := 32 - len(tail)
				if keep < 1 {
					keep = 1
				}
				candidate = base[:keep] + tail
			}
			if candidate != "admin" && usernamePattern.MatchString(candidate) {
				return candidate, nil
			}
			suffix++
		}
	}
	if !usernamePattern.MatchString(name) {
		return "", errors.New("bad username")
	}
	return name, nil
}

func (a *API) usernameAvailable(ctx context.Context, email string) (string, error) {
	for attempt := 0; attempt < 100; attempt++ {
		name, err := usernameFromEmail(email, attempt)
		if err != nil {
			return "", err
		}
		if name == "admin" {
			continue
		}
		taken, err := a.store.UsernameTaken(ctx, name)
		if err != nil {
			return "", err
		}
		if !taken {
			return name, nil
		}
	}
	return "", errors.New("username exhausted")
}

func (a *API) loginBlocked(ctx context.Context, ip string) bool {
	if a.redis == nil || ip == "" {
		return false
	}
	n, err := a.redis.Get(ctx, a.redisPrefix+"login_fail:"+ip).Int()
	return err == nil && n >= 20
}

func (a *API) noteLoginFail(ctx context.Context, ip string) {
	if a.redis == nil || ip == "" {
		return
	}
	key := a.redisPrefix + "login_fail:" + ip
	n, err := a.redis.Incr(ctx, key).Result()
	if err != nil {
		return
	}
	if n == 1 {
		_ = a.redis.Expire(ctx, key, 15*time.Minute).Err()
	}
}

func (a *API) clearLoginFail(ctx context.Context, ip string) {
	if a.redis == nil || ip == "" {
		return
	}
	_ = a.redis.Del(ctx, a.redisPrefix+"login_fail:"+ip).Err()
}

func clientIP(r *http.Request) string {
	if forwarded := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); forwarded != "" {
		first, _, _ := strings.Cut(forwarded, ",")
		return strings.TrimSpace(first)
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func normalizeEmail(raw string) (string, bool) {
	email := strings.ToLower(strings.TrimSpace(raw))
	if email == "" || len(email) > 254 {
		return "", false
	}
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email || !strings.Contains(email, "@") {
		return "", false
	}
	at := strings.LastIndex(email, "@")
	domain := email[at+1:]
	if !strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") {
		return "", false
	}
	return email, true
}

func randomDigits(n int) (string, error) {
	var b strings.Builder
	for i := 0; i < n; i++ {
		v, err := rand.Int(rand.Reader, big.NewInt(10))
		if err != nil {
			return "", err
		}
		b.WriteByte(byte('0' + v.Int64()))
	}
	return b.String(), nil
}
