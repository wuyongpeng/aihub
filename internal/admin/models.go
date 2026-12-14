package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"aihub/internal/catalog"
	"aihub/internal/proxy"
	"aihub/internal/store"
)

// priceCatalog 返回内置的厂商参考价，供控制台展示和手动添加模型时填充成本参考。
func (a *API) priceCatalog(w http.ResponseWriter, r *http.Request) {
	c, err := catalog.Load()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeData(w, 200, catalogInCNY(c))
}

func catalogInCNY(src *catalog.Catalog) catalog.Catalog {
	out := catalog.Catalog{UpdatedAt: src.UpdatedAt, Vendors: make([]catalog.Vendor, len(src.Vendors))}
	for i, vendor := range src.Vendors {
		out.Vendors[i] = vendor
		if vendor.Currency != "USD" {
			continue
		}
		out.Vendors[i].Currency = "CNY"
		models := make([]catalog.ModelPrice, len(vendor.Models))
		for j, model := range vendor.Models {
			model.Input, _ = store.ScaleUSD(model.Input, "USD")
			model.Output, _ = store.ScaleUSD(model.Output, "USD")
			model.CachedInput = store.ScaleUSDPtr(model.CachedInput, "USD")
			models[j] = model
		}
		out.Vendors[i].Models = models
	}
	return out
}

func (a *API) fetchProviderModels(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req struct {
		TimeoutMS int `json:"timeout_ms"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if req.TimeoutMS <= 0 {
		req.TimeoutMS = 15000
	}
	if req.TimeoutMS < 1000 {
		req.TimeoutMS = 1000
	}
	if req.TimeoutMS > 60000 {
		req.TimeoutMS = 60000
	}
	slug, family, prefix, base, key, _, err := a.store.ProviderUpstream(r.Context(), id)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(req.TimeoutMS)*time.Millisecond)
	defer cancel()
	items, unsupported, fetchErr := fetchUpstreamModels(ctx, family, base, prefix, key, slug)
	if fetchErr != nil || unsupported {
		other := "anthropic"
		if family == "anthropic" {
			other = "openai"
		}
		altItems, altUnsupported, altErr := fetchUpstreamModels(ctx, other, base, prefix, key, slug)
		if altErr == nil && !altUnsupported {
			family = other
			items, unsupported, fetchErr = altItems, false, nil
			endpoints := []string{"chat"}
			if family == "anthropic" {
				endpoints = []string{"messages"}
			}
			_ = a.store.SetProviderProtocol(r.Context(), id, family, endpoints)
		}
	}
	reason := ""
	if fetchErr != nil {
		reason = fetchErr.Error()
	}
	if unsupported {
		reason = "上游没有模型列表接口，请手动添加模型名"
	}
	if items == nil {
		items = []store.UpstreamModel{}
	}
	_ = a.store.SaveModelSnapshot(r.Context(), id, fetchErr == nil && !unsupported, reason, items)
	if fetchErr != nil || unsupported {
		writeData(w, 200, map[string]any{
			"ok": false, "unsupported": unsupported, "error": reason, "items": items, "slug": slug, "timeout_ms": req.TimeoutMS,
		})
		return
	}
	if err := a.store.MarkExisting(r.Context(), id, items); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeData(w, 200, map[string]any{"ok": true, "items": items, "slug": slug, "fetched_at": time.Now().UTC().Format(time.RFC3339), "timeout_ms": req.TimeoutMS})
}

func (a *API) importModels(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProviderID      int64              `json:"provider_id"`
		ClientProtocols []string           `json:"client_protocols"`
		Items           []store.ImportItem `json:"items"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ProviderID == 0 || len(req.Items) == 0 {
		writeErr(w, 400, "provider_id and items are required")
		return
	}
	for i := range req.Items {
		if req.Items[i].Currency != "USD" {
			continue
		}
		req.Items[i].InputCost = store.ScaleUSDPtr(req.Items[i].InputCost, "USD")
		req.Items[i].CachedInput = store.ScaleUSDPtr(req.Items[i].CachedInput, "USD")
		req.Items[i].OutputCost = store.ScaleUSDPtr(req.Items[i].OutputCost, "USD")
		req.Items[i].Currency = "CNY"
	}
	results, err := a.store.ImportModels(r.Context(), req.ProviderID, req.ClientProtocols, req.Items)
	if err != nil {
		a.audit(r, "model.import", "model", "", "error", nil, nil, err)
		writeErr(w, 400, err.Error())
		return
	}
	created, exists, failed := 0, 0, 0
	var names []string
	for _, item := range results {
		switch item.Status {
		case "created":
			created++
			names = append(names, item.PublicID)
		case "exists":
			exists++
		default:
			failed++
		}
	}
	summary := fmt.Sprintf("新增 %d，已存在 %d，失败 %d", created, exists, failed)
	if len(names) > 8 {
		names = names[:8]
	}
	a.audit(r, "model.import", "model", strconv.FormatInt(req.ProviderID, 10), "ok", nil, map[string]any{
		"created": created, "exists": exists, "failed": failed, "summary": summary, "public_ids": names,
	}, nil)
	writeData(w, 200, map[string]any{"items": results, "summary": summary})
}

// upstreamPrefixes 是自动识别接口前缀时依次尝试的候选，顺序按常见程度排列。
var upstreamPrefixes = []string{"/v1", "/api/v3", "/api/paas/v4", "/v2", "/compatible-mode/v1", "/v1beta/openai"}

// NormalizePathPrefix 把前缀规范成以 / 开头、不以 / 结尾的形式，空值用默认前缀。
func NormalizePathPrefix(prefix string) string {
	prefix = strings.TrimRight(strings.TrimSpace(prefix), "/")
	if prefix == "" {
		return store.DefaultPathPrefix
	}
	if !strings.HasPrefix(prefix, "/") {
		prefix = "/" + prefix
	}
	return prefix
}

// SplitProviderURL 把连接地址拆成站点地址和接口前缀。
// 没有指定前缀时，地址里的路径就是前缀；以 /chat/completions 或 /models 结尾的地址会先去掉这一段。
// 指定了前缀且地址末尾就是它时，从地址里去掉，避免拼接时重复。
func SplitProviderURL(base, prefix string) (string, string) {
	base = strings.TrimSpace(base)
	if base != "" && !strings.Contains(base, "://") {
		base = "https://" + base
	}
	base = strings.TrimRight(base, "/")
	if prefix != "" {
		prefix = NormalizePathPrefix(prefix)
		if strings.HasSuffix(base, prefix) {
			base = strings.TrimRight(strings.TrimSuffix(base, prefix), "/")
		}
		return base, prefix
	}
	for _, suffix := range []string{"/chat/completions", "/models"} {
		if strings.HasSuffix(base, suffix) {
			base = strings.TrimRight(strings.TrimSuffix(base, suffix), "/")
			break
		}
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return base, store.DefaultPathPrefix
	}
	path := strings.TrimRight(u.Path, "/")
	origin := u.Scheme + "://" + u.Host
	if path == "" {
		return origin, store.DefaultPathPrefix
	}
	return origin, path
}

// applyCatalog 在上游没有返回报价时，用内置价格目录补上参考成本。
func applyCatalog(item *store.UpstreamModel, base string) {
	if item.InputCost != nil || item.OutputCost != nil {
		// 兼容接口里的 pricing 字段按惯例是美元、每 token 计价。
		item.Currency, item.PriceSource = "USD", "upstream"
		return
	}
	if ref := catalog.MatchFor(item.UpstreamModel, base); ref != nil {
		item.InputCost, item.CachedInput, item.OutputCost = &ref.Input, ref.CachedInput, &ref.Output
		item.Currency, item.PriceSource = ref.Currency, "catalog"
		item.CostUnit = ref.Unit
	}
}

func fetchUpstreamModels(ctx context.Context, family, base, prefix, key, slug string) ([]store.UpstreamModel, bool, error) {
	status, body, err := fetchModels(ctx, family, base, prefix, key)
	if err != nil {
		return nil, false, err
	}
	if status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
		return nil, true, nil
	}
	if status < 200 || status >= 300 {
		return nil, false, fmt.Errorf("上游返回 %d：%s", status, snippet(body))
	}
	var payload struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, false, fmt.Errorf("上游模型列表无法解析：%w", err)
	}
	var items []store.UpstreamModel
	for _, row := range payload.Data {
		id, _ := row["id"].(string)
		if id == "" {
			continue
		}
		vendor, modelName := store.SplitUpstream(id)
		if owned, _ := row["owned_by"].(string); vendor == "" && owned != "" {
			vendor = owned
		}
		item := store.UpstreamModel{
			UpstreamModel: id,
			PublicID:      store.PublicID(slug, id),
			Vendor:        vendor,
			ModelName:     modelName,
		}
		item.InputCost, item.OutputCost = upstreamPrices(row)
		applyCatalog(&item, base)
		scaleUpstreamCNY(&item)
		items = append(items, item)
	}
	if items == nil {
		items = []store.UpstreamModel{}
	}
	return items, false, nil
}

func scaleUpstreamCNY(item *store.UpstreamModel) {
	if item.Currency != "USD" {
		return
	}
	item.InputCost = store.ScaleUSDPtr(item.InputCost, "USD")
	item.CachedInput = store.ScaleUSDPtr(item.CachedInput, "USD")
	item.OutputCost = store.ScaleUSDPtr(item.OutputCost, "USD")
	item.Currency = "CNY"
}

func upstreamPrices(row map[string]any) (*float64, *float64) {
	pricing, _ := row["pricing"].(map[string]any)
	if pricing == nil {
		return nil, nil
	}
	return priceNumber(pricing["prompt"]), priceNumber(pricing["completion"])
}

func priceNumber(v any) *float64 {
	switch n := v.(type) {
	case float64:
		// 上游常按每个 token 报价。这里只存成每百万 token 的成本参考。
		scaled := n * 1_000_000
		return &scaled
	case string:
		f, err := strconv.ParseFloat(n, 64)
		if err != nil {
			return nil
		}
		scaled := f * 1_000_000
		return &scaled
	default:
		return nil
	}
}

func (a *API) modelMigrationDiffs(w http.ResponseWriter, r *http.Request) {
	items, err := a.store.ListModelMigrationDiffs(r.Context())
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if items == nil {
		items = []store.MigrationDiff{}
	}
	writeData(w, 200, map[string]any{"items": items})
}

// fetchModels 请求 {地址}{前缀}/models，返回状态码和原始正文，供识别和连通性测试共用。
func fetchModels(ctx context.Context, family, base, prefix, key string) (int, []byte, error) {
	target := proxy.JoinURL(base, prefix, "/models")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return 0, nil, err
	}
	if family == "anthropic" {
		req.Header.Set("x-api-key", key)
		req.Header.Set("anthropic-version", "2023-06-01")
	} else {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	return res.StatusCode, body, nil
}

func snippet(body []byte) string {
	s := strings.Join(strings.Fields(string(body)), " ")
	if len(s) > 200 {
		return s[:200] + "…"
	}
	return s
}
