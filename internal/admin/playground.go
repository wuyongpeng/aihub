package admin

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"aihub/internal/store"
	"aihub/internal/usage"
)

type bufferWriter struct {
	header http.Header
	code   int
	buf    bytes.Buffer
}

func (b *bufferWriter) Header() http.Header {
	if b.header == nil {
		b.header = make(http.Header)
	}
	return b.header
}

func (b *bufferWriter) WriteHeader(code int) {
	if b.code == 0 {
		b.code = code
	}
}

func (b *bufferWriter) Write(p []byte) (int, error) {
	if b.code == 0 {
		b.code = http.StatusOK
	}
	return b.buf.Write(p)
}

func (b *bufferWriter) Flush() {}

func (a *API) playground(w http.ResponseWriter, r *http.Request) {
	if a.gateway == nil {
		writeErr(w, http.StatusServiceUnavailable, "gateway is not available")
		return
	}
	var req struct {
		Protocol string          `json:"protocol"`
		TokenID  int64           `json:"token_id"`
		Body     json.RawMessage `json:"body"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	protocol := req.Protocol
	if protocol == "" {
		protocol = "chat"
	}
	path := ""
	switch protocol {
	case "chat":
		path = "/v1/chat/completions"
	case "responses":
		path = "/v1/responses"
	case "messages":
		path = "/v1/messages"
	default:
		writeErr(w, http.StatusBadRequest, "protocol must be chat, responses or messages")
		return
	}
	if len(req.Body) == 0 || !json.Valid(req.Body) {
		writeErr(w, http.StatusBadRequest, "body must be a JSON object")
		return
	}

	principal, tokenName, err := a.playgroundPrincipal(r, req.TokenID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	gwReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, path, bytes.NewReader(req.Body))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	gwReq.Header.Set("Content-Type", "application/json")
	if rid := r.Header.Get("X-Request-Id"); rid != "" {
		gwReq.Header.Set("X-Request-Id", rid)
	}
	var rec usage.Record
	buf := &bufferWriter{}
	a.gateway.HandleConsole(buf, gwReq, protocol, principal, &rec)
	raw := buf.buf.String()
	status := buf.code
	if status == 0 {
		status = http.StatusOK
	}
	writeData(w, http.StatusOK, map[string]any{
		"http_status": status,
		"request_id":  rec.RequestID,
		"protocol":    protocol,
		"token_id":    principal.TokenID,
		"token_name":  tokenName,
		"stream":      rec.IsStream,
		"text":        playgroundText(protocol, raw),
		"raw":         raw,
		"debug":       playgroundDebug(rec),
	})
}

func (a *API) playgroundPrincipal(r *http.Request, tokenID int64) (*store.Principal, string, error) {
	userID, err := a.store.AccountID(r.Context(), requestUser(r))
	if err != nil {
		return nil, "", err
	}
	var token store.Token
	if tokenID == 0 {
		items, err := a.store.ListTokens(r.Context(), userID)
		if err != nil {
			return nil, "", err
		}
		found := false
		for _, item := range items {
			if item.Status == "active" && (item.ExpiresAt == nil || item.ExpiresAt.After(time.Now())) {
				token = item
				found = true
				break
			}
		}
		if !found {
			return nil, "", errString("请先创建启用中的令牌")
		}
	} else {
		token, err = a.store.GetToken(r.Context(), tokenID)
		if err != nil {
			return nil, "", errString("令牌不存在")
		}
		if requestRole(r) != "admin" && token.UserID != userID {
			return nil, "", errString("令牌不存在")
		}
		if token.Status != "active" {
			return nil, "", errString("令牌未启用")
		}
	}
	return &store.Principal{
		UserID:         token.UserID,
		Name:           token.Username,
		TokenID:        token.ID,
		ExpiresAt:      token.ExpiresAt,
		ModelScopeMode: token.ModelScopeMode,
		AllowedModels:  token.AllowedModels,
	}, token.Name, nil
}

type errString string

func (e errString) Error() string { return string(e) }

func playgroundDebug(rec usage.Record) map[string]any {
	return map[string]any{
		"status":           rec.Status,
		"error_code":       rec.ErrorCode,
		"http_status":      rec.HTTPStatus,
		"requested_model":  rec.RequestedModel,
		"model":            rec.ModelAlias,
		"public_id":        rec.PublicID,
		"provider":         rec.Provider,
		"upstream_model":   rec.UpstreamModel,
		"upstream_request": rec.UpstreamRequestID,
		"retry_count":      rec.RetryCount,
		"sort_strategy":    rec.SortStrategy,
		"finish_reason":    rec.FinishReason,
		"input_tokens":     rec.InputTokens,
		"output_tokens":    rec.OutputTokens,
		"total_tokens":     rec.TotalTokens,
		"cached_tokens":    rec.CachedInputTokens,
		"reasoning_tokens": rec.ReasoningTokens,
		"input_price":      rec.InputPrice,
		"output_price":     rec.OutputPrice,
		"cost":             rec.Cost,
		"duration_ms":      rec.TotalDurationMs,
		"gateway_ttft_ms":  rec.GatewayTTFTMs,
		"upstream_ttft_ms": rec.UpstreamTTFTMs,
		"user_id":          rec.UserID,
		"token_id":         rec.TokenID,
	}
}

func playgroundText(protocol, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.Contains(raw, "data:") {
		return streamText(protocol, raw)
	}
	var payload map[string]any
	if json.Unmarshal([]byte(raw), &payload) != nil {
		return ""
	}
	switch protocol {
	case "responses":
		return responsesText(payload)
	case "messages":
		return messagesText(payload)
	default:
		return chatText(payload)
	}
}

func chatText(payload map[string]any) string {
	choices, _ := payload["choices"].([]any)
	if len(choices) == 0 {
		return ""
	}
	choice, _ := choices[0].(map[string]any)
	msg, _ := choice["message"].(map[string]any)
	return contentText(msg["content"])
}

func responsesText(payload map[string]any) string {
	if s, ok := payload["output_text"].(string); ok && s != "" {
		return s
	}
	output, _ := payload["output"].([]any)
	var b strings.Builder
	for _, item := range output {
		obj, _ := item.(map[string]any)
		b.WriteString(contentText(obj["content"]))
	}
	return b.String()
}

func messagesText(payload map[string]any) string {
	return contentText(payload["content"])
}

func contentText(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []any:
		var b strings.Builder
		for _, item := range t {
			obj, _ := item.(map[string]any)
			if s, ok := obj["text"].(string); ok {
				b.WriteString(s)
			}
		}
		return b.String()
	default:
		return ""
	}
}

func streamText(protocol, raw string) string {
	var b strings.Builder
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var payload map[string]any
		if json.Unmarshal([]byte(data), &payload) != nil {
			continue
		}
		switch protocol {
		case "messages":
			delta, _ := payload["delta"].(map[string]any)
			if s, ok := delta["text"].(string); ok {
				b.WriteString(s)
			}
		case "responses":
			if s, ok := payload["delta"].(string); ok {
				b.WriteString(s)
			}
		default:
			choices, _ := payload["choices"].([]any)
			if len(choices) == 0 {
				continue
			}
			choice, _ := choices[0].(map[string]any)
			delta, _ := choice["delta"].(map[string]any)
			if s, ok := delta["content"].(string); ok {
				b.WriteString(s)
			}
		}
	}
	return b.String()
}
