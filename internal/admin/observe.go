package admin

import (
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"aihub/internal/ratelimit"

	"github.com/go-chi/chi/v5"
	"gopkg.in/yaml.v3"
)

func (a *API) SetObserve(lim *ratelimit.Limiter, green, yellow float64, messagePath string) {
	a.limiter = lim
	if green <= 0 {
		green = 0.30
	}
	if yellow <= 0 {
		yellow = 0.10
	}
	a.remainGreen = green
	a.remainYellow = yellow
	a.traceCopy = loadTraceMessages(messagePath)
}

func loadTraceMessages(path string) traceMessages {
	var msg traceMessages
	if path != "" {
		if b, err := os.ReadFile(path); err == nil {
			_ = yaml.Unmarshal(b, &msg)
		}
	}
	if msg.Nodes == nil {
		msg.Nodes = map[string]string{}
	}
	if msg.Results == nil {
		msg.Results = map[string]string{"pass": "通过", "fail": "失败", "skipped": "未执行"}
	}
	if msg.Errors == nil {
		msg.Errors = map[string]traceCopyItem{}
	}
	return msg
}

func (a *API) rateLimits(w http.ResponseWriter, r *http.Request) {
	if a.limiter == nil {
		writeErr(w, http.StatusServiceUnavailable, "rate limit status unavailable")
		return
	}
	selfID, err := a.store.AccountID(r.Context(), requestUser(r))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	accountID := selfID
	if requestRole(r) == "admin" {
		raw := r.URL.Query().Get("account_id")
		if raw == "" {
			raw = r.URL.Query().Get("project_id")
		}
		if raw != "" {
			id, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || id <= 0 {
				writeErr(w, http.StatusNotFound, "not found")
				return
			}
			accountID = id
		}
	} else if raw := r.URL.Query().Get("account_id"); raw != "" && raw != strconv.FormatInt(selfID, 10) {
		writeErr(w, http.StatusNotFound, "not found")
		return
	} else if raw := r.URL.Query().Get("project_id"); raw != "" && raw != strconv.FormatInt(selfID, 10) {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	account, err := a.store.GetAccount(r.Context(), accountID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	snap, err := a.limiter.Snapshot(r.Context(), account.ID)
	if err != nil {
		writeData(w, http.StatusOK, map[string]any{
			"account_id": account.ID,
			"account":    account.Username,
			"items":      []any{},
			"empty":      "暂无数据",
		})
		return
	}
	items := []map[string]any{
		limitCard("concurrency", snap.Concurrency, int64(account.Concurrency), a.remainGreen, a.remainYellow, concurrencySummary(snap.Concurrency, account.Concurrency)),
		limitCard("rpm", snap.RPM, int64(account.RPMLimit), a.remainGreen, a.remainYellow, rpmSummary(snap, account.RPMLimit)),
		limitCard("tpm", snap.TPM, int64(account.TPMLimit), a.remainGreen, a.remainYellow, tpmSummary(snap.TPM, account.TPMLimit)),
		limitCard("tpd", snap.TPD, int64(account.TPDLimit), a.remainGreen, a.remainYellow, tpdSummary(snap, account.TPDLimit)),
	}
	items[1]["reset_in_seconds"] = int(snap.RPMReset.Seconds())
	items[2]["estimated"] = true
	items[3]["reset_at"] = snap.TPDResetAt
	out := map[string]any{"account_id": account.ID, "account": account.Username, "items": items}
	if requestRole(r) == "admin" {
		accounts, err := a.store.ListAccounts(r.Context())
		if err == nil {
			list := make([]map[string]any, 0, len(accounts))
			for _, item := range accounts {
				list = append(list, map[string]any{"id": item.ID, "username": item.Username})
			}
			out["accounts"] = list
		}
	}
	writeData(w, http.StatusOK, out)
}

func limitCard(name string, used, limit int64, green, yellow float64, summary string) map[string]any {
	remaining := limit - used
	if limit <= 0 {
		remaining = 0
	}
	if remaining < 0 {
		remaining = 0
	}
	return map[string]any{
		"dimension": name,
		"used":      used,
		"limit":     limit,
		"remaining": remaining,
		"status":    remainStatus(remaining, limit, green, yellow),
		"summary":   summary,
	}
}

func remainStatus(remaining, limit int64, green, yellow float64) string {
	if limit <= 0 {
		return "green"
	}
	if remaining <= 0 {
		return "red"
	}
	ratio := float64(remaining) / float64(limit)
	if ratio >= green {
		return "green"
	}
	if ratio >= yellow {
		return "yellow"
	}
	return "red"
}

func concurrencySummary(used int64, limit int) string {
	if limit <= 0 {
		return "并发未设置上限。"
	}
	left := int64(limit) - used
	if left < 0 {
		left = 0
	}
	return fmt.Sprintf("最多同时进行 %d 个请求，当前还可再发 %d 个。", limit, left)
}

func rpmSummary(snap ratelimit.Snapshot, limit int) string {
	if limit <= 0 {
		return "每分钟请求次数未设置上限。"
	}
	left := int64(limit) - snap.RPM
	if left < 0 {
		left = 0
	}
	sec := int(snap.RPMReset.Seconds())
	if left == int64(limit) {
		return fmt.Sprintf("每分钟最多 %d 次，当前还可发 %d 次。", limit, left)
	}
	return fmt.Sprintf("每分钟最多 %d 次，当前还可发 %d 次，约 %d 秒后恢复。", limit, left, sec)
}

func tpmSummary(used int64, limit int) string {
	if limit <= 0 {
		return "每分钟 Token 未设置上限。当前用量为预估。"
	}
	left := int64(limit) - used
	if left < 0 {
		left = 0
	}
	return fmt.Sprintf("每分钟最多 %d 个 Token，当前还可使用 %d 个。用量为预估，请求中的预占尚未结算。", limit, left)
}

func tpdSummary(snap ratelimit.Snapshot, limit int) string {
	reset := snap.TPDResetAt.In(time.FixedZone("CST", 8*3600)).Format("15:04")
	if limit <= 0 {
		return "今日 Token 未设置上限，将于次日 " + reset + " 重置。"
	}
	left := int64(limit) - snap.TPD
	if left < 0 {
		left = 0
	}
	return fmt.Sprintf("今日最多 %d 个 Token，当前还可使用 %d 个，将于次日 %s 恢复。", limit, left, reset)
}

func (a *API) getTrace(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "request_id")
	if id == "" || strings.Contains(id, "/") {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	row, err := a.store.GetTrace(r.Context(), id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	if requestRole(r) != "admin" {
		owner, err := a.store.AccountID(r.Context(), requestUser(r))
		if err != nil || row.UserID == nil || *row.UserID != owner {
			writeErr(w, http.StatusNotFound, "not found")
			return
		}
	}
	copy := a.traceCopy
	if copy.Nodes == nil {
		copy = loadTraceMessages("trace_messages.yaml")
	}
	stages := make([]map[string]any, 0, len(row.Stages))
	for _, st := range row.Stages {
		item := map[string]any{
			"id":          st.ID,
			"name":        copy.Nodes[st.ID],
			"result":      st.Result,
			"result_text": copy.Results[st.Result],
			"duration_ms": st.DurationMs,
			// 相对请求开始的起点，瀑布图按它定位时间条。
			"started_ms": st.StartedAt.Sub(row.CreatedAt).Milliseconds(),
		}
		if st.StartedAt.Before(row.CreatedAt) {
			item["started_ms"] = int64(0)
		}
		if item["name"] == "" {
			item["name"] = st.ID
		}
		if item["result_text"] == "" {
			item["result_text"] = "未执行"
		}
		if st.Result == "fail" {
			text := copy.Errors[st.ErrorCode]
			if text.Reason == "" {
				text = copy.Errors["default"]
			}
			item["reason"] = text.Reason
			item["advice"] = text.Advice
		}
		if st.ID == "route" || st.ID == "connect" || st.ID == "first_byte" || st.ID == "stream" {
			if row.Provider != "" {
				item["provider"] = row.Provider
			}
			if row.UpstreamModel != "" {
				item["upstream_model"] = row.UpstreamModel
			}
		}
		stages = append(stages, item)
	}
	attempts := make([]map[string]any, 0, len(row.Attempts))
	for _, at := range row.Attempts {
		item := map[string]any{
			"provider": at.Provider, "upstream_model": at.UpstreamModel,
			"result": at.Result, "result_text": copy.Results[at.Result],
			"duration_ms": at.DurationMs, "switched_to": at.SwitchedTo,
		}
		if at.Result == "fail" {
			text := copy.Errors[at.ErrorCode]
			if text.Reason == "" {
				text = copy.Errors["default"]
			}
			item["reason"] = text.Reason
			item["advice"] = text.Advice
		}
		attempts = append(attempts, item)
	}
	out := map[string]any{
		"request_id":     row.RequestID,
		"status":         row.Status,
		"error_code":     row.ErrorCode,
		"provider":       row.Provider,
		"upstream_model": row.UpstreamModel,
		"stages":         stages,
		"attempts":       attempts,
		"latency":        row.Latency,
	}
	if row.Stream != nil {
		out["stream"] = row.Stream
	}
	if row.Conversion != nil {
		out["conversion"] = row.Conversion
	}
	if requestRole(r) == "admin" && row.UpstreamError != "" {
		out["upstream_error_summary"] = redactUpstream(row.UpstreamError)
	}
	if u, err := a.store.UsageByRequest(r.Context(), row.RequestID); err == nil {
		out["usage"] = u
	}
	if p, err := a.store.GetPayload(r.Context(), row.RequestID); err == nil {
		out["payload"] = map[string]any{
			"request": p.Request, "response": p.Response,
			"request_truncated": p.RequestTruncated, "response_truncated": p.ResponseTruncated,
		}
	}
	writeData(w, http.StatusOK, out)
}

func statusText(status string) string {
	if status == "success" {
		return "成功"
	}
	return "失败"
}
