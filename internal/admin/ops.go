package admin

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"aihub/internal/breaker"
	"aihub/internal/store"
)

var (
	secretPattern = regexp.MustCompile(`(?i)(sk-[A-Za-z0-9_\-]{6,}|bearer\s+[A-Za-z0-9._\-]+|api[_-]?key[=:]\s*\S+)`)
	urlPattern    = regexp.MustCompile(`https?://[^\s]+`)
	hostPattern   = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}(?::\d+)?\b`)
)

func (a *API) SetBreaker(br *breaker.Breaker) { a.breaker = br }

func redactUpstream(msg string) string {
	msg = secretPattern.ReplaceAllString(msg, "[已隐藏]")
	msg = urlPattern.ReplaceAllString(msg, "[地址已隐藏]")
	msg = hostPattern.ReplaceAllString(msg, "[地址已隐藏]")
	if len(msg) > 240 {
		msg = msg[:240]
	}
	return strings.TrimSpace(msg)
}

func (a *API) providerHealth(w http.ResponseWriter, r *http.Request) {
	window := r.URL.Query().Get("window")
	if window == "" {
		window = "24h"
	}
	if window != "24h" && window != "1h" {
		writeErr(w, http.StatusBadRequest, "window must be 24h or 1h")
		return
	}
	providers, err := a.store.ListProviderNames(r.Context())
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	items := make([]map[string]any, 0, len(providers))
	for _, p := range providers {
		state := "closed"
		if a.breaker != nil {
			if got, err := a.breaker.State(r.Context(), p.ID); err == nil && got != "" {
				state = got
			}
		}
		series, err := a.store.ProviderSeries(r.Context(), p.ID, window, time.Now())
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		var requests, errors int64
		var ttftSum float64
		var ttftN int
		points := make([]map[string]any, 0, len(series))
		for _, row := range series {
			requests += row.Requests
			errors += row.Errors
			point := map[string]any{"bucket": row.Bucket, "requests": row.Requests, "errors": row.Errors, "error_rate": row.ErrorRate}
			if row.AvgTTFT != nil {
				point["avg_ttft_ms"] = *row.AvgTTFT
				ttftSum += *row.AvgTTFT
				ttftN++
			}
			points = append(points, point)
		}
		item := map[string]any{
			"id": p.ID, "name": p.Name, "state": state, "state_text": stateText(state),
			"requests": requests, "errors": errors, "series": points,
		}
		if requests > 0 {
			item["error_rate"] = float64(errors) / float64(requests)
		}
		if ttftN > 0 {
			item["avg_ttft_ms"] = ttftSum / float64(ttftN)
		}
		items = append(items, item)
	}
	writeData(w, 200, map[string]any{"window": window, "items": items})
}

func stateText(state string) string {
	switch state {
	case "open":
		return "熔断中"
	case "half_open":
		return "试探中"
	default:
		return "正常"
	}
}

func (a *API) costTrend(w http.ResponseWriter, r *http.Request) {
	accountID, err := a.store.AccountID(r.Context(), requestUser(r))
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if requestRole(r) == "admin" {
		if raw := r.URL.Query().Get("account_id"); raw != "" {
			id, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || id <= 0 {
				writeErr(w, 404, "not found")
				return
			}
			accountID = id
		}
	} else if raw := r.URL.Query().Get("account_id"); raw != "" && raw != strconv.FormatInt(accountID, 10) {
		writeErr(w, 404, "not found")
		return
	}
	account, err := a.store.GetAccount(r.Context(), accountID)
	if err != nil {
		writeErr(w, 404, "not found")
		return
	}
	rows, err := a.store.CostTrend(r.Context(), account.ID, time.Now())
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeData(w, 200, map[string]any{"account_id": account.ID, "tpd_limit": account.TPDLimit, "items": rows})
}

func (a *API) ownEndUser(r *http.Request, endUserID int64) (bool, error) {
	if requestRole(r) != "user" {
		return true, nil
	}
	owner, err := a.store.EndUserAccount(r.Context(), endUserID)
	if err != nil {
		return false, err
	}
	self, err := a.store.AccountID(r.Context(), requestUser(r))
	if err != nil {
		return false, err
	}
	return owner == self, nil
}

var _ = store.ErrNotFound
