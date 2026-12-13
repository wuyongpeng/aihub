// Package apierr 把内部错误码映射成 OpenAI / Anthropic 各自的 JSON 与 SSE 错误。
package apierr

import (
	"encoding/json"
	"net/http"
)

const (
	InvalidAPIKey                 = "invalid_api_key"
	InvalidRequest                = "invalid_request"
	ModelNotFound                 = "model_not_found"
	ProtocolNotSupportedForModel  = "protocol_not_supported_for_model"
	ProtocolConversionUnsupported = "protocol_conversion_unsupported"
	RateLimitExceeded             = "rate_limit_exceeded"
	ConcurrencyExceeded           = "concurrency_exceeded"
	UpstreamError                 = "upstream_error"
	UpstreamTimeoutFirstByte      = "upstream_timeout_first_byte"
	UpstreamTimeoutIdle           = "upstream_timeout_idle"
	UpstreamTimeoutTotal          = "upstream_timeout_total"
	ProviderCircuitOpen           = "provider_circuit_open"
	ClientDisconnected            = "client_disconnected"
	Internal                      = "internal_error"
)

// Status 是错误码到 HTTP 状态的唯一映射，README 中的对照表与此保持一致。
func Status(code string) int {
	switch code {
	case InvalidAPIKey:
		return http.StatusUnauthorized
	case ModelNotFound:
		return http.StatusNotFound
	case InvalidRequest, ProtocolNotSupportedForModel, ProtocolConversionUnsupported:
		return http.StatusBadRequest
	case RateLimitExceeded, ConcurrencyExceeded:
		return http.StatusTooManyRequests
	case UpstreamError:
		return http.StatusBadGateway
	case UpstreamTimeoutFirstByte, UpstreamTimeoutIdle, UpstreamTimeoutTotal:
		return http.StatusGatewayTimeout
	case ProviderCircuitOpen:
		return http.StatusServiceUnavailable
	case ClientDisconnected:
		return 499
	default:
		return http.StatusInternalServerError
	}
}

func openAIType(code string) string {
	switch code {
	case InvalidAPIKey:
		return "authentication_error"
	case RateLimitExceeded, ConcurrencyExceeded:
		return "rate_limit_error"
	case ModelNotFound, InvalidRequest, ProtocolNotSupportedForModel, ProtocolConversionUnsupported:
		return "invalid_request_error"
	default:
		return "server_error"
	}
}

type openAIBody struct {
	Error struct {
		Message   string `json:"message"`
		Type      string `json:"type"`
		Code      string `json:"code"`
		RequestID string `json:"request_id"`
	} `json:"error"`
}

type anthropicBody struct {
	Type  string `json:"type"`
	Error struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
	RequestID string `json:"request_id"`
}

func openAIPayload(code, msg, reqID string) []byte {
	var b openAIBody
	b.Error.Message = msg
	b.Error.Type = openAIType(code)
	b.Error.Code = code
	b.Error.RequestID = reqID
	out, _ := json.Marshal(b)
	return out
}

func anthropicPayload(code, msg, reqID string) []byte {
	var b anthropicBody
	b.Type = "error"
	// Anthropic 错误体没有独立 code 字段，标准化错误码放在 error.type。
	b.Error.Type = code
	b.Error.Message = msg
	b.RequestID = reqID
	out, _ := json.Marshal(b)
	return out
}

func IsAnthropic(protocol string) bool {
	return protocol == "messages"
}

// Write 在尚未向客户端输出正文时写一条协议对应的 JSON 错误。
func Write(w http.ResponseWriter, protocol, code, msg, reqID string) {
	status := Status(code)
	w.Header().Set("X-Request-Id", reqID)
	w.Header().Set("X-Trace-Url", "/trace/"+reqID)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if IsAnthropic(protocol) {
		_, _ = w.Write(anthropicPayload(code, msg, reqID))
	} else {
		_, _ = w.Write(openAIPayload(code, msg, reqID))
	}
}

// WriteStream 在流已经开始后追加一条协议对应的 SSE 错误事件。调用方负责 Flush。
func WriteStream(w http.ResponseWriter, protocol, code, msg, reqID string) {
	w.Header().Set("X-Trace-Url", "/trace/"+reqID)
	if IsAnthropic(protocol) {
		_, _ = w.Write([]byte("event: error\ndata: "))
		_, _ = w.Write(anthropicPayload(code, msg, reqID))
		_, _ = w.Write([]byte("\n\n"))
	} else {
		_, _ = w.Write([]byte("data: "))
		_, _ = w.Write(openAIPayload(code, msg, reqID))
		_, _ = w.Write([]byte("\n\n"))
	}
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}
