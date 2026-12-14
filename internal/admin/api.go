// Package admin 提供管理后台的 JSON API。登录态放在 HMAC session cookie 里。
package admin

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"aihub/internal/auth"
	"aihub/internal/breaker"
	"aihub/internal/gateway"
	mailer "aihub/internal/mail"
	"aihub/internal/ratelimit"
	"aihub/internal/store"

	"github.com/go-chi/chi/v5"
	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"
)

type ctxKey int

const userKey ctxKey = 1
const roleKey ctxKey = 2

type API struct {
	store         *store.PG
	secret        string
	publicBaseURL string
	version       string
	pingRedis     func(context.Context) error
	gateway       *gateway.Server
	limiter       *ratelimit.Limiter
	remainGreen   float64
	remainYellow  float64
	traceCopy     traceMessages
	breaker       *breaker.Breaker
	redis         *redis.Client
	redisPrefix   string
	sender        mailer.Sender
	emailCfg      EmailLoginConfig
}

type traceCopyItem struct {
	Reason string `yaml:"reason"`
	Advice string `yaml:"advice"`
}

type traceMessages struct {
	Nodes   map[string]string        `yaml:"nodes"`
	Results map[string]string        `yaml:"results"`
	Errors  map[string]traceCopyItem `yaml:"errors"`
}

func New(st *store.PG, secret, publicBaseURL, ver string, pingRedis func(context.Context) error, gw *gateway.Server) *API {
	return &API{store: st, secret: secret, publicBaseURL: publicBaseURL, version: ver, pingRedis: pingRedis, gateway: gw}
}

func (a *API) Routes(r chi.Router) {
	r.Post("/login", a.login)
	r.Post("/register", a.register)
	r.Post("/email/send-code", a.sendEmailCode)
	r.Post("/email/login", a.emailLogin)
	r.Post("/password/reset", a.resetPassword)
	r.Post("/logout", a.logout)
	r.Get("/capabilities", a.capabilities)
	r.Group(func(r chi.Router) {
		r.Use(a.middleware)
		r.Use(a.auditCalls)
		r.Get("/docs", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/admin/api/docs/", http.StatusFound)
		})
		r.Get("/docs/*", a.docs)
		r.Get("/me", a.me)
		r.Get("/overview", a.overview)
		r.Get("/rate-limits", a.rateLimits)
		r.Get("/traces/{request_id}", a.getTrace)
		r.Get("/cost-trend", a.costTrend)
		r.Get("/latency-stats", a.latencyStats)
		r.Get("/accounts", a.listAccounts)
		r.Put("/accounts/{id}", a.updateAccount)
		r.Get("/tokens", a.listAllTokens)
		r.Post("/tokens", a.createToken)
		r.Put("/tokens/{id}", a.updateToken)
		r.Post("/tokens/{id}/revoke", a.revokeToken)
		r.Post("/tokens/{id}/disable", a.disableToken)
		r.Delete("/tokens/{id}", a.deleteToken)
		r.Get("/gateway-endpoint", a.gatewayEndpoint)
		r.Get("/model-endpoints", a.modelEndpoints)
		r.Get("/audit-logs", a.listAudit)
		r.Post("/providers/{id}/test", a.testProvider)
		r.Get("/end-users", a.listUsers)
		r.Get("/end-users/{id}/sessions", a.listSessions)
		r.Get("/sessions", a.listAccountSessions)
		r.Get("/sessions/{id}/records", a.sessionRecords)
		r.Get("/providers", a.listProviders)
		r.Post("/providers", a.createProvider)
		r.Post("/providers/test-upstream", a.testUpstream)
		r.Post("/providers/{id}/test-upstream", a.testSavedUpstream)
		r.Put("/providers/{id}", a.updateProvider)
		r.Delete("/providers/{id}", a.deleteProvider)
		r.Get("/catalog/models", a.catalogModels)
		r.Get("/price-catalog", a.priceCatalog)
		r.Get("/models", a.listModels)
		r.Post("/models", a.createModel)
		r.Post("/models/import", a.importModels)
		r.Get("/models/migration-diffs", a.modelMigrationDiffs)
		r.Post("/providers/{id}/model-list", a.fetchProviderModels)
		r.Put("/models/{id}", a.updateModel)
		r.Delete("/models/{id}", a.deleteModel)
		r.Get("/models/{id}/prices", a.listPrices)
		r.Post("/models/{id}/prices", a.addPrice)
		r.Get("/usage-records", a.listUsage)
		r.Get("/usage-records/{id}", a.getUsage)
		r.Post("/playground", a.playground)
		r.Post("/playground/stream", a.playgroundStream)
		r.Get("/routing-policies", a.listRouting)
		r.Get("/routing-policies/global", a.getGlobalRouting)
		r.Put("/routing-policies/global", a.putGlobalRouting)
		r.Put("/routing-policies/users/{user_id}", a.putUserRouting)
		r.Put("/routing-policies/self", a.putSelfRouting)
	})
}

func (a *API) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(cookieName)
		if err != nil {
			writeErr(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		_, name, role, err := verify(a.secret, c.Value, time.Now())
		if err != nil {
			writeErr(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if !roleAllows(role, r.Method, r.URL.Path) {
			writeErr(w, http.StatusForbidden, "forbidden")
			return
		}
		ctx := context.WithValue(r.Context(), userKey, name)
		ctx = context.WithValue(ctx, roleKey, role)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (a *API) login(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Username == "" || req.Password == "" {
		writeErr(w, http.StatusBadRequest, "username and password are required")
		return
	}
	id, hash, role, err := a.store.AdminByUsername(r.Context(), req.Username)
	if err != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Password)) != nil {
		a.auditUser(r, req.Username, "login", "admin", req.Username, "error", nil, nil, errors.New("invalid username or password"))
		writeErr(w, http.StatusUnauthorized, "invalid username or password")
		return
	}
	setCookie(w, a.secret, id, req.Username, role)
	a.auditUser(r, req.Username, "login", "admin", req.Username, "ok", nil, map[string]string{"username": req.Username, "role": role}, nil)
	writeData(w, http.StatusOK, map[string]any{"username": req.Username, "role": role})
}

func (a *API) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		if _, name, _, err := verify(a.secret, c.Value, time.Now()); err == nil {
			a.auditUser(r, name, "logout", "admin", name, "ok", nil, nil, nil)
		}
	}
	clearCookie(w)
	writeData(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (a *API) me(w http.ResponseWriter, r *http.Request) {
	c, _ := r.Cookie(cookieName)
	_, name, role, err := verify(a.secret, c.Value, time.Now())
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	id, err := a.store.AccountID(r.Context(), name)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	account, err := a.store.GetAccount(r.Context(), id)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	today, total, err := a.store.Spend(r.Context(), id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeData(w, http.StatusOK, map[string]any{
		"id": id, "username": name, "role": role, "email": account.Email,
		"daily_spend_limit": account.DailySpend, "total_spend_limit": account.TotalSpend,
		"spent_today": today, "spent_total": total, "currency": "CNY",
	})
}

func (a *API) overview(w http.ResponseWriter, r *http.Request) {
	from, to, label := window(r)
	var userID *int64
	if requestRole(r) == "user" {
		id, err := a.store.AccountID(r.Context(), requestUser(r))
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		userID = &id
	}
	ov, err := a.store.Overview(r.Context(), from, to, label, userID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeData(w, http.StatusOK, ov)
}

func (a *API) listAccounts(w http.ResponseWriter, r *http.Request) {
	items, err := a.store.ListAccounts(r.Context())
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	for i := range items {
		today, total, spendErr := a.store.Spend(r.Context(), items[i].ID)
		if spendErr != nil {
			writeErr(w, 500, spendErr.Error())
			return
		}
		items[i].SpentToday = today
		items[i].SpentTotal = total
	}
	writeData(w, 200, map[string]any{"items": items})
}

func (a *API) updateAccount(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req struct {
		Status      string   `json:"status"`
		RPMLimit    int      `json:"rpm_limit"`
		TPMLimit    int      `json:"tpm_limit"`
		TPDLimit    *int     `json:"tpd_limit"`
		Concurrency int      `json:"concurrency_limit"`
		DailySpend  *float64 `json:"daily_spend_limit"`
		TotalSpend  *float64 `json:"total_spend_limit"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	if req.Status != "active" && req.Status != "disabled" {
		writeErr(w, 400, "status must be active or disabled")
		return
	}
	if req.RPMLimit < 0 || req.TPMLimit < 0 || req.Concurrency < 0 {
		writeErr(w, 400, "limits must be zero or positive")
		return
	}
	before, err := a.store.GetAccount(r.Context(), id)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	tpd := before.TPDLimit
	if req.TPDLimit != nil {
		if *req.TPDLimit < 0 {
			writeErr(w, 400, "limits must be zero or positive")
			return
		}
		tpd = *req.TPDLimit
	}
	daily, total := before.DailySpend, before.TotalSpend
	if req.DailySpend != nil {
		if *req.DailySpend < 0 {
			writeErr(w, 400, "limits must be zero or positive")
			return
		}
		daily = *req.DailySpend
	}
	if req.TotalSpend != nil {
		if *req.TotalSpend < 0 {
			writeErr(w, 400, "limits must be zero or positive")
			return
		}
		total = *req.TotalSpend
	}
	got, err := a.store.UpdateAccount(r.Context(), store.Account{
		ID: id, Status: req.Status, RPMLimit: req.RPMLimit, TPMLimit: req.TPMLimit, TPDLimit: tpd, Concurrency: req.Concurrency,
		DailySpend: daily, TotalSpend: total,
	})
	if err != nil {
		a.audit(r, "account.update", "account", strconv.FormatInt(id, 10), "error", before, nil, err)
		writeStoreErr(w, err)
		return
	}
	action := "account.update"
	if got.Status == "disabled" && before.Status != "disabled" {
		action = "account.disable"
	}
	a.audit(r, action, "account", strconv.FormatInt(id, 10), "ok", before, got, nil)
	writeData(w, 200, got)
}

func (a *API) createToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UserID         int64      `json:"user_id"`
		Name           string     `json:"name"`
		ExpiresAt      *time.Time `json:"expires_at"`
		ModelScopeMode string     `json:"model_scope_mode"`
		AllowedModels  []string   `json:"allowed_models"`
		CapturePayload bool       `json:"capture_payload"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if req.ModelScopeMode == "" {
		req.ModelScopeMode = "all"
	}
	if req.ModelScopeMode != "all" && req.ModelScopeMode != "allowlist" {
		writeErr(w, 400, "model_scope_mode must be all or allowlist")
		return
	}
	plain, prefix, hash, err := auth.NewKey()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	owner, err := a.tokenOwner(r, req.UserID)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	k, err := a.store.InsertTokenFull(r.Context(), owner, req.Name, prefix, hash, req.ModelScopeMode, req.AllowedModels, req.ExpiresAt)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	a.audit(r, "token.create", "token", strconv.FormatInt(k.ID, 10), "ok", nil, publicToken(k), nil)
	if req.CapturePayload {
		if err := a.store.SetTokenPayloadCapture(r.Context(), k.ID, true); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		k.CapturePayload = true
	}
	k.Plaintext = plain
	writeData(w, 201, k)
}

func (a *API) revokeToken(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	before, err := a.store.GetToken(r.Context(), id)
	if err != nil || !a.canUseToken(r, before) {
		writeErr(w, 404, "not found")
		return
	}
	if err := a.store.RevokeToken(r.Context(), id); err != nil {
		a.audit(r, "token.revoke", "token", strconv.FormatInt(id, 10), "error", publicToken(before), nil, err)
		writeStoreErr(w, err)
		return
	}
	after, _ := a.store.GetToken(r.Context(), id)
	a.audit(r, "token.revoke", "token", strconv.FormatInt(id, 10), "ok", publicToken(before), publicToken(after), nil)
	writeData(w, 200, map[string]string{"status": "revoked"})
}

func (a *API) listUsers(w http.ResponseWriter, r *http.Request) {
	var userID *int64
	if v := r.URL.Query().Get("user_id"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			writeErr(w, 400, "invalid user_id")
			return
		}
		userID = &n
	}
	if requestRole(r) == "user" {
		self, err := a.store.AccountID(r.Context(), requestUser(r))
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		if userID != nil && *userID != self {
			writeErr(w, 404, "not found")
			return
		}
		userID = &self
	}
	items, err := a.store.ListEndUsers(r.Context(), userID, r.URL.Query().Get("q"))
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if requestRole(r) == "user" {
		safe := make([]map[string]any, 0, len(items))
		for _, row := range items {
			safe = append(safe, map[string]any{
				"id": row.ID, "external_user_id": row.ExternalUserID, "requests": row.Requests,
				"session_count": row.SessionCount, "total_tokens": row.TotalTokens,
				"first_seen_at": row.FirstSeenAt, "last_seen_at": row.LastSeenAt,
			})
		}
		writeData(w, 200, map[string]any{"items": safe})
		return
	}
	writeData(w, 200, map[string]any{"items": items})
}

func (a *API) listAccountSessions(w http.ResponseWriter, r *http.Request) {
	var userID *int64
	if requestRole(r) == "user" {
		self, err := a.store.AccountID(r.Context(), requestUser(r))
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		userID = &self
	}
	items, err := a.store.ListAccountSessions(r.Context(), userID)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeData(w, 200, map[string]any{"items": items})
}

func (a *API) listSessions(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	okOwner, err := a.ownEndUser(r, id)
	if err != nil || !okOwner {
		writeErr(w, 404, "not found")
		return
	}
	items, err := a.store.ListSessions(r.Context(), id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if requestRole(r) == "user" {
		safe := make([]map[string]any, 0, len(items))
		for _, row := range items {
			safe = append(safe, map[string]any{
				"id": row.ID, "external_session_id": row.ExternalSessionID,
				"requests": row.Requests, "total_tokens": row.TotalTokens, "last_seen_at": row.LastSeenAt,
			})
		}
		writeData(w, 200, map[string]any{"items": safe})
		return
	}
	writeData(w, 200, map[string]any{"items": items})
}

func (a *API) sessionRecords(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	sess, err := a.store.GetSession(r.Context(), id)
	if err != nil {
		writeErr(w, 404, "not found")
		return
	}
	if requestRole(r) == "user" {
		self, err := a.store.AccountID(r.Context(), requestUser(r))
		if err != nil || sess.UserID != self {
			writeErr(w, 404, "not found")
			return
		}
	}
	items, err := a.store.ListSessionUsage(r.Context(), sess.UserID, sess.ExternalSessionID)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if requestRole(r) == "user" {
		safe := make([]map[string]any, 0, len(items))
		for _, row := range items {
			item := map[string]any{
				"id": row.ID, "request_id": row.RequestID, "created_at": row.CreatedAt,
				"status": row.Status, "status_text": statusText(row.Status),
				"total_tokens": row.TotalTokens, "model_alias": row.ModelAlias,
			}
			if row.TotalDurationMs != nil {
				item["duration_ms"] = *row.TotalDurationMs
			}
			if row.Provider != nil {
				item["provider"] = *row.Provider
			}
			if row.UpstreamModel != nil {
				item["upstream_model"] = *row.UpstreamModel
			}
			safe = append(safe, item)
		}
		writeData(w, 200, map[string]any{"items": safe, "total": len(safe), "session": map[string]any{
			"id": sess.ID, "external_session_id": sess.ExternalSessionID,
		}})
		return
	}
	writeData(w, 200, map[string]any{"items": items, "total": len(items), "session": sess})
}

func (a *API) listProviders(w http.ResponseWriter, r *http.Request) {
	items, err := a.store.ListProviders(r.Context())
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		state := "closed"
		if a.breaker != nil {
			if got, err := a.breaker.State(r.Context(), item.ID); err == nil && got != "" {
				state = got
			}
		}
		out = append(out, map[string]any{
			"id": item.ID, "name": item.Name, "slug": item.Slug, "protocol_family": item.ProtocolFamily,
			"supports_responses": item.SupportsResponses, "base_url": item.BaseURL, "path_prefix": item.PathPrefix,
			"upstream_key_masked": item.UpstreamKeyMasked, "supported_endpoints": item.SupportedEndpoints,
			"timeout_first_byte_s": item.TimeoutFirstByteS, "timeout_idle_s": item.TimeoutIdleS,
			"timeout_total_s": item.TimeoutTotalS, "status": item.Status, "model_count": item.ModelCount,
			"circuit_state": state, "circuit_state_text": stateText(state),
		})
	}
	writeData(w, 200, map[string]any{"items": out})
}
func (a *API) createProvider(w http.ResponseWriter, r *http.Request) {
	in, ok := decodeProvider(w, r)
	if !ok {
		return
	}
	if in.UpstreamKey == "" {
		writeErr(w, 400, "api key is required")
		return
	}
	in.BaseURL, in.PathPrefix = SplitProviderURL(in.BaseURL, in.PathPrefix)
	if in.ProtocolFamily == "" {
		requested := in.SupportedEndpoints
		in.ProtocolFamily, in.SupportedEndpoints, in.PathPrefix = detectProviderProtocol(r.Context(), in.BaseURL, in.PathPrefix, in.UpstreamKey)
		// 识别出的协议是 OpenAI 兼容时，保留厂商预设里声明的原生接口，例如 Responses 直通。
		if len(requested) > 0 && in.ProtocolFamily == "openai" {
			in.SupportedEndpoints = requested
		}
		in.SupportsResponses = false
		for _, ep := range in.SupportedEndpoints {
			if ep == "responses" {
				in.SupportsResponses = true
			}
		}
	} else if in.PathPrefix == "" {
		in.PathPrefix = store.DefaultPathPrefix
	}
	if in.TimeoutFirstByteMs == 0 {
		in.TimeoutFirstByteMs = 30000
	}
	if in.TimeoutIdleMs == 0 {
		in.TimeoutIdleMs = 60000
	}
	if in.TimeoutTotalMs == 0 {
		in.TimeoutTotalMs = 300000
	}
	if in.Status == "" {
		in.Status = "active"
	}
	got, err := a.store.CreateProvider(r.Context(), in)
	if err != nil {
		a.audit(r, "provider.create", "provider", "", "error", nil, nil, err)
		writeErr(w, 400, err.Error())
		return
	}
	a.audit(r, "provider.create", "provider", strconv.FormatInt(got.ID, 10), "ok", nil, got, nil)
	writeData(w, 201, got)
}

func (a *API) updateProvider(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	in, ok := decodeProvider(w, r)
	if !ok {
		return
	}
	current, found, err := a.providerByID(r.Context(), id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if !found {
		writeErr(w, 404, "not found")
		return
	}
	if in.ProtocolFamily == "" {
		in.ProtocolFamily = current.ProtocolFamily
	}
	if in.PathPrefix == "" {
		in.PathPrefix = current.PathPrefix
	}
	in.BaseURL, in.PathPrefix = SplitProviderURL(in.BaseURL, in.PathPrefix)
	if len(in.SupportedEndpoints) == 0 {
		in.SupportedEndpoints = current.SupportedEndpoints
		in.SupportsResponses = current.SupportsResponses
	}
	if in.TimeoutFirstByteMs == 0 {
		in.TimeoutFirstByteMs = current.TimeoutFirstByteS * 1000
	}
	if in.TimeoutIdleMs == 0 {
		in.TimeoutIdleMs = current.TimeoutIdleS * 1000
	}
	if in.TimeoutTotalMs == 0 {
		in.TimeoutTotalMs = current.TimeoutTotalS * 1000
	}
	if in.Status == "" {
		in.Status = current.Status
	}
	if in.Status != "active" && in.Status != "disabled" && in.Status != "archived" {
		writeErr(w, 400, "status must be active, disabled, or archived")
		return
	}
	got, err := a.store.UpdateProvider(r.Context(), id, in)
	if err != nil {
		a.audit(r, "provider.update", "provider", strconv.FormatInt(id, 10), "error", nil, nil, err)
		writeStoreErr(w, err)
		return
	}
	a.audit(r, "provider.update", "provider", strconv.FormatInt(id, 10), "ok", nil, got, nil)
	writeData(w, 200, got)
}

func (a *API) deleteProvider(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := a.store.ArchiveProvider(r.Context(), id); err != nil {
		a.audit(r, "provider.archive", "provider", strconv.FormatInt(id, 10), "error", nil, nil, err)
		writeStoreErr(w, err)
		return
	}
	a.audit(r, "provider.archive", "provider", strconv.FormatInt(id, 10), "ok", nil, map[string]string{"status": "archived"}, nil)
	writeData(w, 200, map[string]string{"status": "archived"})
}

func (a *API) listModels(w http.ResponseWriter, r *http.Request) {
	items, err := a.store.ListAdminModels(r.Context())
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	for i := range items {
		items[i].InputCost = store.ScaleUSDPtr(items[i].InputCost, items[i].CostCurrency)
		items[i].CachedInputCost = store.ScaleUSDPtr(items[i].CachedInputCost, items[i].CostCurrency)
		items[i].OutputCost = store.ScaleUSDPtr(items[i].OutputCost, items[i].CostCurrency)
		if items[i].CostCurrency == "USD" {
			items[i].CostCurrency = "CNY"
		}
	}
	writeData(w, 200, map[string]any{"items": items})
}

func (a *API) createModel(w http.ResponseWriter, r *http.Request) {
	in, ok := decodeModel(w, r)
	if !ok {
		return
	}
	if in.Status == "" || in.Status == "active" || in.Status == "enabled" {
		in.Status = "disabled"
	}
	got, err := a.store.CreateModel(r.Context(), in)
	if err != nil {
		a.audit(r, "model.create", "model", "", "error", nil, nil, err)
		writeErr(w, 400, err.Error())
		return
	}
	a.audit(r, "model.create", "model", strconv.FormatInt(got.ID, 10), "ok", nil, got, nil)
	writeData(w, 201, got)
}

func (a *API) updateModel(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	in, ok := decodeModel(w, r)
	if !ok {
		return
	}
	if in.Status != "" && in.Status != "active" && in.Status != "enabled" && in.Status != "disabled" && in.Status != "archived" {
		writeErr(w, 400, "status must be active, disabled, or archived")
		return
	}
	if in.Status == "active" || in.Status == "enabled" {
		okPrice, err := a.store.HasSellingPrice(r.Context(), id)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		if !okPrice {
			writeErr(w, 400, "未填写对外售价，不能启用")
			return
		}
	}
	got, err := a.store.UpdateModel(r.Context(), id, in)
	if err != nil {
		a.audit(r, "model.update", "model", strconv.FormatInt(id, 10), "error", nil, nil, err)
		writeStoreErr(w, err)
		return
	}
	a.audit(r, "model.update", "model", strconv.FormatInt(id, 10), "ok", nil, got, nil)
	writeData(w, 200, got)
}

func (a *API) deleteModel(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := a.store.ArchiveModel(r.Context(), id); err != nil {
		a.audit(r, "model.archive", "model", strconv.FormatInt(id, 10), "error", nil, nil, err)
		writeStoreErr(w, err)
		return
	}
	a.audit(r, "model.archive", "model", strconv.FormatInt(id, 10), "ok", nil, map[string]string{"status": "archived"}, nil)
	writeData(w, 200, map[string]string{"status": "archived"})
}

func (a *API) listPrices(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	items, err := a.store.ListPrices(r.Context(), id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	for i := range items {
		if items[i].Currency != "USD" {
			continue
		}
		items[i].InputPrice, _ = store.ScaleUSD(items[i].InputPrice, "USD")
		items[i].OutputPrice, _ = store.ScaleUSD(items[i].OutputPrice, "USD")
		items[i].CachedInputPrice = store.ScaleUSDPtr(items[i].CachedInputPrice, "USD")
		items[i].CacheWritePrice = store.ScaleUSDPtr(items[i].CacheWritePrice, "USD")
		items[i].ReasoningPrice = store.ScaleUSDPtr(items[i].ReasoningPrice, "USD")
		items[i].Currency = "CNY"
	}
	writeData(w, 200, map[string]any{"items": items})
}

func (a *API) addPrice(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req struct {
		InputPrice       float64    `json:"input_price"`
		OutputPrice      float64    `json:"output_price"`
		CachedInputPrice *float64   `json:"cached_input_price"`
		CacheWritePrice  *float64   `json:"cache_write_price"`
		ReasoningPrice   *float64   `json:"reasoning_price"`
		Currency         string     `json:"currency"`
		EffectiveFrom    time.Time  `json:"effective_from"`
		EffectiveAt      time.Time  `json:"effective_at"`
		EffectiveUntil   *time.Time `json:"effective_until"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "invalid body")
		return
	}
	at := req.EffectiveFrom
	if at.IsZero() {
		at = req.EffectiveAt
	}
	user, _ := r.Context().Value(userKey).(string)
	if req.Currency == "USD" {
		req.InputPrice, _ = store.ScaleUSD(req.InputPrice, "USD")
		req.OutputPrice, _ = store.ScaleUSD(req.OutputPrice, "USD")
		req.CachedInputPrice = store.ScaleUSDPtr(req.CachedInputPrice, "USD")
		req.CacheWritePrice = store.ScaleUSDPtr(req.CacheWritePrice, "USD")
		req.ReasoningPrice = store.ScaleUSDPtr(req.ReasoningPrice, "USD")
	}
	req.Currency = "CNY"
	got, err := a.store.AddPrice(r.Context(), id, store.ModelPrice{
		InputPrice: req.InputPrice, OutputPrice: req.OutputPrice,
		CachedInputPrice: req.CachedInputPrice, CacheWritePrice: req.CacheWritePrice, ReasoningPrice: req.ReasoningPrice,
		Currency: req.Currency, EffectiveAt: at, EffectiveUntil: req.EffectiveUntil, CreatedBy: &user,
	})
	if err != nil {
		a.audit(r, "price.create", "model_price", strconv.FormatInt(id, 10), "error", nil, nil, err)
		writeStoreErr(w, err)
		return
	}
	a.audit(r, "price.create", "model_price", strconv.FormatInt(got.ID, 10), "ok", nil, got, nil)
	writeData(w, 201, got)
}

func (a *API) listUsage(w http.ResponseWriter, r *http.Request) {
	page, size := pageOf(r)
	filter, err := a.scopedUsage(r)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	items, total, err := a.store.ListUsage(r.Context(), filter)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeData(w, 200, paged(items, page, size, total))
}

func (a *API) getUsage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	row, err := a.store.GetUsage(r.Context(), id)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if requestRole(r) == "user" {
		owner, err := a.store.AccountID(r.Context(), requestUser(r))
		if err != nil || row.UserID == nil || *row.UserID != owner {
			writeErr(w, 404, "not found")
			return
		}
	}
	writeData(w, 200, row)
}

func usageFilter(r *http.Request) store.UsageFilter {
	q := r.URL.Query()
	page, size := pageOf(r)
	offset := (page - 1) * size
	if q.Get("page") == "" {
		if off := atoi(q.Get("offset")); off > 0 {
			offset = off
		}
	}
	f := store.UsageFilter{
		ModelAlias: q.Get("model"),
		Protocol:   q.Get("protocol"),
		Status:     q.Get("status"),
		SessionID:  q.Get("session_id"),
		Provider:   q.Get("provider"),
		Limit:      size,
		Offset:     offset,
	}
	if v := q.Get("user_id"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			f.UserID = &n
		}
	}
	if v := q.Get("end_user_id"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			f.EndUserID = &n
		}
	}
	if v := q.Get("from"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			f.From = &t
		}
	}
	if v := q.Get("to"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			f.To = &t
		}
	}
	return f
}

func window(r *http.Request) (time.Time, time.Time, string) {
	now := time.Now()
	if r.URL.Query().Get("range") == "today" {
		from := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		return from, now.Add(time.Second), "today"
	}
	return now.AddDate(0, 0, -7), now.Add(time.Second), "7d"
}

func pageOf(r *http.Request) (int, int) {
	page := atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	size := atoi(r.URL.Query().Get("page_size"))
	if size <= 0 {
		size = atoi(r.URL.Query().Get("limit"))
	}
	if size <= 0 {
		size = 20
	}
	if size > 100 {
		size = 100
	}
	return page, size
}

// knownEndpoint 是模型可以开放的客户端协议，也是供应商可以声明的原生接口。
func knownEndpoint(name string) bool {
	switch name {
	case "chat", "responses", "messages", "embeddings", "decisions", "rerank":
		return true
	}
	return false
}

func decodeProvider(w http.ResponseWriter, r *http.Request) (store.ProviderInput, bool) {
	var req struct {
		Name               string   `json:"name"`
		ProtocolFamily     string   `json:"protocol_family"`
		SupportsResponses  bool     `json:"supports_responses"`
		SupportedEndpoints []string `json:"supported_endpoints"`
		BaseURL            string   `json:"base_url"`
		PathPrefix         string   `json:"path_prefix"`
		UpstreamKey        string   `json:"upstream_key"`
		TimeoutFirstByteS  int      `json:"timeout_first_byte_s"`
		TimeoutIdleS       int      `json:"timeout_idle_s"`
		TimeoutTotalS      int      `json:"timeout_total_s"`
		Status             string   `json:"status"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" || req.BaseURL == "" {
		writeErr(w, 400, "name and base_url are required")
		return store.ProviderInput{}, false
	}
	if req.ProtocolFamily != "" && req.ProtocolFamily != "openai" && req.ProtocolFamily != "anthropic" {
		writeErr(w, 400, "protocol_family must be openai or anthropic")
		return store.ProviderInput{}, false
	}
	if len(req.SupportedEndpoints) == 0 && req.ProtocolFamily != "" {
		if req.ProtocolFamily == "anthropic" {
			req.SupportedEndpoints = []string{"messages"}
		} else if req.SupportsResponses {
			req.SupportedEndpoints = []string{"chat", "responses"}
		} else {
			req.SupportedEndpoints = []string{"chat"}
		}
	}
	for _, ep := range req.SupportedEndpoints {
		if !knownEndpoint(ep) {
			writeErr(w, 400, "unknown endpoint "+ep)
			return store.ProviderInput{}, false
		}
	}
	req.SupportsResponses = false
	for _, ep := range req.SupportedEndpoints {
		if ep == "responses" {
			req.SupportsResponses = true
		}
	}
	secs := []struct {
		name string
		n    *int
		def  int
	}{
		{"timeout_first_byte_s", &req.TimeoutFirstByteS, 30},
		{"timeout_idle_s", &req.TimeoutIdleS, 60},
		{"timeout_total_s", &req.TimeoutTotalS, 300},
	}
	for _, s := range secs {
		if *s.n == 0 {
			continue
		}
		if *s.n < 0 || *s.n > 600 {
			writeErr(w, 400, s.name+" must be between 1 and 600 seconds")
			return store.ProviderInput{}, false
		}
	}
	return store.ProviderInput{
		Name: req.Name, ProtocolFamily: req.ProtocolFamily, SupportsResponses: req.SupportsResponses,
		SupportedEndpoints: req.SupportedEndpoints,
		BaseURL:            req.BaseURL, PathPrefix: req.PathPrefix, UpstreamKey: req.UpstreamKey,
		TimeoutFirstByteMs: req.TimeoutFirstByteS * 1000, TimeoutIdleMs: req.TimeoutIdleS * 1000, TimeoutTotalMs: req.TimeoutTotalS * 1000,
		Status: req.Status,
	}, true
}

func decodeModel(w http.ResponseWriter, r *http.Request) (store.ModelInput, bool) {
	var req store.ModelInput
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Alias == "" || len(req.ClientProtocols) == 0 {
		writeErr(w, 400, "alias and client_protocols are required")
		return store.ModelInput{}, false
	}
	for _, p := range req.ClientProtocols {
		if !knownEndpoint(p) {
			writeErr(w, 400, "unknown protocol "+p)
			return store.ModelInput{}, false
		}
	}
	if len(req.Routes) == 0 {
		writeErr(w, 400, "at least one route is required")
		return store.ModelInput{}, false
	}
	return req, true
}

func (a *API) providerByID(ctx context.Context, id int64) (store.Provider, bool, error) {
	items, err := a.store.ListProviders(ctx)
	if err != nil {
		return store.Provider{}, false, err
	}
	for _, item := range items {
		if item.ID == id {
			return item, true, nil
		}
	}
	return store.Provider{}, false, nil
}

// detectProviderProtocol 用密钥探测协议和接口前缀。prefix 为空时依次尝试常见前缀。
func detectProviderProtocol(ctx context.Context, base, prefix, key string) (string, []string, string) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	prefixes := []string{prefix}
	if prefix == "" {
		prefixes = upstreamPrefixes
	}
	order := []string{"openai", "anthropic"}
	if strings.Contains(strings.ToLower(base), "anthropic") {
		order = []string{"anthropic", "openai"}
	}
	for _, candidate := range prefixes {
		for _, family := range order {
			_, unsupported, err := fetchUpstreamModels(ctx, family, base, candidate, key, "probe")
			if err == nil && !unsupported {
				if family == "anthropic" {
					return family, []string{"messages"}, candidate
				}
				return family, []string{"chat"}, candidate
			}
		}
	}
	return "openai", []string{"chat"}, NormalizePathPrefix(prefix)
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 400, "invalid id")
		return 0, false
	}
	return id, true
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

func writeStoreErr(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	if errors.Is(err, store.ErrConflict) {
		writeErr(w, http.StatusConflict, "provider is still referenced by a model route")
		return
	}
	if errors.Is(err, store.ErrOverlap) {
		writeErr(w, http.StatusConflict, "价格区间与已有版本重叠")
		return
	}
	writeErr(w, http.StatusBadRequest, err.Error())
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	code := "bad_request"
	switch status {
	case http.StatusUnauthorized:
		code = "unauthorized"
	case http.StatusForbidden:
		code = "forbidden"
	case http.StatusNotFound:
		code = "not_found"
	case http.StatusConflict:
		code = "conflict"
	case http.StatusTooManyRequests:
		code = "rate_limited"
	case http.StatusBadGateway:
		code = "bad_gateway"
	case http.StatusServiceUnavailable:
		code = "unavailable"
	case http.StatusInternalServerError:
		code = "internal"
	}
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": msg}})
}

func writeData(w http.ResponseWriter, status int, v any) {
	writeJSON(w, status, map[string]any{"data": v})
}

func paged(items any, page, size int, total int64) map[string]any {
	return map[string]any{"items": items, "page": page, "page_size": size, "total": total}
}

type auditWriter struct {
	http.ResponseWriter
	code int
}

func (w *auditWriter) WriteHeader(code int) {
	w.code = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *auditWriter) Write(b []byte) (int, error) {
	if w.code == 0 {
		w.code = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Flush 让 SSE 这类流式响应能即时到达浏览器。缺少这个方法时底层包装会吞掉刷新，
// 游乐场的流式内容会等到请求结束才一次性发出。
func (w *auditWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *auditWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (a *API) auditCalls(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if i := strings.Index(path, "/admin/api"); i >= 0 {
			path = path[i+len("/admin/api"):]
		}
		skip := path == "/audit-logs" || strings.HasPrefix(path, "/docs")
		rec := &auditWriter{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		if skip {
			return
		}
		code := rec.code
		if code == 0 {
			code = http.StatusOK
		}
		result := "ok"
		if code >= 400 {
			result = "error"
		}
		action := "api.call"
		if r.Method != http.MethodGet {
			action = "api.modify"
		}
		a.audit(r, action, "api", path, result, nil, map[string]any{
			"method": r.Method, "path": path, "status": code,
		}, nil)
	})
}

func (a *API) audit(r *http.Request, action, objectType, objectID, result string, before, after any, opErr error) {
	user := "unknown"
	if v, ok := r.Context().Value(userKey).(string); ok && v != "" {
		user = v
	}
	a.auditUser(r, user, action, objectType, objectID, result, before, after, opErr)
}

func (a *API) auditUser(r *http.Request, user, action, objectType, objectID, result string, before, after any, opErr error) {
	msg := ""
	if opErr != nil {
		msg = opErr.Error()
		if result == "" {
			result = "error"
		}
	}
	if result == "" {
		result = "ok"
	}
	err := a.store.InsertAudit(r.Context(), store.AuditLog{
		AdminUsername: user,
		Action:        action,
		ObjectType:    objectType,
		ObjectID:      objectID,
		BeforeSummary: jsonRaw(before),
		AfterSummary:  jsonRaw(after),
		Result:        result,
		ErrorMessage:  msg,
	})
	if err != nil {
		slog.Error("audit write failed", "err", err, "action", action, "object_type", objectType, "object_id", objectID)
	}
}

func jsonRaw(v any) []byte {
	if v == nil {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return b
}

func publicToken(k store.Token) store.Token {
	k.Plaintext = ""
	return k
}

func requestRole(r *http.Request) string {
	if v, ok := r.Context().Value(roleKey).(string); ok {
		return v
	}
	return ""
}

func (a *API) tokenOwner(r *http.Request, requested int64) (int64, error) {
	self, err := a.store.AccountID(r.Context(), requestUser(r))
	if err != nil {
		return 0, err
	}
	if requestRole(r) == "user" || requested <= 0 {
		return self, nil
	}
	if _, err := a.store.GetAccount(r.Context(), requested); err != nil {
		return 0, err
	}
	return requested, nil
}

func (a *API) canUseToken(r *http.Request, token store.Token) bool {
	if requestRole(r) != "user" {
		return token.ID != 0
	}
	id, err := a.store.AccountID(r.Context(), requestUser(r))
	return err == nil && token.UserID == id
}

func (a *API) scopedUsage(r *http.Request) (store.UsageFilter, error) {
	f := usageFilter(r)
	if requestRole(r) != "user" {
		return f, nil
	}
	id, err := a.store.AccountID(r.Context(), requestUser(r))
	if err != nil {
		return f, err
	}
	f.UserID = &id
	return f, nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
