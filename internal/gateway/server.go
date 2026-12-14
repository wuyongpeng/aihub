// Package gateway 是对外的三种 LLM 协议入口。
// 热路径只做认证、限流、转发；用量记录丢进内存队列，不在请求里写数据库。
package gateway

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"
	"unicode/utf8"

	"aihub/internal/apierr"
	"aihub/internal/auth"
	"aihub/internal/breaker"
	"aihub/internal/proxy"
	"aihub/internal/ratelimit"
	"aihub/internal/store"
	"aihub/internal/usage"

	"github.com/go-chi/chi/v5"
)

type UsageSink interface {
	Enqueue(usage.Record)
}

type Pinger interface {
	Ping(ctx context.Context) error
}

type Server struct {
	payloadMode string
	payloadMax  int
	store       store.GatewayStore
	limiter     *ratelimit.Limiter
	proxy       *proxy.Proxy
	usage       UsageSink
	redis       Pinger
	log         *slog.Logger
	maxBody     int64
	cacheTTL    time.Duration
	limitsTTL   time.Duration
	forwardMock bool
	traceOff    bool
	// bodyTimeout 是读取请求正文的时限。
	bodyTimeout time.Duration

	mu     sync.Mutex
	models map[string]modelCache
	limits map[int64]limitCache
}

type modelCache struct {
	model store.ResolvedModel
	price *store.Price
	exp   time.Time
}

type limitCache struct {
	lim store.Limits
	exp time.Time
}

// payloadMode 等取值和 config.Observability.PayloadMode 一致。
const (
	payloadOff    = "off"
	payloadToken  = "token"
	payloadErrors = "errors"
	payloadAll    = "all"
)

// SetPayloadCapture 打开正文采集。采集只旁路复制发给客户端的字节，不改写转发内容。
func (s *Server) SetPayloadCapture(mode string, maxBytes int) {
	switch mode {
	case payloadOff, payloadToken, payloadErrors, payloadAll:
		s.payloadMode = mode
	}
	if maxBytes > 0 {
		s.payloadMax = maxBytes
	}
}

// captureWriter 把写给客户端的字节复制一份到缓冲区，超过上限后停止复制并标记截断。
type captureWriter struct {
	http.ResponseWriter
	buf         []byte
	limit       int
	truncated   bool
	contentType string
}

func (c *captureWriter) WriteHeader(code int) {
	if c.contentType == "" {
		c.contentType = c.Header().Get("Content-Type")
	}
	c.ResponseWriter.WriteHeader(code)
}

func (c *captureWriter) Write(b []byte) (int, error) {
	if room := c.limit - len(c.buf); room > 0 {
		if len(b) > room {
			c.buf = append(c.buf, b[:room]...)
			c.truncated = true
		} else {
			c.buf = append(c.buf, b...)
		}
	} else {
		c.truncated = true
	}
	return c.ResponseWriter.Write(b)
}

func (c *captureWriter) Flush() {
	if f, ok := c.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (c *captureWriter) Unwrap() http.ResponseWriter { return c.ResponseWriter }

func New(st store.GatewayStore, limiter *ratelimit.Limiter, br *breaker.Breaker, sink UsageSink, redis Pinger, log *slog.Logger, keepalive time.Duration, cacheTTL time.Duration, maxBody int64, forwardMock bool) *Server {
	if log == nil {
		log = slog.Default()
	}
	if maxBody <= 0 {
		maxBody = 8 << 20
	}
	return &Server{
		store: st, limiter: limiter, proxy: proxy.New(br, log, keepalive), usage: sink, redis: redis, log: log,
		maxBody: maxBody, cacheTTL: cacheTTL, limitsTTL: cacheTTL, forwardMock: forwardMock,
		models: map[string]modelCache{}, limits: map[int64]limitCache{},
		bodyTimeout: 30 * time.Second,
	}
}

// SetBodyReadTimeout 控制请求正文的读取时限，默认 30 秒。
func (s *Server) SetBodyReadTimeout(d time.Duration) {
	if d > 0 {
		s.bodyTimeout = d
	}
}

// SetTrace 仅用于性能对照。关闭后请求路径不再组装调用链，线上保持开启。
func (s *Server) SetTrace(on bool) { s.traceOff = !on }

// SetLimitsCache 单独控制限流参数缓存。后台改 RPM/TPM/并发后，最迟在该时间后生效。
func (s *Server) SetLimitsCache(d time.Duration) {
	if d > 0 {
		s.limitsTTL = d
	}
}

func (s *Server) Routes(r chi.Router) {
	r.Get("/healthz", s.healthz)
	r.Post("/v1/chat/completions", s.handleChat)
	r.Post("/v1/responses", s.handleResponses)
	r.Post("/v1/messages", s.handleMessages)
	r.Post("/v1/embeddings", s.handleEmbeddings)
	r.Post("/v1/decisions", s.handleDecisions)
	r.Post("/v1/rerank", s.handleRerank)
	r.Post("/v1/systemone", s.handleDecisions)
	r.Post("/v1/audio/speech", s.handleAudioSpeech)
	r.Post("/v1/audio/transcriptions", s.handleAudioTranscriptions)
	r.Get("/v1/passthrough/aigc/websocket", s.handleVoiceWS)
	r.Get("/v1/models", s.listModels)
}

func (s *Server) handleChat(w http.ResponseWriter, r *http.Request) {
	s.handle(w, r, "chat")
}
func (s *Server) handleResponses(w http.ResponseWriter, r *http.Request) {
	s.handle(w, r, "responses")
}
func (s *Server) handleMessages(w http.ResponseWriter, r *http.Request) {
	s.handle(w, r, "messages")
}

type trackWriter struct {
	http.ResponseWriter
	wrote bool
}

func (t *trackWriter) WriteHeader(code int) {
	t.wrote = true
	t.ResponseWriter.WriteHeader(code)
}
func (t *trackWriter) Write(b []byte) (int, error) {
	t.wrote = true
	return t.ResponseWriter.Write(b)
}
func (t *trackWriter) Flush() {
	if f, ok := t.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
func (t *trackWriter) Unwrap() http.ResponseWriter { return t.ResponseWriter }

type consoleKey struct{}

type consoleCall struct {
	principal *store.Principal
	record    *usage.Record
}

// HandleConsole 用控制台已经确认过的账号和令牌走同一条数据面路径。
// 它仍然做路由、限流、转发、兜底和计费，只是不再读取 API Key。
func (s *Server) HandleConsole(w http.ResponseWriter, r *http.Request, protocol string, principal *store.Principal, rec *usage.Record) {
	call := &consoleCall{principal: principal, record: rec}
	s.handle(w, r.WithContext(context.WithValue(r.Context(), consoleKey{}, call)), protocol)
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request, protocol string) {
	started := time.Now()
	reqID := auth.RequestID(r)
	w.Header().Set("X-Request-Id", reqID)
	tw := &trackWriter{ResponseWriter: w}
	// cw 把写给客户端的字节复制一份，正文采集关闭时缓冲区保持为空。
	cw := &captureWriter{ResponseWriter: tw, limit: s.payloadMax}
	log := s.log.With("request_id", reqID, "protocol", protocol)
	call, _ := r.Context().Value(consoleKey{}).(*consoleCall)
	stages := usage.NewTraceBuilder()
	stages.Begin("receive")
	var attempts []usage.Attempt
	var gaps []int64
	var upstreamError string
	conversion := &usage.Conversion{ClientProtocol: protocol, UpstreamProtocol: protocol, Mode: "direct"}

	rec := usage.Record{
		RequestID: reqID,
		Protocol:  protocol,
		Status:    "error",
		ErrorCode: apierr.Internal,
		CreatedAt: started,
		IsStream:  false,
	}
	var lease *ratelimit.Lease
	defer func() {
		if lease != nil {
			lease.Release()
		}
	}()
	defer func() {
		if p := recover(); p != nil {
			log.Error("panic", "err", p)
			rec.Status = "error"
			rec.ErrorCode = apierr.Internal
			rec.HTTPStatus = apierr.Status(apierr.Internal)
			if !tw.wrote {
				apierr.Write(tw, protocol, apierr.Internal, "internal error", reqID)
			}
		}
		rec.TotalDurationMs = time.Since(started).Milliseconds()
		if rec.Payload != nil {
			if s.payloadMode == payloadErrors && rec.Status == "success" {
				rec.Payload = nil
			} else {
				rec.Payload.Response = cw.buf
				rec.Payload.ResponseTruncated = cw.truncated
				rec.Payload.ResponseContentType = cw.contentType
			}
		}
		if call != nil && call.record != nil {
			*call.record = rec
		}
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
				Attempts: attempts, Latency: splitLatency(rec), Stream: streamRhythm(rec, gaps), UpstreamError: upstreamError,
				Conversion: conversion,
			}
		}
		if s.usage != nil {
			s.usage.Enqueue(rec)
		}
		log.Info("request",
			"status", rec.Status,
			"http_status", rec.HTTPStatus,
			"error_code", rec.ErrorCode,
			"model", rec.ModelAlias,
			"user_id", rec.UserID,
			"duration_ms", rec.TotalDurationMs,
			"stream", rec.IsStream,
			"sort_strategy", rec.SortStrategy,
		)
	}()

	stages.Begin("auth")
	var principal *store.Principal
	if call != nil && call.principal != nil {
		principal = call.principal
	} else {
		key := auth.ExtractKey(r, protocol)
		if key == "" {
			stages.Fail("auth", apierr.InvalidAPIKey)
			s.fail(tw, &rec, protocol, apierr.InvalidAPIKey, "Invalid API key", reqID)
			return
		}
		var err error
		principal, err = s.store.Authenticate(r.Context(), auth.HashKey(key))
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				stages.Fail("auth", apierr.InvalidAPIKey)
				s.fail(tw, &rec, protocol, apierr.InvalidAPIKey, "Invalid API key", reqID)
				return
			}
			log.Error("auth lookup", "err", err)
			stages.Fail("auth", apierr.Internal)
			s.fail(tw, &rec, protocol, apierr.Internal, "internal error", reqID)
			return
		}
	}
	rec.UserID = &principal.UserID
	rec.TenantID = principal.TenantID
	tokenID := principal.TokenID
	rec.TokenID = &tokenID

	body, err := readBody(tw, r, s.maxBody, s.bodyTimeout)
	if err != nil {
		stages.Fail("receive", apierr.InvalidRequest)
		stages.Fail("auth", apierr.InvalidRequest)
		s.fail(tw, &rec, protocol, apierr.InvalidRequest, "invalid request body", reqID)
		return
	}
	// 正文采集：按全局模式决定，errors 模式先缓冲，请求结束后失败才保留。
	capture := s.payloadMode == payloadAll || s.payloadMode == payloadErrors
	if s.payloadMode == payloadToken && principal.CapturePayload {
		capture = true
	}
	if capture && !s.traceOff {
		req := body
		truncated := false
		if s.payloadMax > 0 && len(req) > s.payloadMax {
			req, truncated = req[:s.payloadMax], true
		}
		rec.Payload = &usage.Payload{Request: req, RequestTruncated: truncated}
	}
	modelName, stream, ok := parseModel(body)
	if !ok {
		stages.Fail("receive", apierr.InvalidRequest)
		stages.Fail("auth", apierr.InvalidRequest)
		s.fail(tw, &rec, protocol, apierr.InvalidRequest, "request body must be JSON", reqID)
		return
	}
	stages.Pass("receive")
	rec.IsStream = stream
	if principal.Expired(time.Now()) {
		stages.Fail("auth", apierr.InvalidAPIKey)
		s.fail(tw, &rec, protocol, apierr.InvalidAPIKey, "Invalid API key", reqID)
		return
	}
	decision, err := s.store.EffectiveRouting(r.Context(), principal.UserID)
	if err != nil {
		log.Error("routing policy", "err", err)
		stages.Fail("auth", apierr.Internal)
		s.fail(tw, &rec, protocol, apierr.Internal, "internal error", reqID)
		return
	}
	rec.SortStrategy = decision.AppliedSort
	if modelName == "" {
		if decision.ModelAlias == "" || decision.ModelStatus != "active" {
			stages.Pass("auth")
			stages.Begin("resolve")
			stages.Fail("resolve", apierr.ModelNotFound)
			s.fail(tw, &rec, protocol, apierr.ModelNotFound, "Model not found", reqID)
			return
		}
		modelName = decision.ModelAlias
	}
	rec.RequestedModel = modelName
	rec.ModelAlias = modelName
	if !principal.ModelAllowed(modelName) {
		stages.Fail("auth", apierr.InvalidAPIKey)
		s.fail(tw, &rec, protocol, apierr.InvalidAPIKey, "Invalid API key", reqID)
		return
	}
	stages.Pass("auth")
	stages.Begin("resolve")

	if ext := r.Header.Get("X-End-User-Id"); ext != "" {
		if len(ext) > 128 {
			stages.Fail("resolve", apierr.InvalidRequest)
			s.fail(tw, &rec, protocol, apierr.InvalidRequest, "X-End-User-Id is too long", reqID)
			return
		}
		id, err := s.store.UpsertEndUser(r.Context(), principal.UserID, ext)
		if err != nil {
			log.Warn("upsert end user", "err", err)
		} else {
			rec.EndUserID = &id
		}
	}
	if sid := r.Header.Get("X-Session-Id"); sid != "" {
		if len(sid) > 128 {
			stages.Fail("resolve", apierr.InvalidRequest)
			s.fail(tw, &rec, protocol, apierr.InvalidRequest, "X-Session-Id is too long", reqID)
			return
		}
		rec.SessionID = sid
		if err := s.store.UpsertSession(r.Context(), principal.UserID, rec.EndUserID, sid); err != nil {
			log.Warn("upsert session", "err", err)
		}
	}

	resolved, price, err := s.model(r.Context(), modelName)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			stages.Fail("resolve", apierr.ModelNotFound)
			s.fail(tw, &rec, protocol, apierr.ModelNotFound, "Model not found: "+modelName, reqID)
			return
		}
		log.Error("resolve model", "err", err)
		stages.Fail("resolve", apierr.Internal)
		s.fail(tw, &rec, protocol, apierr.Internal, "internal error", reqID)
		return
	}
	if resolved.ID != 0 {
		modelID := resolved.ID
		rec.ModelID = &modelID
	}
	if !contains(resolved.Protocols, protocol) {
		stages.Fail("resolve", apierr.ProtocolNotSupportedForModel)
		s.fail(tw, &rec, protocol, apierr.ProtocolNotSupportedForModel,
			"protocol "+protocol+" is not enabled for model "+modelName+"; available: "+join(resolved.Protocols), reqID)
		return
	}
	if len(resolved.Routes) == 0 {
		stages.Fail("resolve", apierr.UpstreamError)
		s.fail(tw, &rec, protocol, apierr.UpstreamError, "model has no active upstream", reqID)
		return
	}
	stages.Pass("resolve")
	stages.Begin("limit")

	limits, err := s.accountLimits(r.Context(), principal.UserID)
	if err != nil {
		log.Error("load limits", "err", err)
		stages.Fail("limit", apierr.Internal)
		s.fail(tw, &rec, protocol, apierr.Internal, "internal error", reqID)
		return
	}
	if msg, spendErr := s.spendMessage(r.Context(), principal.UserID, limits); spendErr != nil {
		stages.Fail("limit", apierr.Internal)
		s.fail(tw, &rec, protocol, apierr.Internal, "internal error", reqID)
		return
	} else if msg != "" {
		stages.Fail("limit", apierr.RateLimitExceeded)
		s.fail(tw, &rec, protocol, apierr.RateLimitExceeded, msg, reqID)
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
			s.fail(tw, &rec, protocol, code, msg, reqID)
			return
		}
		if got, e := s.limiter.Snapshot(r.Context(), principal.UserID); e == nil {
			setRateLimitHeaders(tw, limits, got, "")
		}
	}
	stages.Pass("limit")
	stages.Begin("route")

	ordered := append([]store.Route(nil), resolved.Routes...)
	store.OrderRoutes(ordered, decision.SortStrategy)
	routes := make([]proxy.Route, 0, len(ordered))
	for _, rt := range ordered {
		routes = append(routes, proxy.Route{
			ProviderID:        rt.ProviderID,
			ProviderName:      rt.ProviderName,
			ProtocolFamily:    rt.ProtocolFamily,
			SupportsResponses: rt.SupportsResponses,
			BaseURL:           rt.BaseURL,
			PathPrefix:        rt.PathPrefix,
			UpstreamKey:       rt.UpstreamKey,
			UpstreamModel:     rt.UpstreamModel,
			FirstByteTimeout:  rt.FirstByte,
			IdleTimeout:       rt.Idle,
			TotalTimeout:      rt.Total,
		})
	}
	price = priceForRoutes(r.Context(), s, ordered, price)
	out := s.proxy.Serve(proxy.Input{
		Context:            r.Context(),
		Response:           cw,
		Protocol:           protocol,
		Body:               body,
		ModelAlias:         modelName,
		RequestID:          reqID,
		Header:             r.Header,
		Routes:             routes,
		Started:            started,
		ForwardMockHeaders: s.forwardMock,
		OnConnectStart: func() {
			stages.Pass("route")
			stages.Begin("connect")
		},
		// 连接建立后，等待响应头和首个正文的时间都算在首包里，这才是供应商排队和 prefill 的耗时。
		OnConnected: func(bool) {
			stages.Pass("connect")
			stages.Begin("first_byte")
		},
		OnConnectEnd: func(ok bool, code string) {
			if ok {
				stages.Pass("connect")
				stages.Begin("first_byte")
				return
			}
			stages.Fail("connect", code)
			stages.Fail("first_byte", code)
		},
		OnFirstByteArrived: func() {
			stages.Pass("first_byte")
			if stream {
				stages.Begin("stream")
			}
		},
		OnFirstByte: func(ok bool, code string) {
			if !ok {
				stages.Fail("first_byte", code)
			}
		},
		OnStreamEnd: func(ok bool, code string) {
			if ok {
				stages.Pass("stream")
				return
			}
			stages.Fail("stream", code)
		},
		OnAttempt: func(item proxy.AttemptTrace) {
			result := "pass"
			if item.ErrorCode != "" {
				result = "fail"
			}
			attempts = append(attempts, usage.Attempt{
				Provider: item.Provider, UpstreamModel: item.UpstreamModel, ErrorCode: item.ErrorCode,
				ErrorMessage: item.ErrorMessage, DurationMs: item.Duration.Milliseconds(), SwitchedTo: item.SwitchedTo, Result: result,
			})
			if item.ErrorMessage != "" {
				upstreamError = item.ErrorMessage
			}
		},
	})
	if out.ErrorCode == apierr.ProviderCircuitOpen || (out.ErrorCode != "" && out.Provider == "" && !out.HasUpstreamTTFT) {
		if out.ErrorCode == apierr.ProviderCircuitOpen || out.ErrorCode == apierr.ProtocolConversionUnsupported || out.ErrorCode == apierr.InvalidRequest {
			stages.Fail("route", out.ErrorCode)
		}
	} else if out.ErrorCode == "" || out.Provider != "" {
		stages.Pass("route")
	}
	gaps = out.ChunkGapsMs
	fillRecord(&rec, out, priceAfter(r.Context(), s, ordered, out, price))
	updateConversion(conversion, protocol, out)
	rec.RequestedModel = modelName
	if hit := hitRoute(ordered, out); hit != nil {
		rec.PublicID = hit.PublicID
		if hit.PublicID != "" {
			rec.ModelAlias = hit.PublicID
		}
		if hit.ModelID != 0 {
			id := hit.ModelID
			rec.ModelID = &id
		}
	} else if resolved.PublicID != "" {
		rec.PublicID = resolved.PublicID
		rec.ModelAlias = resolved.PublicID
	}
	if lease != nil {
		if n, ok := billable(out.InputTokens, out.OutputTokens, out.TotalTokens); ok {
			lease.SetActual(n)
		}
	}
}

func splitLatency(rec usage.Record) usage.LatencySplit {
	var out usage.LatencySplit
	if rec.UpstreamTTFTMs != nil {
		out.UpstreamMs = *rec.UpstreamTTFTMs
	}
	if rec.GatewayTTFTMs != nil && rec.UpstreamTTFTMs != nil && *rec.GatewayTTFTMs > *rec.UpstreamTTFTMs {
		out.GatewayMs = *rec.GatewayTTFTMs - *rec.UpstreamTTFTMs
	}
	if rec.IsStream && rec.GatewayTTFTMs != nil && rec.TotalDurationMs > *rec.GatewayTTFTMs {
		out.StreamMs = rec.TotalDurationMs - *rec.GatewayTTFTMs
	}
	if rec.UpstreamReasoningFirst != nil && rec.UpstreamFirstContent != nil && *rec.UpstreamFirstContent > *rec.UpstreamReasoningFirst {
		out.ReasoningMs = *rec.UpstreamFirstContent - *rec.UpstreamReasoningFirst
	}
	return out
}

func streamRhythm(rec usage.Record, gaps []int64) *usage.StreamRhythm {
	if !rec.IsStream {
		return nil
	}
	rhythm := &usage.StreamRhythm{GapsMs: gaps}
	if rhythm.GapsMs == nil {
		rhythm.GapsMs = []int64{}
	}
	if len(rhythm.GapsMs) > 200 {
		rhythm.GapsMs = rhythm.GapsMs[:200]
	}
	if rec.UpstreamTTFTMs != nil {
		rhythm.FirstByteMs = *rec.UpstreamTTFTMs
	}
	if rec.ChunkGapAvgMs != nil {
		rhythm.GapAvgMs = *rec.ChunkGapAvgMs
	}
	if rec.ChunkGapMaxMs != nil {
		rhythm.GapMaxMs = *rec.ChunkGapMaxMs
	}
	return rhythm
}

func (s *Server) fail(w http.ResponseWriter, rec *usage.Record, protocol, code, msg, reqID string) {
	rec.Status = "error"
	rec.ErrorCode = code
	rec.HTTPStatus = apierr.Status(code)
	apierr.Write(w, protocol, code, msg, reqID)
}

func fillRecord(rec *usage.Record, out proxy.Output, price *store.Price) {
	rec.Provider = out.Provider
	rec.UpstreamModel = out.UpstreamModel
	rec.UpstreamRequestID = out.UpstreamRequestID
	rec.IsStream = out.Stream
	rec.RetryCount = out.RetryCount
	rec.ClientDisconnected = out.ClientDisconnected
	rec.HTTPStatus = out.HTTPStatus
	rec.FinishReason = out.FinishReason
	rec.InputTokens = out.InputTokens
	rec.OutputTokens = out.OutputTokens
	rec.TotalTokens = usage.Sum(out.InputTokens, out.OutputTokens, out.TotalTokens)
	rec.GatewayTTFTMs = usage.MsPtr(out.GatewayTTFT, out.HasGatewayTTFT)
	rec.UpstreamTTFTMs = usage.MsPtr(out.UpstreamTTFT, out.HasUpstreamTTFT)
	rec.UpstreamFirstContent = usage.MsPtr(out.FirstContent, out.HasFirstContent)
	rec.UpstreamReasoningFirst = usage.MsPtr(out.ReasoningFirst, out.HasReasoningFirst)
	if out.ChunkGapAvg > 0 || out.ChunkGapMax > 0 {
		rec.ChunkGapAvgMs = usage.MsPtr(out.ChunkGapAvg, true)
		rec.ChunkGapMaxMs = usage.MsPtr(out.ChunkGapMax, true)
	}
	if out.ProviderID != 0 {
		id := out.ProviderID
		rec.ProviderID = &id
	}
	parsed := usage.ParseUsage(out.UsageRaw)
	rec.CachedInputTokens = parsed.CachedInput
	rec.CacheWriteTokens = parsed.CacheWrite
	rec.ReasoningTokens = parsed.Reasoning
	rec.UsageRaw = parsed.Raw
	if price != nil {
		rec.InputPrice = &price.Input
		rec.OutputPrice = &price.Output
		if price.ID != 0 {
			id := price.ID
			rec.PriceVersionID = &id
		}
		charge := usage.ChargeUsage(rec.InputTokens, rec.OutputTokens, rec.CachedInputTokens, rec.CacheWriteTokens, rec.ReasoningTokens, usage.Price{
			ID: price.ID, Input: price.Input, Output: price.Output,
			CachedInput: price.CachedInput, CacheWrite: price.CacheWrite, Reasoning: price.Reasoning,
		})
		rec.Cost = charge.Total
		rec.CachedInputCost = charge.CachedInputCost
		rec.CacheWriteCost = charge.CacheWriteCost
		rec.ReasoningCost = charge.ReasoningCost
	}
	if out.ErrorCode == "" {
		rec.Status = "success"
		rec.ErrorCode = ""
		if rec.HTTPStatus == 0 {
			rec.HTTPStatus = http.StatusOK
		}
		return
	}
	rec.Status = "error"
	rec.ErrorCode = out.ErrorCode
	if rec.HTTPStatus == 0 {
		rec.HTTPStatus = apierr.Status(out.ErrorCode)
	}
}

func (s *Server) listModels(w http.ResponseWriter, r *http.Request) {
	reqID := auth.RequestID(r)
	w.Header().Set("X-Request-Id", reqID)
	key := auth.ExtractKey(r, "chat")
	if key == "" {
		apierr.Write(w, "chat", apierr.InvalidAPIKey, "Invalid API key", reqID)
		return
	}
	principal, err := s.store.Authenticate(r.Context(), auth.HashKey(key))
	if err != nil || principal.Expired(time.Now()) {
		apierr.Write(w, "chat", apierr.InvalidAPIKey, "Invalid API key", reqID)
		return
	}
	models, err := s.store.ListModels(r.Context())
	if err != nil {
		apierr.Write(w, "chat", apierr.Internal, "internal error", reqID)
		return
	}
	// 令牌设了白名单时，只列出它允许调用的模型。
	visible := make([]store.PublicModel, 0, len(models))
	for _, m := range models {
		if principal.ModelAllowed(m.ID) {
			visible = append(visible, m)
		}
	}
	models = visible
	type item struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		OwnedBy string `json:"owned_by"`
	}
	data := make([]item, 0, len(models))
	for _, m := range models {
		data = append(data, item{ID: m.ID, Object: "model", OwnedBy: m.OwnedBy})
	}
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
}

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	dbErr := s.store.Ping(ctx)
	var redisErr error
	if s.redis != nil {
		redisErr = s.redis.Ping(ctx)
	} else {
		redisErr = errors.New("redis not configured")
	}
	status := "ok"
	code := http.StatusOK
	if dbErr != nil {
		status = "error"
		code = http.StatusServiceUnavailable
	} else if redisErr != nil {
		// Redis 故障时网关仍可降级服务，健康检查返回 200 + degraded，避免被编排系统直接摘掉。
		status = "degraded"
	}
	writeJSON(w, code, map[string]string{
		"status":   status,
		"database": healthText(dbErr),
		"redis":    healthText(redisErr),
	})
}

func healthText(err error) string {
	if err == nil {
		return "ok"
	}
	return "error"
}

func (s *Server) model(ctx context.Context, alias string) (*store.ResolvedModel, *store.Price, error) {
	if s.cacheTTL > 0 {
		s.mu.Lock()
		if c, ok := s.models[alias]; ok && time.Now().Before(c.exp) {
			s.mu.Unlock()
			m := c.model
			return &m, c.price, nil
		}
		s.mu.Unlock()
	}
	m, err := s.store.ResolveModel(ctx, alias)
	if err != nil {
		return nil, nil, err
	}
	var price *store.Price
	if m.ID != 0 {
		p, ok, err := s.store.CurrentPrice(ctx, m.ID, time.Now())
		if err != nil {
			return nil, nil, err
		}
		if ok {
			price = &p
		}
	}
	if s.cacheTTL > 0 {
		cp := *m
		cp.Routes = append([]store.Route(nil), m.Routes...)
		s.mu.Lock()
		s.models[alias] = modelCache{model: cp, price: price, exp: time.Now().Add(s.cacheTTL)}
		s.mu.Unlock()
	}
	return m, price, nil
}

func (s *Server) spendMessage(ctx context.Context, userID int64, limits store.Limits) (string, error) {
	if limits.DailySpend <= 0 && limits.TotalSpend <= 0 {
		return "", nil
	}
	today, total, err := s.store.Spend(ctx, userID)
	if err != nil {
		return "", err
	}
	if limits.TotalSpend > 0 && total >= limits.TotalSpend {
		return "费用总额度已用完", nil
	}
	if limits.DailySpend > 0 && today >= limits.DailySpend {
		return "今日费用额度已用完，将于次日零点恢复", nil
	}
	return "", nil
}

func (s *Server) accountLimits(ctx context.Context, userID int64) (store.Limits, error) {
	if s.limitsTTL > 0 {
		s.mu.Lock()
		if c, ok := s.limits[userID]; ok && time.Now().Before(c.exp) {
			s.mu.Unlock()
			return c.lim, nil
		}
		s.mu.Unlock()
	}
	lim, err := s.store.Limits(ctx, userID)
	if err != nil {
		return store.Limits{}, err
	}
	if s.limitsTTL > 0 {
		s.mu.Lock()
		s.limits[userID] = limitCache{lim: lim, exp: time.Now().Add(s.limitsTTL)}
		s.mu.Unlock()
	}
	return lim, nil
}

func estimateTokens(body []byte) int64 {
	n := int64(utf8.RuneCount(body) / 4)
	if n < 1 {
		return 1
	}
	return n
}

func billable(in, out, total *int64) (int64, bool) {
	if in != nil && out != nil {
		return *in + *out, true
	}
	if total != nil {
		return *total, true
	}
	return 0, false
}

func priceForRoutes(ctx context.Context, s *Server, routes []store.Route, fallback *store.Price) *store.Price {
	if len(routes) == 0 || routes[0].ModelID == 0 {
		return fallback
	}
	p, ok, err := s.store.CurrentPrice(ctx, routes[0].ModelID, time.Now())
	if err != nil || !ok {
		return fallback
	}
	return &p
}

func priceAfter(ctx context.Context, s *Server, routes []store.Route, out proxy.Output, fallback *store.Price) *store.Price {
	hit := hitRoute(routes, out)
	if hit == nil || hit.ModelID == 0 {
		return fallback
	}
	p, ok, err := s.store.CurrentPrice(ctx, hit.ModelID, time.Now())
	if err != nil || !ok {
		return fallback
	}
	return &p
}

func hitRoute(routes []store.Route, out proxy.Output) *store.Route {
	for i := range routes {
		if out.ProviderID != 0 && routes[i].ProviderID == out.ProviderID && (out.UpstreamModel == "" || routes[i].UpstreamModel == out.UpstreamModel) {
			return &routes[i]
		}
	}
	if len(routes) == 1 {
		return &routes[0]
	}
	return nil
}

func updateConversion(conversion *usage.Conversion, protocol string, out proxy.Output) {
	if conversion == nil {
		return
	}
	conversion.ClientProtocol = protocol
	conversion.UpstreamProtocol = protocol
	conversion.Mode = "direct"
	conversion.Detail = out.Mode
	if out.Mode == "responses_to_chat" {
		conversion.Mode = "convert"
		conversion.UpstreamProtocol = "chat"
		conversion.Detail = "responses_to_chat"
	}
}

func contains(ss []string, v string) bool {
	for _, s := range ss {
		if s == v {
			return true
		}
	}
	return false
}

func join(ss []string) string {
	if len(ss) == 0 {
		return "none"
	}
	out := ss[0]
	for _, s := range ss[1:] {
		out += ", " + s
	}
	return out
}
