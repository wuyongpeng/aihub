package admin

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"aihub/internal/store"
)

type catalogCache struct {
	mu    sync.Mutex
	items map[int64]cachedCatalogPrice
}

type cachedCatalogPrice struct {
	input     *float64
	output    *float64
	cached    *float64
	reasoning *float64
	currency  string
	exp       time.Time
}

var catalogPrices = catalogCache{items: map[int64]cachedCatalogPrice{}}

func (a *API) catalogModels(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	status := q.Get("status")
	if status == "" {
		status = "available"
	}
	if status != "available" && status != "all" {
		writeErr(w, http.StatusBadRequest, "status must be available or all")
		return
	}
	if requestRole(r) == "user" && status == "all" {
		// 普通用户切换“全部”时可以看到停用模型。默认 status 仍是 available。
	}
	preview := q.Get("preview_as_user") == "1" || q.Get("preview_as_user") == "true"
	if preview && requestRole(r) != "admin" {
		writeErr(w, http.StatusForbidden, "forbidden")
		return
	}

	var token *store.Token
	if raw := q.Get("token_id"); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			writeErr(w, http.StatusNotFound, "not found")
			return
		}
		got, err := a.store.GetToken(r.Context(), id)
		if err != nil {
			writeErr(w, http.StatusNotFound, "not found")
			return
		}
		if !preview {
			// 管理员开启预览后可以用任意令牌查看对方眼中的模型广场；其他情况只能用自己的令牌。
			userID, userErr := a.store.AccountID(r.Context(), requestUser(r))
			if userErr != nil || got.UserID != userID {
				writeErr(w, http.StatusNotFound, "not found")
				return
			}
		}
		token = &got
	}

	rows, err := a.store.ListPlazaModels(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	author := q.Get("author")
	endpoint := q.Get("endpoint")
	category := q.Get("category")
	keyword := strings.ToLower(strings.TrimSpace(q.Get("q")))
	now := time.Now()
	filtered := make([]map[string]any, 0, len(rows))
	authors := map[string]bool{}
	for _, row := range rows {
		endpoints, err := a.store.CatalogEndpoints(r.Context(), row.ID, row.Endpoints)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		price, err := a.catalogPrice(r, row.ID, now)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if row.Author != "" {
			authors[row.Author] = true
		}
		if status == "available" && row.Status != "available" {
			continue
		}
		if author != "" && row.Author != author {
			continue
		}
		if category != "" && row.Category != category {
			continue
		}
		if endpoint != "" && !containsString(endpoints, endpoint) {
			continue
		}
		if keyword != "" && !strings.Contains(strings.ToLower(row.PublicID), keyword) && !strings.Contains(strings.ToLower(row.DisplayName), keyword) {
			continue
		}
		item := map[string]any{
			"id":           row.ID,
			"public_id":    row.PublicID,
			"display_name": row.DisplayName,
			"author":       row.Author,
			"status":       row.Status,
			"endpoints":    endpoints,
			"input_price":  price.input,
			"output_price": price.output,
			"description":  row.Description,
			"category":     row.Category,
			"created_at":   row.CreatedAt,
			"vendor_url":   row.VendorURL,
			"logo_url":     row.LogoURL,
			"capabilities": row.Capabilities,
		}
		if row.ReleasedAt != nil {
			item["released_at"] = row.ReleasedAt
		}
		if row.ContextWindow != nil {
			item["context_window"] = *row.ContextWindow
		}
		if price.currency != "" {
			item["currency"] = price.currency
		}
		if price.cached != nil {
			item["cached_input_price"] = price.cached
		}
		if price.reasoning != nil {
			item["reasoning_price"] = price.reasoning
		}
		if token != nil {
			item["available_for_token"] = tokenCanCall(*token, row, now)
		}
		providers, err := a.store.CatalogProviders(r.Context(), row.ID)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		prices := make([]map[string]any, 0, len(providers))
		since := now.Add(-24 * time.Hour)
		for _, provider := range providers {
			quality, err := a.store.ModelProviderQuality(r.Context(), row.ID, provider.ID, since)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			state := "closed"
			if a.breaker != nil {
				if got, err := a.breaker.State(r.Context(), provider.ID); err == nil && got != "" {
					state = got
				}
			}
			priceRow := map[string]any{
				"provider": provider.Name, "input_price": price.input, "output_price": price.output, "currency": price.currency,
				"circuit_state": state, "state_text": stateText(state), "requests": quality.Requests,
			}
			if quality.Requests > 0 {
				priceRow["error_rate"] = float64(quality.Errors) / float64(quality.Requests)
			}
			if quality.AvgTTFT != nil {
				priceRow["avg_ttft_ms"] = *quality.AvgTTFT
			}
			prices = append(prices, priceRow)
		}
		item["provider_prices"] = prices
		filtered = append(filtered, item)
	}

	page := atoi(q.Get("page"))
	size := atoi(q.Get("page_size"))
	if page <= 0 {
		page = 1
	}
	if size <= 0 {
		size = 20
	}
	if size > 100 {
		size = 100
	}
	total := len(filtered)
	start := (page - 1) * size
	if start > total {
		start = total
	}
	end := start + size
	if end > total {
		end = total
	}
	authorList := make([]string, 0, len(authors))
	for name := range authors {
		authorList = append(authorList, name)
	}
	writeData(w, http.StatusOK, map[string]any{
		"items":     filtered[start:end],
		"page":      page,
		"page_size": size,
		"total":     total,
		"authors":   authorList,
	})
}

func (a *API) catalogPrice(r *http.Request, modelID int64, now time.Time) (cachedCatalogPrice, error) {
	catalogPrices.mu.Lock()
	if hit, ok := catalogPrices.items[modelID]; ok && now.Before(hit.exp) {
		catalogPrices.mu.Unlock()
		return hit, nil
	}
	catalogPrices.mu.Unlock()

	price, err := a.store.CatalogPrice(r.Context(), modelID, now)
	if err != nil {
		return cachedCatalogPrice{}, err
	}
	hit := cachedCatalogPrice{currency: price.Currency, cached: price.Cached, reasoning: price.Reasoning, exp: now.Add(5 * time.Second)}
	if price.OK {
		input, output := price.Input, price.Output
		hit.input = &input
		hit.output = &output
	}
	catalogPrices.mu.Lock()
	catalogPrices.items[modelID] = hit
	catalogPrices.mu.Unlock()
	return hit, nil
}

func tokenCanCall(token store.Token, model store.PlazaModel, now time.Time) bool {
	if token.Status != "active" {
		return false
	}
	if token.ExpiresAt != nil && !token.ExpiresAt.After(now) {
		return false
	}
	p := store.Principal{ModelScopeMode: token.ModelScopeMode, AllowedModels: token.AllowedModels}
	return p.ModelAllowed(model.PublicID) || p.ModelAllowed(model.Alias)
}

func containsString(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}

func catalogJSONKeys(raw []byte) []string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return nil
	}
	var keys []string
	var walk func(any)
	walk = func(node any) {
		switch t := node.(type) {
		case map[string]any:
			for k, child := range t {
				keys = append(keys, k)
				walk(child)
			}
		case []any:
			for _, child := range t {
				walk(child)
			}
		}
	}
	walk(v)
	return keys
}
