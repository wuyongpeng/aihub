package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"aihub/internal/store"
)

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
	slug, family, base, key, status, err := a.store.ProviderUpstream(r.Context(), id)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	_ = status
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(req.TimeoutMS)*time.Millisecond)
	defer cancel()
	items, unsupported, fetchErr := fetchUpstreamModels(ctx, family, base, key, slug)
	if fetchErr != nil || unsupported {
		other := "anthropic"
		if family == "anthropic" {
			other = "openai"
		}
		altItems, altUnsupported, altErr := fetchUpstreamModels(ctx, other, base, key, slug)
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
		reason = "上游不支持模型列表接口"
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

func fetchUpstreamModels(ctx context.Context, family, base, key, slug string) ([]store.UpstreamModel, bool, error) {
	url := strings.TrimRight(base, "/") + "/v1/models"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, false, err
	}
	if family == "anthropic" {
		req.Header.Set("x-api-key", key)
		req.Header.Set("anthropic-version", "2023-06-01")
	} else {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, false, err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	if res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusMethodNotAllowed {
		return nil, true, nil
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, false, fmt.Errorf("上游返回 %d：%s", res.StatusCode, strings.TrimSpace(string(body)))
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
		items = append(items, item)
	}
	if items == nil {
		items = []store.UpstreamModel{}
	}
	return items, false, nil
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
