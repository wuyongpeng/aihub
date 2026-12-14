package admin

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"aihub/internal/store"
)

func (a *API) listAllTokens(w http.ResponseWriter, r *http.Request) {
	page, size := pageOf(r)
	var userID *int64
	if requestRole(r) == "user" {
		id, err := a.store.AccountID(r.Context(), requestUser(r))
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		userID = &id
	} else if v := r.URL.Query().Get("user_id"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			writeErr(w, 400, "invalid user_id")
			return
		}
		userID = &n
	}
	items, err := a.store.ListTokensFiltered(r.Context(), userID, r.URL.Query().Get("status"))
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	total := int64(len(items))
	start := (page - 1) * size
	if start > len(items) {
		start = len(items)
	}
	end := start + size
	if end > len(items) {
		end = len(items)
	}
	writeData(w, 200, paged(items[start:end], page, size, total))
}

func (a *API) updateToken(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	before, err := a.store.GetToken(r.Context(), id)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if !a.canUseToken(r, before) {
		writeErr(w, 404, "not found")
		return
	}
	var req struct {
		Name           string     `json:"name"`
		ExpiresAt      *time.Time `json:"expires_at"`
		ClearExpires   bool       `json:"clear_expires"`
		ModelScopeMode string     `json:"model_scope_mode"`
		AllowedModels  []string   `json:"allowed_models"`
		CapturePayload *bool      `json:"capture_payload"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "invalid body")
		return
	}
	if req.Name == "" {
		req.Name = before.Name
	}
	if req.ModelScopeMode == "" {
		req.ModelScopeMode = before.ModelScopeMode
	}
	if req.ModelScopeMode != "all" && req.ModelScopeMode != "allowlist" {
		writeErr(w, 400, "model_scope_mode must be all or allowlist")
		return
	}
	if req.AllowedModels == nil {
		req.AllowedModels = before.AllowedModels
	}
	got, err := a.store.UpdateToken(r.Context(), id, store.TokenPatch{
		Name: req.Name, ExpiresAt: req.ExpiresAt, ClearExpires: req.ClearExpires,
		ModelScopeMode: req.ModelScopeMode, AllowedModels: req.AllowedModels, CapturePayload: req.CapturePayload,
	})
	if err != nil {
		a.audit(r, "token.update", "token", strconv.FormatInt(id, 10), "error", publicToken(before), nil, err)
		writeStoreErr(w, err)
		return
	}
	a.audit(r, "token.update", "token", strconv.FormatInt(id, 10), "ok", publicToken(before), publicToken(got), nil)
	writeData(w, 200, got)
}

func (a *API) disableToken(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	before, err := a.store.GetToken(r.Context(), id)
	if err != nil || !a.canUseToken(r, before) {
		writeErr(w, 404, "not found")
		return
	}
	if err := a.store.DisableToken(r.Context(), id); err != nil {
		a.audit(r, "token.disable", "token", strconv.FormatInt(id, 10), "error", publicToken(before), nil, err)
		writeStoreErr(w, err)
		return
	}
	after, _ := a.store.GetToken(r.Context(), id)
	a.audit(r, "token.disable", "token", strconv.FormatInt(id, 10), "ok", publicToken(before), publicToken(after), nil)
	writeData(w, 200, map[string]string{"status": "disabled"})
}

func (a *API) deleteToken(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	before, err := a.store.GetToken(r.Context(), id)
	if err != nil || !a.canUseToken(r, before) {
		writeErr(w, 404, "not found")
		return
	}
	if err := a.store.DeleteToken(r.Context(), id); err != nil {
		a.audit(r, "token.delete", "token", strconv.FormatInt(id, 10), "error", publicToken(before), nil, err)
		writeStoreErr(w, err)
		return
	}
	a.audit(r, "token.delete", "token", strconv.FormatInt(id, 10), "ok", publicToken(before), nil, nil)
	writeData(w, 200, map[string]string{"status": "deleted"})
}

func (a *API) gatewayEndpoint(w http.ResponseWriter, r *http.Request) {
	base := strings.TrimRight(a.publicBaseURL, "/")
	source := "config"
	if base == "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		if xf := r.Header.Get("X-Forwarded-Proto"); xf != "" {
			scheme = xf
		}
		base = scheme + "://" + r.Host
		source = "request_host"
	}
	dbErr := a.store.Ping(r.Context())
	var redisErr error
	if a.pingRedis != nil {
		redisErr = a.pingRedis(r.Context())
	}
	health := "ok"
	if dbErr != nil {
		health = "error"
	} else if redisErr != nil {
		health = "degraded"
	}
	writeData(w, 200, map[string]any{
		"base_url":    base,
		"source":      source,
		"version":     a.version,
		"health":      health,
		"healthz_url": base + "/healthz",
		"protocols": []map[string]string{
			{"name": "chat", "method": "POST", "path": "/v1/chat/completions", "url": base + "/v1/chat/completions"},
			{"name": "responses", "method": "POST", "path": "/v1/responses", "url": base + "/v1/responses"},
			{"name": "messages", "method": "POST", "path": "/v1/messages", "url": base + "/v1/messages"},
		},
	})
}

func (a *API) modelEndpoints(w http.ResponseWriter, r *http.Request) {
	page, size := pageOf(r)
	var modelID *int64
	if raw := r.URL.Query().Get("model_id"); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			writeErr(w, 400, "invalid model id")
			return
		}
		modelID = &id
	}
	items, total, err := a.store.ListModelEndpoints(r.Context(), modelID, size, (page-1)*size)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeData(w, 200, paged(items, page, size, total))
}

func (a *API) listAudit(w http.ResponseWriter, r *http.Request) {
	page, size := pageOf(r)
	items, total, err := a.store.ListAudit(r.Context(), size, (page-1)*size)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeData(w, 200, paged(items, page, size, total))
}

func (a *API) testProvider(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	items, err := a.store.ListProviders(r.Context())
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	var found *store.Provider
	for i := range items {
		if items[i].ID == id {
			found = &items[i]
			break
		}
	}
	if found == nil {
		writeErr(w, 404, "not found")
		return
	}
	beforeStatus := found.Status
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, found.BaseURL, nil)
	if err != nil {
		a.audit(r, "provider.test", "provider", strconv.FormatInt(id, 10), "error", map[string]string{"status": beforeStatus}, nil, err)
		writeErr(w, 400, "invalid base_url")
		return
	}
	started := time.Now()
	res, err := http.DefaultClient.Do(req)
	latency := time.Since(started).Milliseconds()
	if err != nil {
		a.audit(r, "provider.test", "provider", strconv.FormatInt(id, 10), "error", map[string]string{"status": beforeStatus}, map[string]any{"ok": false}, err)
		writeData(w, 200, map[string]any{"ok": false, "latency_ms": latency, "error": err.Error()})
		return
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1024))
	after, _ := a.store.ListProviders(r.Context())
	status := beforeStatus
	for _, p := range after {
		if p.ID == id {
			status = p.Status
		}
	}
	a.audit(r, "provider.test", "provider", strconv.FormatInt(id, 10), "ok", map[string]string{"status": beforeStatus}, map[string]any{"ok": true, "status_code": res.StatusCode, "status": status}, nil)
	writeData(w, 200, map[string]any{"ok": true, "latency_ms": latency, "status_code": res.StatusCode, "enabled_status": status})
}
