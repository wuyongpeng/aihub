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
