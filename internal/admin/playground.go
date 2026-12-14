package admin

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"aihub/internal/auth"
	"aihub/internal/sse"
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
	protocol, tokenID, body, path, ok := parsePlayground(w, r)
	if !ok {
		return
	}
	principal, tokenName, err := a.playgroundPrincipal(r, tokenID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	gwReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, path, bytes.NewReader(body))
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
		// 游乐场只能用自己账号的令牌，管理员也不能代用别人的令牌发起调用。
		if token.UserID != userID {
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

// parsePlayground 读取并校验控制台请求，返回协议、令牌、数据面请求体和数据面路径。
func parsePlayground(w http.ResponseWriter, r *http.Request) (protocol string, tokenID int64, body []byte, path string, ok bool) {
	var req struct {
		Protocol string          `json:"protocol"`
		TokenID  int64           `json:"token_id"`
		Body     json.RawMessage `json:"body"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return "", 0, nil, "", false
	}
	protocol = req.Protocol
	if protocol == "" {
		protocol = "chat"
	}
	switch protocol {
	case "chat":
		path = "/v1/chat/completions"
	case "responses":
		path = "/v1/responses"
	case "messages":
		path = "/v1/messages"
	default:
		writeErr(w, http.StatusBadRequest, "protocol must be chat, responses or messages")
		return "", 0, nil, "", false
	}
	if len(req.Body) == 0 || !json.Valid(req.Body) {
		writeErr(w, http.StatusBadRequest, "body must be a JSON object")
		return "", 0, nil, "", false
	}
	return protocol, req.TokenID, req.Body, path, true
}

type errString string

func (e errString) Error() string { return string(e) }

// playgroundStreamWriter 把数据面响应包装成控制台可逐段读取的 SSE。
// 数据面是流式时，每个正文增量变成一个 delta 事件，附带到达时刻和与上一段的间隔；
// 数据面返回 JSON（非流式或错误）时先攒起来，结束时放进 done 事件。
type playgroundStreamWriter struct {
	http.ResponseWriter
	protocol  string
	parser    *sse.Parser
	started   time.Time
	last      time.Time
	streaming bool
	decided   bool
	buf       bytes.Buffer
	raw       bytes.Buffer
	text      strings.Builder
	deltas    int
	// reasoningDeltas 是思考过程的段数，用来判断模型是否在流式输出思考过程。
	reasoningDeltas  int
	keepalives       int
	firstMs          int64
	maxGapMs         int64
	reasoningFirstMs int64
	contentFirstMs   int64
}

func newPlaygroundStreamWriter(w http.ResponseWriter, protocol string) *playgroundStreamWriter {
	return &playgroundStreamWriter{ResponseWriter: w, protocol: protocol, parser: &sse.Parser{}, started: time.Now()}
}

func (s *playgroundStreamWriter) Header() http.Header { return s.ResponseWriter.Header() }

func (s *playgroundStreamWriter) WriteHeader(code int) {
	if s.decided {
		return
	}
	s.decided = true
	s.streaming = strings.HasPrefix(s.Header().Get("Content-Type"), "text/event-stream")
}

func (s *playgroundStreamWriter) Write(b []byte) (int, error) {
	if !s.decided {
		s.WriteHeader(http.StatusOK)
	}
	if !s.streaming {
		s.buf.Write(b)
		return len(b), nil
	}
	for _, ev := range s.parser.Feed(b) {
		s.raw.Write(ev.Raw)
		if ev.Comment {
			s.keepalives++
			s.emit("keepalive", map[string]any{"t": s.elapsed()})
			continue
		}
		text := playgroundDelta(s.protocol, ev)
		kind := ""
		if text == "" {
			// 思考模型会先持续输出思考过程，这段时间正文还是空的，也要实时显示。
			text, kind = playgroundReasoningDelta(s.protocol, ev), "reasoning"
		}
		if text == "" {
			continue
		}
		now := time.Now()
		t := s.elapsed()
		var gap int64
		if kind == "" {
			s.text.WriteString(text)
			if s.contentFirstMs == 0 {
				s.contentFirstMs = t
			}
		} else if s.reasoningFirstMs == 0 {
			s.reasoningFirstMs = t
		}
		if !s.last.IsZero() {
			gap = now.Sub(s.last).Milliseconds()
			if gap > s.maxGapMs {
				s.maxGapMs = gap
			}
		} else {
			s.firstMs = t
		}
		s.last = now
		s.deltas++
		if kind == "reasoning" {
			s.reasoningDeltas++
		}
		s.emit("delta", map[string]any{"t": t, "gap": gap, "text": text, "kind": kind})
	}
	return len(b), nil
}

func (s *playgroundStreamWriter) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *playgroundStreamWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func (s *playgroundStreamWriter) elapsed() int64 { return time.Since(s.started).Milliseconds() }

func (s *playgroundStreamWriter) emit(event string, v any) {
	payload, _ := json.Marshal(v)
	_, _ = fmt.Fprintf(s.ResponseWriter, "event: %s\ndata: %s\n\n", event, payload)
	s.Flush()
}

// finish 在数据面处理结束后发出 done 事件，带上和原接口相同的结果字段。
func (s *playgroundStreamWriter) finish(base map[string]any) map[string]any {
	raw := s.raw.String()
	text := s.text.String()
	if !s.streaming {
		raw = s.buf.String()
		text = playgroundText(s.protocol, raw)
	}
	if len(raw) > 256<<10 {
		raw = raw[:256<<10] + "\n…（已截断）"
	}
	base["text"] = text
	base["raw"] = raw
	base["timing"] = map[string]any{
		"deltas": s.deltas, "reasoning_deltas": s.reasoningDeltas,
		"reasoning_first_ms": s.reasoningFirstMs, "content_first_ms": s.contentFirstMs, "keepalives": s.keepalives, "first_ms": s.firstMs, "max_gap_ms": s.maxGapMs,
	}
	s.emit("done", base)
	return base
}

// playgroundReasoningDelta 从一个 SSE 事件里取出思考过程的增量，没有则返回空串。
func playgroundReasoningDelta(protocol string, ev sse.Event) string {
	if ev.Data == "" || ev.Data == "[DONE]" {
		return ""
	}
	var payload map[string]any
	if json.Unmarshal([]byte(ev.Data), &payload) != nil {
		return ""
	}
	if protocol != "chat" {
		return ""
	}
	choices, _ := payload["choices"].([]any)
	for _, c := range choices {
		choice, _ := c.(map[string]any)
		delta, _ := choice["delta"].(map[string]any)
		if s, ok := delta["reasoning_content"].(string); ok {
			return s
		}
	}
	return ""
}

// playgroundDelta 从一个 SSE 事件里取出正文增量。
func playgroundDelta(protocol string, ev sse.Event) string {
	if ev.Data == "" || ev.Data == "[DONE]" {
		return ""
	}
	var payload map[string]any
	if json.Unmarshal([]byte(ev.Data), &payload) != nil {
		return ""
	}
	switch protocol {
	case "responses":
		if payload["type"] == "response.output_text.delta" {
			if s, ok := payload["delta"].(string); ok {
				return s
			}
		}
	case "messages":
		delta, _ := payload["delta"].(map[string]any)
		if delta["type"] == "text_delta" {
			if s, ok := delta["text"].(string); ok {
				return s
			}
		}
	default:
		choices, _ := payload["choices"].([]any)
		for _, c := range choices {
			choice, _ := c.(map[string]any)
			delta, _ := choice["delta"].(map[string]any)
			if s, ok := delta["content"].(string); ok && s != "" {
				return s
			}
		}
	}
	return ""
}

// playgroundStream 和 playground 走同一条数据面路径，但把流式响应实时转发给控制台。
// 事件：meta（请求 ID）、delta（一段正文，t 为距开始的毫秒数，gap 为与上一段的间隔）、
// keepalive（网关发的 SSE 注释）、done（完整结果，字段与 /playground 一致，另带 timing）。
func (a *API) playgroundStream(w http.ResponseWriter, r *http.Request) {
	if a.gateway == nil {
		writeErr(w, http.StatusServiceUnavailable, "gateway is not available")
		return
	}
	protocol, tokenID, body, path, ok := parsePlayground(w, r)
	if !ok {
		return
	}
	principal, tokenName, err := a.playgroundPrincipal(r, tokenID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	reqID := auth.RequestID(r)
	gwReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, path, bytes.NewReader(body))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	gwReq.Header.Set("Content-Type", "application/json")
	gwReq.Header.Set("X-Request-Id", reqID)

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.Header().Set("X-Request-Id", reqID)
	w.WriteHeader(http.StatusOK)

	sw := newPlaygroundStreamWriter(w, protocol)
	sw.emit("meta", map[string]any{"request_id": reqID, "protocol": protocol})
	var rec usage.Record
	a.gateway.HandleConsole(sw, gwReq, protocol, principal, &rec)
	status := rec.HTTPStatus
	if status == 0 {
		status = http.StatusOK
	}
	sw.finish(map[string]any{
		"http_status": status,
		"request_id":  rec.RequestID,
		"protocol":    protocol,
		"token_id":    principal.TokenID,
		"token_name":  tokenName,
		"stream":      rec.IsStream,
		"debug":       playgroundDebug(rec),
	})
}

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
