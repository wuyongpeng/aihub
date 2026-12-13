package admin

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"aihub/internal/store"

	"github.com/go-chi/chi/v5"
)

type sortSetting struct {
	Value  string `json:"value"`
	Source string `json:"source"`
}

type modelSetting struct {
	ID     *int64 `json:"id"`
	Alias  string `json:"alias"`
	Status string `json:"status"`
	Source string `json:"source"`
}

func (a *API) listRouting(w http.ResponseWriter, r *http.Request) {
	role, _ := r.Context().Value(roleKey).(string)
	if role == "user" {
		a.userRouting(w, r)
		return
	}
	a.adminRouting(w, r)
}

func (a *API) getGlobalRouting(w http.ResponseWriter, r *http.Request) {
	view, err := a.routingState(r)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeData(w, 200, view.global)
}

func (a *API) putGlobalRouting(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SortStrategy   string `json:"sort_strategy"`
		DefaultModelID *int64 `json:"default_model_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	if req.SortStrategy == "" {
		req.SortStrategy = "price"
	}
	if msg := sortWritable(req.SortStrategy); msg != "" {
		writeErr(w, 400, msg)
		return
	}
	models, err := a.store.ListCatalogModels(r.Context())
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if _, msg := requireActiveModel(models, req.DefaultModelID); msg != "" {
		writeErr(w, 400, msg)
		return
	}
	before, err := a.routingState(r)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	user := requestUser(r)
	if err := a.store.UpsertGlobalPolicy(r.Context(), req.SortStrategy, req.DefaultModelID, user); err != nil {
		a.audit(r, "routing_policy.update", "routing_policy", "global", "error", policySummary(before.global.Sort, before.global.Model), nil, err)
		writeErr(w, 500, err.Error())
		return
	}
	after, err := a.routingState(r)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	a.audit(r, "routing_policy.update", "routing_policy", "global", "ok", policySummary(before.global.Sort, before.global.Model), policySummary(after.global.Sort, after.global.Model), nil)
	writeData(w, 200, after.global)
}

func (a *API) putUserRouting(w http.ResponseWriter, r *http.Request) {
	userID, err := strconv.ParseInt(chi.URLParam(r, "user_id"), 10, 64)
	if err != nil || userID <= 0 {
		writeErr(w, 400, "invalid user id")
		return
	}
	var req struct {
		SortStrategy   *string `json:"sort_strategy"`
		DefaultModelID *int64  `json:"default_model_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	if req.SortStrategy != nil {
		if msg := sortWritable(*req.SortStrategy); msg != "" {
			writeErr(w, 400, msg)
			return
		}
	}
	if _, err := a.store.GetAccount(r.Context(), userID); err != nil {
		writeStoreErr(w, err)
		return
	}
	models, err := a.store.ListCatalogModels(r.Context())
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if _, msg := requireActiveModel(models, req.DefaultModelID); msg != "" {
		writeErr(w, 400, msg)
		return
	}
	before, err := a.userSetting(r, userID, models)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	user := requestUser(r)
	if req.SortStrategy == nil && req.DefaultModelID == nil {
		err = a.store.DeleteUserPolicy(r.Context(), userID)
	} else {
		err = a.store.UpsertUserPolicy(r.Context(), userID, req.SortStrategy, req.DefaultModelID, user)
	}
	if err != nil {
		a.audit(r, "routing_policy.update", "routing_policy", strconv.FormatInt(userID, 10), "error", before, nil, err)
		writeErr(w, 500, err.Error())
		return
	}
	after, err := a.userSetting(r, userID, models)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	a.audit(r, "routing_policy.update", "routing_policy", strconv.FormatInt(userID, 10), "ok", before, after, nil)
	writeData(w, 200, after)
}

func (a *API) putSelfRouting(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SortStrategy   string `json:"sort_strategy"`
		DefaultModelID *int64 `json:"default_model_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	if req.SortStrategy == "" {
		req.SortStrategy = "price"
	}
	if msg := sortWritable(req.SortStrategy); msg != "" {
		writeErr(w, 400, msg)
		return
	}
	user := requestUser(r)
	projectID, err := a.store.AccountID(r.Context(), user)
	if err != nil {
		writeErr(w, 400, "当前账号不存在")
		return
	}
	row, err := a.store.UserPolicy(r.Context(), projectID)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if row.Has && !row.WrittenByUser() {
		writeErr(w, 403, "由管理员设置，不能修改")
		return
	}
	models, err := a.store.ListCatalogModels(r.Context())
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	alias, msg := requireActiveModel(models, req.DefaultModelID)
	if msg != "" {
		writeErr(w, 400, msg)
		return
	}
	if req.DefaultModelID != nil {
		ok, err := a.store.TokenAllowsAlias(r.Context(), projectID, alias)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		if !ok {
			writeErr(w, 400, "所选模型不在当前令牌的可用范围内")
			return
		}
	}
	before, err := a.userView(r, projectID, models)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	sort := req.SortStrategy
	if err := a.store.UpsertUserPolicy(r.Context(), projectID, &sort, req.DefaultModelID, user); err != nil {
		a.audit(r, "routing_policy.update", "routing_policy", "self", "error", policySummary(before.Sort, before.Model), nil, err)
		writeErr(w, 500, err.Error())
		return
	}
	after, err := a.userView(r, projectID, models)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	a.audit(r, "routing_policy.update", "routing_policy", "self", "ok", policySummary(before.Sort, before.Model), policySummary(after.Sort, after.Model), nil)
	writeData(w, 200, after)
}

type routingGlobal struct {
	Sort      sortSetting  `json:"sort_strategy"`
	Model     modelSetting `json:"default_model"`
	UpdatedAt *time.Time   `json:"updated_at"`
	UpdatedBy string       `json:"updated_by"`
}

type routingAccount struct {
	UserID   int64        `json:"user_id"`
	Username string       `json:"username"`
	Sort        sortSetting  `json:"sort_strategy"`
	Model       modelSetting `json:"default_model"`
	UpdatedAt   *time.Time   `json:"updated_at"`
	UpdatedBy   string       `json:"updated_by"`
	ReadOnly    bool         `json:"read_only"`
}

type userRoutingView struct {
	View      string               `json:"view"`
	ReadOnly  bool                 `json:"read_only"`
	Notice    string               `json:"notice,omitempty"`
	Sort      sortSetting          `json:"sort_strategy"`
	Model     modelSetting         `json:"default_model"`
	UpdatedAt *time.Time           `json:"updated_at"`
	Models    []store.CatalogModel `json:"models"`
}

type adminRoutingView struct {
	View     string               `json:"view"`
	Global   routingGlobal        `json:"global"`
	Users    []routingAccount     `json:"users"`
	Page     int                  `json:"page"`
	PageSize int                  `json:"page_size"`
	Total    int                  `json:"total"`
	Models   []store.CatalogModel `json:"models"`
}

type routingState struct {
	global   routingGlobal
	users    []routingAccount
	models   []store.CatalogModel
}

func (a *API) adminRouting(w http.ResponseWriter, r *http.Request) {
	state, err := a.routingState(r)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	page, size := pageOf(r)
	total := len(state.users)
	start := (page - 1) * size
	if start > total {
		start = total
	}
	end := start + size
	if end > total {
		end = total
	}
	items := state.users[start:end]
	if items == nil {
		items = []routingAccount{}
	}
	writeData(w, 200, adminRoutingView{
		View: "admin", Global: state.global, Users: items,
		Page: page, PageSize: size, Total: total, Models: state.models,
	})
}

func (a *API) userRouting(w http.ResponseWriter, r *http.Request) {
	projectID, err := a.store.AccountID(r.Context(), requestUser(r))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, 400, "当前账号不存在")
		return
	}
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	models, err := a.store.ListCatalogModels(r.Context())
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	view, err := a.userView(r, projectID, models)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeData(w, 200, view)
}

func (a *API) userView(r *http.Request, projectID int64, models []store.CatalogModel) (userRoutingView, error) {
	global, byUser, err := a.store.AllPolicies(r.Context())
	if err != nil {
		return userRoutingView{}, err
	}
	row := byUser[projectID]
	sortName, sortSource, modelID, modelSource := storeMerge(row, global)
	alias, status := modelFacts(models, modelID)
	readOnly := row.Has && !row.WrittenByUser()
	notice := ""
	if readOnly {
		notice = "由管理员设置"
	}
	options, err := a.selectableModels(r, projectID, models, modelID, alias, status)
	if err != nil {
		return userRoutingView{}, err
	}
	var updated *time.Time
	if row.Has {
		t := row.UpdatedAt
		updated = &t
	} else if global.Has {
		t := global.UpdatedAt
		updated = &t
	}
	return userRoutingView{
		View: "user", ReadOnly: readOnly, Notice: notice,
		Sort:      sortSetting{Value: sortName, Source: sortSource},
		Model:     modelSetting{ID: modelID, Alias: alias, Status: status, Source: modelSource},
		UpdatedAt: updated, Models: options,
	}, nil
}

func (a *API) selectableModels(r *http.Request, projectID int64, models []store.CatalogModel, currentID *int64, alias, status string) ([]store.CatalogModel, error) {
	var out []store.CatalogModel
	for _, m := range models {
		if m.Status != "active" {
			continue
		}
		ok, err := a.store.TokenAllowsAlias(r.Context(), projectID, m.Alias)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, m)
		}
	}
	if currentID != nil && status != "" && status != "active" {
		out = append(out, store.CatalogModel{ID: *currentID, Alias: alias, Status: status})
	}
	if out == nil {
		out = []store.CatalogModel{}
	}
	return out, nil
}

func (a *API) routingState(r *http.Request) (routingState, error) {
	models, err := a.store.ListCatalogModels(r.Context())
	if err != nil {
		return routingState{}, err
	}
	accounts, err := a.store.ListAccounts(r.Context())
	if err != nil {
		return routingState{}, err
	}
	global, byUser, err := a.store.AllPolicies(r.Context())
	if err != nil {
		return routingState{}, err
	}
	state := routingState{models: activeModels(models), global: globalSetting(global, models)}
	for _, p := range accounts {
		row := byUser[p.ID]
		sortName, sortSource, modelID, modelSource := storeMerge(row, global)
		alias, status := modelFacts(models, modelID)
		item := routingAccount{
			UserID: p.ID, Username: p.Username,
			Sort:  sortSetting{Value: sortName, Source: sortSource},
			Model: modelSetting{ID: modelID, Alias: alias, Status: status, Source: modelSource},
		}
		if row.Has {
			t := row.UpdatedAt
			item.UpdatedAt = &t
			item.UpdatedBy = row.UpdatedBy
			item.ReadOnly = !row.WrittenByUser()
		}
		state.users = append(state.users, item)
	}
	if state.users == nil {
		state.users = []routingAccount{}
	}
	return state, nil
}

func (a *API) userSetting(r *http.Request, userID int64, models []store.CatalogModel) (map[string]any, error) {
	global, byUser, err := a.store.AllPolicies(r.Context())
	if err != nil {
		return nil, err
	}
	row := byUser[userID]
	sortName, sortSource, modelID, modelSource := storeMerge(row, global)
	alias, status := modelFacts(models, modelID)
	return policySummary(sortSetting{Value: sortName, Source: sortSource}, modelSetting{ID: modelID, Alias: alias, Status: status, Source: modelSource}), nil
}

func globalSetting(row store.PolicyRecord, models []store.CatalogModel) routingGlobal {
	sortName, sortSource, modelID, modelSource := storeMerge(store.PolicyRecord{}, row)
	alias, status := modelFacts(models, modelID)
	out := routingGlobal{
		Sort:  sortSetting{Value: sortName, Source: sortSource},
		Model: modelSetting{ID: modelID, Alias: alias, Status: status, Source: modelSource},
	}
	if row.Has {
		t := row.UpdatedAt
		out.UpdatedAt = &t
		out.UpdatedBy = row.UpdatedBy
	}
	return out
}

func storeMerge(account, global store.PolicyRecord) (string, string, *int64, string) {
	return store.MergePolicy(account, global)
}

func modelFacts(models []store.CatalogModel, id *int64) (string, string) {
	if id == nil {
		return "", ""
	}
	for _, m := range models {
		if m.ID == *id {
			return m.Alias, m.Status
		}
	}
	return "", ""
}

func activeModels(models []store.CatalogModel) []store.CatalogModel {
	var out []store.CatalogModel
	for _, m := range models {
		if m.Status == "active" {
			out = append(out, m)
		}
	}
	if out == nil {
		out = []store.CatalogModel{}
	}
	return out
}

func requireActiveModel(models []store.CatalogModel, id *int64) (string, string) {
	if id == nil {
		return "", ""
	}
	alias, status := modelFacts(models, id)
	if alias == "" || status != "active" {
		return "", "所选模型不存在或未启用"
	}
	return alias, ""
}

func sortWritable(strategy string) string {
	switch strategy {
	case "price":
		return ""
	case "throughput", "latency":
		return "吞吐量优先和延迟最低仍是规划中"
	default:
		return "未知的排序策略"
	}
}

func policySummary(sort sortSetting, model modelSetting) map[string]any {
	return map[string]any{
		"sort_strategy":        sort.Value,
		"sort_source":          sort.Source,
		"default_model_id":     model.ID,
		"default_model":        model.Alias,
		"default_model_status": model.Status,
		"default_model_source": model.Source,
	}
}

func requestUser(r *http.Request) string {
	if v, ok := r.Context().Value(userKey).(string); ok && v != "" {
		return v
	}
	return "unknown"
}
