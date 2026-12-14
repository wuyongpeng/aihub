package admin

import (
	"net/http"
	"strconv"
	"time"
)

// latencyStats 按模型和供应商给出首包与总时长的分位数，用来对比不同上游的延迟。
func (a *API) latencyStats(w http.ResponseWriter, r *http.Request) {
	days := 7
	if raw := r.URL.Query().Get("days"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 90 {
			days = n
		}
	}
	var userID int64
	if requestRole(r) != "admin" {
		userID, _ = a.store.AccountID(r.Context(), requestUser(r))
	}
	rows, err := a.store.LatencyStats(r.Context(), time.Now().AddDate(0, 0, -days), time.Now(), userID)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if rows == nil {
		rows = []map[string]any{}
	}
	writeData(w, http.StatusOK, map[string]any{"days": days, "items": rows})
}
