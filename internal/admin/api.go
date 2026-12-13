// Package admin 提供管理后台的 JSON API。登录态放在 HMAC session cookie 里。
package admin

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"aihub/internal/auth"
	"aihub/internal/store"

	"github.com/go-chi/chi/v5"
	"golang.org/x/crypto/bcrypt"
)

type API struct {
	store  *store.PG
	secret string
}

func New(st *store.PG, secret string) *API {
	return &API{store: st, secret: secret}
}

func (a *API) Routes(r chi.Router) {
	r.Post("/login", a.login)
	r.Post("/logout", a.logout)
	r.Group(func(r chi.Router) {
		r.Use(a.middleware)
		r.Get("/me", a.me)
		r.Get("/overview", a.overview)
		r.Get("/projects", a.listProjects)
		r.Post("/projects", a.createProject)
		r.Get("/projects/{id}", a.getProject)
		r.Put("/projects/{id}", a.updateProject)
		r.Get("/projects/{id}/stats", a.projectStats)
		r.Get("/projects/{id}/tokens", a.listTokens)
		r.Post("/projects/{id}/tokens", a.createToken)
		r.Post("/tokens/{id}/revoke", a.revokeToken)
		r.Get("/end-users", a.listUsers)
		r.Get("/end-users/{id}/sessions", a.listSessions)
		r.Get("/sessions/{id}/records", a.sessionRecords)
		r.Get("/providers", a.listProviders)
		r.Post("/providers", a.createProvider)
		r.Put("/providers/{id}", a.updateProvider)
		r.Delete("/providers/{id}", a.deleteProvider)
		r.Get("/models", a.listModels)
		r.Post("/models", a.createModel)
		r.Put("/models/{id}", a.updateModel)
		r.Delete("/models/{id}", a.deleteModel)
		r.Get("/models/{id}/prices", a.listPrices)
		r.Post("/models/{id}/prices", a.addPrice)
		r.Get("/usage-records", a.listUsage)
		r.Get("/usage-records/{id}", a.getUsage)
	})
}

func (a *API) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(cookieName)
		if err != nil {
			writeErr(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if _, _, err := verify(a.secret, c.Value, time.Now()); err != nil {
			writeErr(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next.ServeHTTP(w, r)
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
	id, hash, err := a.store.AdminByUsername(r.Context(), req.Username)
	if err != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Password)) != nil {
		writeErr(w, http.StatusUnauthorized, "invalid username or password")
		return
	}
	setCookie(w, a.secret, id, req.Username)
	writeJSON(w, http.StatusOK, map[string]any{"username": req.Username})
}

func (a *API) logout(w http.ResponseWriter, r *http.Request) {
	clearCookie(w)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (a *API) me(w http.ResponseWriter, r *http.Request) {
	c, _ := r.Cookie(cookieName)
	_, name, err := verify(a.secret, c.Value, time.Now())
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"username": name})
}

func (a *API) overview(w http.ResponseWriter, r *http.Request) {
	from, to, label := window(r)
	ov, err := a.store.Overview(r.Context(), from, to, label)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, ov)
}

func (a *API) listProjects(w http.ResponseWriter, r *http.Request) {
	items, err := a.store.ListProjects(r.Context())
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

func (a *API) createProject(w http.ResponseWriter, r *http.Request) {
	var project store.Project
	if err := json.NewDecoder(r.Body).Decode(&project); err != nil || project.Name == "" {
		writeErr(w, 400, "name is required")
		return
	}
	got, err := a.store.CreateProject(r.Context(), project)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 201, got)
}

func (a *API) getProject(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	got, err := a.store.GetProject(r.Context(), id)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, 200, got)
}

func (a *API) updateProject(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var project store.Project
	if err := json.NewDecoder(r.Body).Decode(&project); err != nil || project.Name == "" {
		writeErr(w, 400, "name is required")
		return
	}
	project.ID = id
	got, err := a.store.UpdateProject(r.Context(), project)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, 200, got)
}

func (a *API) projectStats(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	from, to, _ := window(r)
	sum, err := a.store.AppStats(r.Context(), id, from, to)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, sum)
}

func (a *API) listTokens(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	items, err := a.store.ListTokens(r.Context(), id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

func (a *API) createToken(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	plain, prefix, hash, err := auth.NewKey()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	k, err := a.store.InsertToken(r.Context(), id, req.Name, prefix, hash)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	k.Plaintext = plain
	writeJSON(w, 201, k)
}

func (a *API) revokeToken(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := a.store.RevokeToken(r.Context(), id); err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]string{"status": "revoked"})
}

func (a *API) listUsers(w http.ResponseWriter, r *http.Request) {
	projectID, err := strconv.ParseInt(r.URL.Query().Get("project_id"), 10, 64)
	if err != nil || projectID <= 0 {
		writeErr(w, 400, "project_id is required")
		return
	}
	items, err := a.store.ListEndUsers(r.Context(), projectID, r.URL.Query().Get("q"))
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

func (a *API) listSessions(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	items, err := a.store.ListSessions(r.Context(), id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

func (a *API) sessionRecords(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	sess, err := a.store.GetSession(r.Context(), id)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	f := usageFilter(r)
	f.ProjectID = &sess.ProjectID
	f.SessionID = sess.ExternalSessionID
	items, total, err := a.store.ListUsage(r.Context(), f)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"items": items, "total": total, "session": sess})
}

func (a *API) listProviders(w http.ResponseWriter, r *http.Request) {
	items, err := a.store.ListProviders(r.Context())
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

func (a *API) createProvider(w http.ResponseWriter, r *http.Request) {
	in, ok := decodeProvider(w, r)
	if !ok {
		return
	}
	got, err := a.store.CreateProvider(r.Context(), in)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 201, got)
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
	got, err := a.store.UpdateProvider(r.Context(), id, in)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, 200, got)
}

func (a *API) deleteProvider(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := a.store.DeleteProvider(r.Context(), id); err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]string{"status": "deleted"})
}

func (a *API) listModels(w http.ResponseWriter, r *http.Request) {
	items, err := a.store.ListAdminModels(r.Context())
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

func (a *API) createModel(w http.ResponseWriter, r *http.Request) {
	in, ok := decodeModel(w, r)
	if !ok {
		return
	}
	got, err := a.store.CreateModel(r.Context(), in)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 201, got)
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
	got, err := a.store.UpdateModel(r.Context(), id, in)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, 200, got)
}

func (a *API) deleteModel(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := a.store.DeleteModel(r.Context(), id); err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]string{"status": "deleted"})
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
	writeJSON(w, 200, map[string]any{"items": items})
}

func (a *API) addPrice(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req struct {
		InputPrice  float64   `json:"input_price"`
		OutputPrice float64   `json:"output_price"`
		EffectiveAt time.Time `json:"effective_at"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "invalid body")
		return
	}
	got, err := a.store.AddPrice(r.Context(), id, req.InputPrice, req.OutputPrice, req.EffectiveAt)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 201, got)
}

func (a *API) listUsage(w http.ResponseWriter, r *http.Request) {
	items, total, err := a.store.ListUsage(r.Context(), usageFilter(r))
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"items": items, "total": total})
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
	writeJSON(w, 200, row)
}

func usageFilter(r *http.Request) store.UsageFilter {
	q := r.URL.Query()
	f := store.UsageFilter{
		ModelAlias: q.Get("model"),
		Protocol:   q.Get("protocol"),
		Status:     q.Get("status"),
		SessionID:  q.Get("session_id"),
		Limit:      atoi(q.Get("limit")),
		Offset:     atoi(q.Get("offset")),
	}
	if v := q.Get("project_id"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			f.ProjectID = &n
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

func decodeProvider(w http.ResponseWriter, r *http.Request) (store.ProviderInput, bool) {
	var req struct {
		Name               string `json:"name"`
		ProtocolFamily     string `json:"protocol_family"`
		SupportsResponses  bool   `json:"supports_responses"`
		BaseURL            string `json:"base_url"`
		UpstreamKey        string `json:"upstream_key"`
		TimeoutFirstByteMs int    `json:"timeout_first_byte_ms"`
		TimeoutIdleMs      int    `json:"timeout_idle_ms"`
		TimeoutTotalMs     int    `json:"timeout_total_ms"`
		Status             string `json:"status"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" || req.BaseURL == "" {
		writeErr(w, 400, "name and base_url are required")
		return store.ProviderInput{}, false
	}
	if req.ProtocolFamily != "openai" && req.ProtocolFamily != "anthropic" {
		writeErr(w, 400, "protocol_family must be openai or anthropic")
		return store.ProviderInput{}, false
	}
	if req.TimeoutFirstByteMs == 0 {
		req.TimeoutFirstByteMs = 30000
	}
	if req.TimeoutIdleMs == 0 {
		req.TimeoutIdleMs = 60000
	}
	if req.TimeoutTotalMs == 0 {
		req.TimeoutTotalMs = 300000
	}
	return store.ProviderInput{
		Name: req.Name, ProtocolFamily: req.ProtocolFamily, SupportsResponses: req.SupportsResponses,
		BaseURL: req.BaseURL, UpstreamKey: req.UpstreamKey,
		TimeoutFirstByteMs: req.TimeoutFirstByteMs, TimeoutIdleMs: req.TimeoutIdleMs, TimeoutTotalMs: req.TimeoutTotalMs,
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
		if p != "chat" && p != "responses" && p != "messages" {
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
	writeErr(w, http.StatusBadRequest, err.Error())
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
