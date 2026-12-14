package gateway

import (
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"

	"aihub/internal/apierr"
	"aihub/internal/auth"
	"aihub/internal/ratelimit"
	"aihub/internal/store"
	"aihub/internal/usage"
	"aihub/internal/voice"
)

// handleAudioSpeech implements OpenAI-compatible POST /v1/audio/speech.
// It converts HTTP text input into a Doubao bidirectional TTS WebSocket session when upstream is official,
// or into Eva gateway dialect TTS when upstream is already a gateway dialect endpoint.
func (s *Server) handleAudioSpeech(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	reqID := auth.RequestID(r)
	w.Header().Set("X-Request-Id", reqID)
	tw := &trackWriter{ResponseWriter: w}

	rec := usage.Record{RequestID: reqID, Protocol: "audio_speech", Status: "error", ErrorCode: apierr.Internal, CreatedAt: started}
	var lease *ratelimit.Lease
	defer func() {
		if lease != nil {
			lease.Release()
		}
		rec.TotalDurationMs = time.Since(started).Milliseconds()
		if !s.traceOff && rec.Trace == nil {
			rec.Trace = &usage.TraceDoc{RequestID: reqID, UserID: rec.UserID, TokenID: rec.TokenID, Status: rec.Status, ErrorCode: rec.ErrorCode, CreatedAt: started}
		}
		if s.usage != nil {
			s.usage.Enqueue(rec)
		}
	}()

	key := auth.ExtractKey(r, "chat")
	if key == "" {
		key = strings.TrimSpace(r.Header.Get("X-Api-Key"))
	}
	if key == "" {
		s.fail(tw, &rec, "chat", apierr.InvalidAPIKey, "Invalid API key", reqID)
		return
	}
	principal, err := s.store.Authenticate(r.Context(), auth.HashKey(key))
	if err != nil || principal.Expired(time.Now()) {
		s.fail(tw, &rec, "chat", apierr.InvalidAPIKey, "Invalid API key", reqID)
		return
	}
	uid := principal.UserID
	tid := principal.TokenID
	rec.UserID, rec.TokenID = &uid, &tid

	body, err := readBody(tw, r, s.maxBody, s.bodyTimeout)
	if err != nil {
		s.fail(tw, &rec, "chat", apierr.InvalidRequest, "invalid request body", reqID)
		return
	}
	var reqBody struct {
		Model          string `json:"model"`
		Input          string `json:"input"`
		Voice          string `json:"voice"`
		ResponseFormat string `json:"response_format"`
	}
	if json.Unmarshal(body, &reqBody) != nil || reqBody.Model == "" || reqBody.Input == "" {
		s.fail(tw, &rec, "chat", apierr.InvalidRequest, "model and input are required", reqID)
		return
	}
	rec.ModelAlias, rec.RequestedModel = reqBody.Model, reqBody.Model
	if !principal.ModelAllowed(reqBody.Model) {
		s.fail(tw, &rec, "chat", apierr.InvalidAPIKey, "Invalid API key", reqID)
		return
	}
	resolved, _, err := s.model(r.Context(), reqBody.Model)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.fail(tw, &rec, "chat", apierr.ModelNotFound, "Model not found", reqID)
			return
		}
		s.fail(tw, &rec, "chat", apierr.Internal, "internal error", reqID)
		return
	}
	if len(resolved.Routes) == 0 {
		s.fail(tw, &rec, "chat", apierr.UpstreamError, "model has no active upstream", reqID)
		return
	}
	limits, err := s.accountLimits(r.Context(), principal.UserID)
	if err != nil {
		s.fail(tw, &rec, "chat", apierr.Internal, "internal error", reqID)
		return
	}
	if msg, spendErr := s.spendMessage(r.Context(), principal.UserID, limits); spendErr != nil {
		s.fail(tw, &rec, "chat", apierr.Internal, "internal error", reqID)
		return
	} else if msg != "" {
		s.fail(tw, &rec, "chat", apierr.RateLimitExceeded, msg, reqID)
		return
	}
	if s.limiter != nil {
		lease, err = s.limiter.Acquire(r.Context(), principal.UserID, ratelimit.Limits{
			RPM: limits.RPM, TPM: limits.TPM, TPD: limits.TPD, Concurrency: limits.Concurrency,
		}, int64(len([]rune(reqBody.Input))), reqID)
		if err != nil {
			code := apierr.RateLimitExceeded
			if errors.Is(err, ratelimit.ErrConcurrency) {
				code = apierr.ConcurrencyExceeded
			}
			var snap ratelimit.Snapshot
			if got, e := s.limiter.Snapshot(r.Context(), principal.UserID); e == nil {
				snap = got
			}
			setRateLimitHeaders(tw, limits, snap, code)
			s.fail(tw, &rec, "chat", code, "Rate limit exceeded", reqID)
			return
		}
		if got, e := s.limiter.Snapshot(r.Context(), principal.UserID); e == nil {
			setRateLimitHeaders(tw, limits, got, "")
		}
	}

	rt := resolved.Routes[0]
	rec.Provider, rec.UpstreamModel = rt.ProviderName, rt.UpstreamModel
	audio, mode, err := voice.SynthesizeHTTP(r.Context(), voice.HTTPSynthInput{
		UpstreamURL: rewriteWS(rt.BaseURL), UpstreamKey: rt.UpstreamKey, ResourceID: rt.UpstreamModel,
		Text: reqBody.Input, Voice: reqBody.Voice, RequestID: reqID,
	})
	rec.Trace = &usage.TraceDoc{
		RequestID: reqID, UserID: &uid, TokenID: &tid, Status: "success", CreatedAt: started,
		Provider: rt.ProviderName, UpstreamModel: rt.UpstreamModel,
		Conversion: &usage.Conversion{
			ClientProtocol: "openai_audio_speech", UpstreamProtocol: upstreamVoiceProto(mode, "tts"), Mode: mode,
		},
	}
	if err != nil {
		rec.Status = "error"
		rec.ErrorCode = apierr.UpstreamError
		rec.Trace.Status = "error"
		rec.Trace.ErrorCode = apierr.UpstreamError
		s.fail(tw, &rec, "chat", apierr.UpstreamError, err.Error(), reqID)
		return
	}
	format := reqBody.ResponseFormat
	if format == "" {
		format = "mp3"
	}
	tw.Header().Set("Content-Type", audioContentType(format))
	tw.WriteHeader(http.StatusOK)
	_, _ = tw.Write(audio)
	rec.Status = "success"
	rec.ErrorCode = ""
	rec.HTTPStatus = 200
}

// handleAudioTranscriptions implements OpenAI-compatible POST /v1/audio/transcriptions.
func (s *Server) handleAudioTranscriptions(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	reqID := auth.RequestID(r)
	w.Header().Set("X-Request-Id", reqID)
	tw := &trackWriter{ResponseWriter: w}
	rec := usage.Record{RequestID: reqID, Protocol: "audio_transcriptions", Status: "error", ErrorCode: apierr.Internal, CreatedAt: started}
	var lease *ratelimit.Lease
	defer func() {
		if lease != nil {
			lease.Release()
		}
		rec.TotalDurationMs = time.Since(started).Milliseconds()
		if s.usage != nil {
			s.usage.Enqueue(rec)
		}
	}()

	key := auth.ExtractKey(r, "chat")
	if key == "" {
		key = strings.TrimSpace(r.Header.Get("X-Api-Key"))
	}
	if key == "" {
		s.fail(tw, &rec, "chat", apierr.InvalidAPIKey, "Invalid API key", reqID)
		return
	}
	principal, err := s.store.Authenticate(r.Context(), auth.HashKey(key))
	if err != nil || principal.Expired(time.Now()) {
		s.fail(tw, &rec, "chat", apierr.InvalidAPIKey, "Invalid API key", reqID)
		return
	}
	uid := principal.UserID
	tid := principal.TokenID
	rec.UserID, rec.TokenID = &uid, &tid

	if err := r.ParseMultipartForm(s.maxBody); err != nil {
		s.fail(tw, &rec, "chat", apierr.InvalidRequest, "multipart form required", reqID)
		return
	}
	modelName := r.FormValue("model")
	if modelName == "" {
		s.fail(tw, &rec, "chat", apierr.InvalidRequest, "model is required", reqID)
		return
	}
	rec.ModelAlias, rec.RequestedModel = modelName, modelName
	if !principal.ModelAllowed(modelName) {
		s.fail(tw, &rec, "chat", apierr.InvalidAPIKey, "Invalid API key", reqID)
		return
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		s.fail(tw, &rec, "chat", apierr.InvalidRequest, "file is required", reqID)
		return
	}
	defer file.Close()
	pcm, err := readUploadedAudio(file)
	if err != nil {
		s.fail(tw, &rec, "chat", apierr.InvalidRequest, err.Error(), reqID)
		return
	}
	resolved, _, err := s.model(r.Context(), modelName)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.fail(tw, &rec, "chat", apierr.ModelNotFound, "Model not found", reqID)
			return
		}
		s.fail(tw, &rec, "chat", apierr.Internal, "internal error", reqID)
		return
	}
	if len(resolved.Routes) == 0 {
		s.fail(tw, &rec, "chat", apierr.UpstreamError, "model has no active upstream", reqID)
		return
	}
	limits, err := s.accountLimits(r.Context(), principal.UserID)
	if err != nil {
		s.fail(tw, &rec, "chat", apierr.Internal, "internal error", reqID)
		return
	}
	if msg, spendErr := s.spendMessage(r.Context(), principal.UserID, limits); spendErr != nil {
		s.fail(tw, &rec, "chat", apierr.Internal, "internal error", reqID)
		return
	} else if msg != "" {
		s.fail(tw, &rec, "chat", apierr.RateLimitExceeded, msg, reqID)
		return
	}
	if s.limiter != nil {
		lease, err = s.limiter.Acquire(r.Context(), principal.UserID, ratelimit.Limits{
			RPM: limits.RPM, TPM: limits.TPM, TPD: limits.TPD, Concurrency: limits.Concurrency,
		}, 1, reqID)
		if err != nil {
			code := apierr.RateLimitExceeded
			if errors.Is(err, ratelimit.ErrConcurrency) {
				code = apierr.ConcurrencyExceeded
			}
			var snap ratelimit.Snapshot
			if got, e := s.limiter.Snapshot(r.Context(), principal.UserID); e == nil {
				snap = got
			}
			setRateLimitHeaders(tw, limits, snap, code)
			s.fail(tw, &rec, "chat", code, "Rate limit exceeded", reqID)
			return
		}
		if got, e := s.limiter.Snapshot(r.Context(), principal.UserID); e == nil {
			setRateLimitHeaders(tw, limits, got, "")
		}
	}
	rt := resolved.Routes[0]
	rec.Provider, rec.UpstreamModel = rt.ProviderName, rt.UpstreamModel
	text, mode, err := voice.TranscribeHTTP(r.Context(), voice.HTTPTranscribeInput{
		UpstreamURL: rewriteWS(rt.BaseURL), UpstreamKey: rt.UpstreamKey, ResourceID: rt.UpstreamModel,
		PCM: pcm, RequestID: reqID,
	})
	rec.Trace = &usage.TraceDoc{
		RequestID: reqID, UserID: &uid, TokenID: &tid, CreatedAt: started,
		Provider: rt.ProviderName, UpstreamModel: rt.UpstreamModel,
		Conversion: &usage.Conversion{
			ClientProtocol: "openai_audio_transcriptions", UpstreamProtocol: upstreamVoiceProto(mode, "asr"), Mode: mode,
		},
	}
	if err != nil {
		rec.Status = "error"
		rec.ErrorCode = apierr.UpstreamError
		rec.Trace.Status = "error"
		rec.Trace.ErrorCode = apierr.UpstreamError
		s.fail(tw, &rec, "chat", apierr.UpstreamError, err.Error(), reqID)
		return
	}
	rec.Status = "success"
	rec.ErrorCode = ""
	rec.HTTPStatus = 200
	rec.Trace.Status = "success"
	writeJSON(tw, http.StatusOK, map[string]any{"text": text})
}

func rewriteWS(raw string) string {
	if strings.HasPrefix(raw, "ws://") || strings.HasPrefix(raw, "wss://") {
		return raw
	}
	raw = strings.Replace(raw, "https://", "wss://", 1)
	raw = strings.Replace(raw, "http://", "ws://", 1)
	return raw
}

func upstreamVoiceProto(mode, kind string) string {
	if mode == voice.ModeConvert {
		return "volcengine_" + kind
	}
	return "gateway_" + kind
}

func audioContentType(format string) string {
	switch strings.ToLower(format) {
	case "wav":
		return "audio/wav"
	case "opus":
		return "audio/opus"
	case "aac":
		return "audio/aac"
	case "flac":
		return "audio/flac"
	case "pcm":
		return "audio/pcm"
	default:
		return "audio/mpeg"
	}
}

func readUploadedAudio(file multipart.File) ([]byte, error) {
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, err
	}
	if len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WAVE" {
		return extractWAVPCM(data)
	}
	return data, nil
}

func extractWAVPCM(data []byte) ([]byte, error) {
	off := 12
	for off+8 <= len(data) {
		id := string(data[off : off+4])
		size := int(uint32(data[off+4]) | uint32(data[off+5])<<8 | uint32(data[off+6])<<16 | uint32(data[off+7])<<24)
		off += 8
		if size < 0 || off+size > len(data) {
			return nil, errors.New("truncated wav")
		}
		if id == "data" {
			return append([]byte(nil), data[off:off+size]...), nil
		}
		off += size
		if size%2 == 1 {
			off++
		}
	}
	return nil, errors.New("wav missing data chunk")
}
