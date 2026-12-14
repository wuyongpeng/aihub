package gateway

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"aihub/internal/apierr"
	"aihub/internal/auth"
	"aihub/internal/proxy"
	"aihub/internal/ratelimit"
	"aihub/internal/store"
	"aihub/internal/usage"
	"aihub/internal/voice"
)

func (s *Server) handleEmbeddings(w http.ResponseWriter, r *http.Request) {
	s.handlePassthrough(w, r, "embeddings", "/embeddings")
}

func (s *Server) handleDecisions(w http.ResponseWriter, r *http.Request) {
	s.handlePassthrough(w, r, "decisions", "/decisions")
}

func (s *Server) handleRerank(w http.ResponseWriter, r *http.Request) {
	s.handlePassthrough(w, r, "rerank", "/rerank")
}

// handlePassthrough 非流式同协议转发（embeddings / decisions / rerank）。
func (s *Server) handlePassthrough(w http.ResponseWriter, r *http.Request, protocol, upstreamPath string) {
	started := time.Now()
	reqID := auth.RequestID(r)
	w.Header().Set("X-Request-Id", reqID)
	tw := &trackWriter{ResponseWriter: w}
	log := s.log.With("request_id", reqID, "protocol", protocol)
	stages := usage.NewTraceBuilder()
	stages.Begin("receive")

	rec := usage.Record{
		RequestID: reqID, Protocol: protocol, Status: "error", ErrorCode: apierr.Internal, CreatedAt: started,
	}
	var lease *ratelimit.Lease
	defer func() {
		if lease != nil {
			lease.Release()
		}
	}()
	defer func() {
		rec.TotalDurationMs = time.Since(started).Milliseconds()
		stages.Begin("finish")
		if rec.Status == "success" {
			stages.Pass("finish")
		} else {
			stages.Fail("finish", rec.ErrorCode)
		}
		if !s.traceOff {
			rec.Trace = &usage.TraceDoc{
				RequestID: reqID, UserID: rec.UserID, TokenID: rec.TokenID, Status: rec.Status, ErrorCode: rec.ErrorCode,
				Provider: rec.Provider, UpstreamModel: rec.UpstreamModel, Stages: stages.Stages(), CreatedAt: started,
				Conversion: &usage.Conversion{ClientProtocol: protocol, UpstreamProtocol: protocol, Mode: "direct"},
			}
		}
		if s.usage != nil {
			s.usage.Enqueue(rec)
		}
		log.Info("request", "status", rec.Status, "http_status", rec.HTTPStatus, "error_code", rec.ErrorCode, "model", rec.ModelAlias, "duration_ms", rec.TotalDurationMs)
	}()

	stages.Begin("auth")
	key := auth.ExtractKey(r, "chat")
	if key == "" {
		key = strings.TrimSpace(r.Header.Get("X-Api-Key"))
	}
	if key == "" {
		stages.Fail("auth", apierr.InvalidAPIKey)
		s.fail(tw, &rec, "chat", apierr.InvalidAPIKey, "Invalid API key", reqID)
		return
	}
	principal, err := s.store.Authenticate(r.Context(), auth.HashKey(key))
	if err != nil || principal.Expired(time.Now()) {
		stages.Fail("auth", apierr.InvalidAPIKey)
		s.fail(tw, &rec, "chat", apierr.InvalidAPIKey, "Invalid API key", reqID)
		return
	}
	rec.UserID = &principal.UserID
	rec.TenantID = principal.TenantID
	tokenID := principal.TokenID
	rec.TokenID = &tokenID

	body, err := readBody(tw, r, s.maxBody, s.bodyTimeout)
	if err != nil {
		stages.Fail("receive", apierr.InvalidRequest)
		s.fail(tw, &rec, "chat", apierr.InvalidRequest, "invalid request body", reqID)
		return
	}
	modelName, _, ok := parseModel(body)
	if !ok || modelName == "" {
		stages.Fail("receive", apierr.InvalidRequest)
		s.fail(tw, &rec, "chat", apierr.InvalidRequest, "model is required", reqID)
		return
	}
	stages.Pass("receive")
	rec.RequestedModel = modelName
	rec.ModelAlias = modelName
	if !principal.ModelAllowed(modelName) {
		stages.Fail("auth", apierr.InvalidAPIKey)
		s.fail(tw, &rec, "chat", apierr.InvalidAPIKey, "Invalid API key", reqID)
		return
	}
	stages.Pass("auth")
	stages.Begin("resolve")

	resolved, price, err := s.model(r.Context(), modelName)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			stages.Fail("resolve", apierr.ModelNotFound)
			s.fail(tw, &rec, "chat", apierr.ModelNotFound, "Model not found: "+modelName, reqID)
			return
		}
		stages.Fail("resolve", apierr.Internal)
		s.fail(tw, &rec, "chat", apierr.Internal, "internal error", reqID)
		return
	}
	if resolved.ID != 0 {
		id := resolved.ID
		rec.ModelID = &id
	}
	if !contains(resolved.Protocols, protocol) {
		stages.Fail("resolve", apierr.ProtocolNotSupportedForModel)
		s.fail(tw, &rec, "chat", apierr.ProtocolNotSupportedForModel,
			"protocol "+protocol+" is not enabled for model "+modelName, reqID)
		return
	}
	if len(resolved.Routes) == 0 {
		stages.Fail("resolve", apierr.UpstreamError)
		s.fail(tw, &rec, "chat", apierr.UpstreamError, "model has no active upstream", reqID)
		return
	}
	stages.Pass("resolve")
	stages.Begin("limit")

	limits, err := s.accountLimits(r.Context(), principal.UserID)
	if err != nil {
		stages.Fail("limit", apierr.Internal)
		s.fail(tw, &rec, "chat", apierr.Internal, "internal error", reqID)
		return
	}
	if msg, spendErr := s.spendMessage(r.Context(), principal.UserID, limits); spendErr != nil {
		stages.Fail("limit", apierr.Internal)
		s.fail(tw, &rec, "chat", apierr.Internal, "internal error", reqID)
		return
	} else if msg != "" {
		stages.Fail("limit", apierr.RateLimitExceeded)
		s.fail(tw, &rec, "chat", apierr.RateLimitExceeded, msg, reqID)
		return
	}
	estimate := estimateTokens(body)
	if s.limiter != nil {
		lease, err = s.limiter.Acquire(r.Context(), principal.UserID, ratelimit.Limits{
			RPM: limits.RPM, TPM: limits.TPM, TPD: limits.TPD, Concurrency: limits.Concurrency,
		}, estimate, reqID)
		if err != nil {
			code := apierr.RateLimitExceeded
			msg := "Rate limit exceeded"
			if errors.Is(err, ratelimit.ErrConcurrency) {
				code = apierr.ConcurrencyExceeded
				msg = "Concurrency limit exceeded"
			}
			if errors.Is(err, ratelimit.ErrTPD) {
				msg = "今日 Token 额度已用完，将于次日零点恢复"
			}
			var snap ratelimit.Snapshot
			if got, e := s.limiter.Snapshot(r.Context(), principal.UserID); e == nil {
				snap = got
			}
			setRateLimitHeaders(tw, limits, snap, code)
			stages.Fail("limit", code)
			s.fail(tw, &rec, "chat", code, msg, reqID)
			return
		}
		if got, e := s.limiter.Snapshot(r.Context(), principal.UserID); e == nil {
			setRateLimitHeaders(tw, limits, got, "")
		}
	}
	stages.Pass("limit")
	stages.Begin("route")

	rt := resolved.Routes[0]
	stages.Pass("route")
	stages.Begin("connect")

	target := proxy.JoinURL(rt.BaseURL, rt.PathPrefix, upstreamPath)
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, target, strings.NewReader(string(rewriteModel(body, rt.UpstreamModel))))
	if err != nil {
		stages.Fail("connect", apierr.UpstreamError)
		s.fail(tw, &rec, "chat", apierr.UpstreamError, "upstream request build failed", reqID)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+rt.UpstreamKey)
	req.Header.Set("X-Request-Id", reqID)

	client := &http.Client{Timeout: 60 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		stages.Fail("connect", apierr.UpstreamError)
		s.fail(tw, &rec, "chat", apierr.UpstreamError, "upstream error", reqID)
		return
	}
	defer res.Body.Close()
	stages.Pass("connect")
	stages.Begin("first_byte")

	respBody, err := io.ReadAll(io.LimitReader(res.Body, s.maxBody))
	if err != nil {
		stages.Fail("first_byte", apierr.UpstreamError)
		s.fail(tw, &rec, "chat", apierr.UpstreamError, "upstream read failed", reqID)
		return
	}
	stages.Pass("first_byte")

	rec.Provider = rt.ProviderName
	rec.UpstreamModel = rt.UpstreamModel
	if rt.ProviderID != 0 {
		id := rt.ProviderID
		rec.ProviderID = &id
	}
	rec.HTTPStatus = res.StatusCode
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		rec.Status = "success"
		rec.ErrorCode = ""
		fillPassthroughUsage(&rec, respBody, price)
	} else {
		rec.Status = "error"
		rec.ErrorCode = apierr.UpstreamError
	}
	for k, vv := range res.Header {
		if strings.EqualFold(k, "Content-Length") {
			continue
		}
		for _, v := range vv {
			tw.Header().Add(k, v)
		}
	}
	tw.Header().Set("Content-Type", "application/json")
	tw.WriteHeader(res.StatusCode)
	_, _ = tw.Write(respBody)
}

func rewriteModel(body []byte, upstreamModel string) []byte {
	var m map[string]any
	if json.Unmarshal(body, &m) != nil {
		return body
	}
	m["model"] = upstreamModel
	out, err := json.Marshal(m)
	if err != nil {
		return body
	}
	return out
}

// fillPassthroughUsage 从透传接口的响应里读取 token 用量。
// 兼容三种写法：OpenAI 的 usage.prompt_tokens、Cohere / Jina 重排的 meta.tokens、只有 usage.total_tokens 的上游。
func fillPassthroughUsage(rec *usage.Record, body []byte, price *store.Price) {
	var resp struct {
		Usage *struct {
			PromptTokens int64 `json:"prompt_tokens"`
			TotalTokens  int64 `json:"total_tokens"`
		} `json:"usage"`
		Meta *struct {
			Tokens *struct {
				InputTokens  int64 `json:"input_tokens"`
				OutputTokens int64 `json:"output_tokens"`
			} `json:"tokens"`
		} `json:"meta"`
	}
	if json.Unmarshal(body, &resp) != nil {
		return
	}
	in, out := int64(0), int64(0)
	switch {
	case resp.Usage != nil && (resp.Usage.PromptTokens > 0 || resp.Usage.TotalTokens > 0):
		in = resp.Usage.PromptTokens
		if in == 0 {
			in = resp.Usage.TotalTokens
		}
	case resp.Meta != nil && resp.Meta.Tokens != nil:
		in, out = resp.Meta.Tokens.InputTokens, resp.Meta.Tokens.OutputTokens
	default:
		return
	}
	total := in + out
	rec.InputTokens = &in
	rec.OutputTokens = &out
	rec.TotalTokens = &total
	if price != nil {
		rec.InputPrice = &price.Input
		rec.OutputPrice = &price.Output
		charge := usage.ChargeUsage(rec.InputTokens, rec.OutputTokens, nil, nil, nil, usage.Price{
			ID: price.ID, Input: price.Input, Output: price.Output,
		})
		rec.Cost = charge.Total
	}
}

func (s *Server) handleVoiceWS(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	reqID := auth.RequestID(r)
	modelID := r.URL.Query().Get("model_id")
	typ := r.URL.Query().Get("type")
	log := s.log.With("request_id", reqID, "protocol", "voice", "model_id", modelID, "type", typ)

	key := strings.TrimSpace(r.Header.Get("X-Api-Key"))
	if key == "" {
		key = auth.ExtractKey(r, "chat")
	}
	if key == "" {
		apierr.Write(w, "chat", apierr.InvalidAPIKey, "Invalid API key", reqID)
		return
	}
	principal, err := s.store.Authenticate(r.Context(), auth.HashKey(key))
	if err != nil || principal.Expired(time.Now()) {
		apierr.Write(w, "chat", apierr.InvalidAPIKey, "Invalid API key", reqID)
		return
	}
	if modelID == "" {
		apierr.Write(w, "chat", apierr.InvalidRequest, "model_id is required", reqID)
		return
	}
	if !principal.ModelAllowed(modelID) {
		apierr.Write(w, "chat", apierr.InvalidAPIKey, "Invalid API key", reqID)
		return
	}
	resolved, _, err := s.model(r.Context(), modelID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			apierr.Write(w, "chat", apierr.ModelNotFound, "Model not found: "+modelID, reqID)
			return
		}
		apierr.Write(w, "chat", apierr.Internal, "internal error", reqID)
		return
	}
	kind := voice.KindASR
	if contains(resolved.Protocols, "tts") && !contains(resolved.Protocols, "asr") {
		kind = voice.KindTTS
	} else if contains(resolved.Protocols, "asr") {
		kind = voice.KindASR
	} else if strings.Contains(strings.ToLower(modelID), "tts") || strings.Contains(strings.ToLower(modelID), "seed-tts") {
		kind = voice.KindTTS
	}
	if len(resolved.Routes) == 0 {
		apierr.Write(w, "chat", apierr.UpstreamError, "model has no active upstream", reqID)
		return
	}
	rt := resolved.Routes[0]
	upURL := rt.BaseURL
	if !strings.HasPrefix(upURL, "ws://") && !strings.HasPrefix(upURL, "wss://") {
		upURL = strings.Replace(upURL, "https://", "wss://", 1)
		upURL = strings.Replace(upURL, "http://", "ws://", 1)
	}

	sess := voice.Session{
		Kind: kind, ClientModel: modelID, UpstreamURL: upURL, UpstreamKey: rt.UpstreamKey,
		ResourceID: rt.UpstreamModel, ProviderName: rt.ProviderName, UpstreamModel: rt.UpstreamModel,
		Log: log, RequestID: reqID,
	}
	result := voice.ProxyEvaSession(w, r, sess)

	uid := principal.UserID
	tid := principal.TokenID
	rec := usage.Record{
		RequestID: reqID, Protocol: "voice_" + kind, Status: "success", CreatedAt: started,
		UserID: &uid, TokenID: &tid, ModelAlias: modelID, RequestedModel: modelID,
		Provider: result.Provider, UpstreamModel: result.UpstreamModel,
		TotalDurationMs: time.Since(started).Milliseconds(), HTTPStatus: 101,
	}
	if resolved.ID != 0 {
		id := resolved.ID
		rec.ModelID = &id
	}
	if rt.ProviderID != 0 {
		id := rt.ProviderID
		rec.ProviderID = &id
	}
	if result.Error != "" {
		rec.Status = "error"
		rec.ErrorCode = apierr.UpstreamError
	}
	if !s.traceOff {
		rec.Trace = &usage.TraceDoc{
			RequestID: reqID, UserID: &uid, TokenID: &tid, Status: rec.Status, ErrorCode: rec.ErrorCode,
			Provider: rec.Provider, UpstreamModel: rec.UpstreamModel, CreatedAt: started,
			Conversion: &usage.Conversion{
				ClientProtocol: result.ClientProtocol, UpstreamProtocol: result.UpstreamProtocol,
				Mode: result.Mode, Detail: typ,
			},
			Stages: usage.NewTraceBuilder().Stages(),
		}
	}
	if s.usage != nil {
		s.usage.Enqueue(rec)
	}
	log.Info("voice session", "status", rec.Status, "mode", result.Mode, "kind", kind, "bytes_in", result.BytesIn, "bytes_out", result.BytesOut, "err", result.Error)
}
