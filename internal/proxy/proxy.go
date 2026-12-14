// Package proxy 把已认证的请求转发到上游。
//
// 写出给客户端的第一个字节之前，5xx、连接失败、首包超时可以换下一条上游。
// 一旦写出过正文，就不再切换；后续失败改成对应协议的 SSE 错误事件。
//
// 时间口径（也写在 README 里）：
//   - 上游 TTFT：从发起上游请求到读到响应体第一个字节。
//   - 网关 TTFT：从网关收到客户端请求到向客户端写出第一个字节。
//   - 内容首 token：各协议定义的第一个内容事件，时刻取该事件所在读取块到达的时间，起点仍是发起上游请求。
package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync"
	"time"

	"aihub/internal/apierr"
	"aihub/internal/breaker"
	"aihub/internal/protocol/chat"
	"aihub/internal/protocol/convert"
	"aihub/internal/protocol/messages"
	"aihub/internal/protocol/responses"
	"aihub/internal/store"
)

const (
	modeDirect          = "direct"
	modeResponsesToChat = "responses_to_chat"
)

var (
	errFirstByte = errors.New("upstream first-byte timeout")
	errIdle      = errors.New("upstream idle timeout")
)

type Route struct {
	ProviderID        int64
	ProviderName      string
	ProtocolFamily    string
	SupportsResponses bool
	BaseURL           string
	PathPrefix        string
	UpstreamKey       string
	UpstreamModel     string
	FirstByteTimeout  time.Duration
	IdleTimeout       time.Duration
	TotalTimeout      time.Duration
}

type Input struct {
	Context            context.Context
	Response           http.ResponseWriter
	Protocol           string
	Body               []byte
	ModelAlias         string
	RequestID          string
	Header             http.Header
	Routes             []Route
	Started            time.Time
	Keepalive          time.Duration
	ForwardMockHeaders bool
	// 阶段回调只在内存里打点，不写库，也不读取正文。
	OnConnectStart func()
	// OnConnected 在 TCP / TLS 连接建立完成时调用，reused 表示复用了已有连接。
	OnConnected  func(reused bool)
	OnConnectEnd func(ok bool, code string)
	// OnFirstByteArrived 在读到上游第一段正文时立刻调用，用来给首包阶段计时。
	// OnFirstByte 在整段响应结束后才调用，只用于标记失败。
	OnFirstByteArrived func()
	OnFirstByte        func(ok bool, code string)
	OnStreamEnd        func(ok bool, code string)
	OnAttempt          func(AttemptTrace)
}

// AttemptTrace 记录一次上游尝试的结果，不含请求或响应正文。
type AttemptTrace struct {
	Provider      string
	UpstreamModel string
	ErrorCode     string
	ErrorMessage  string
	Duration      time.Duration
	SwitchedTo    string
}

type Output struct {
	Written            bool
	HTTPStatus         int
	ErrorCode          string
	ErrorMessage       string
	Retryable          bool
	RetryCount         int
	Mode               string
	Provider           string
	ProviderID         int64
	UpstreamModel      string
	UpstreamRequestID  string
	InputTokens        *int64
	OutputTokens       *int64
	TotalTokens        *int64
	GatewayTTFT        time.Duration
	UpstreamTTFT       time.Duration
	FirstContent       time.Duration
	ReasoningFirst     time.Duration
	HasReasoningFirst  bool
	HasGatewayTTFT     bool
	HasUpstreamTTFT    bool
	HasFirstContent    bool
	ChunkGapAvg        time.Duration
	ChunkGapMax        time.Duration
	ChunkGapsMs        []int64
	FinishReason       string
	ClientDisconnected bool
	Stream             bool
	UsageRaw           []byte
}

type Plan struct {
	Route Route
	Mode  string
}

type Proxy struct {
	client    *http.Client
	breaker   *breaker.Breaker
	log       *slog.Logger
	keepalive time.Duration
}

func New(b *breaker.Breaker, log *slog.Logger, keepalive time.Duration) *Proxy {
	if log == nil {
		log = slog.Default()
	}
	if keepalive <= 0 {
		keepalive = 15 * time.Second
	}
	return &Proxy{
		client: &http.Client{
			// 不设置 Client.Timeout。首包、空闲、总时长由代理自己计时。
			// 也不强制 HTTP/2，HTTP/2 与 gRPC 流式留在 Roadmap。
			Transport: &http.Transport{
				Proxy: http.ProxyFromEnvironment,
				DialContext: (&net.Dialer{
					Timeout:   10 * time.Second,
					KeepAlive: 30 * time.Second,
				}).DialContext,
				MaxIdleConns:          128,
				MaxIdleConnsPerHost:   32,
				IdleConnTimeout:       90 * time.Second,
				TLSHandshakeTimeout:   10 * time.Second,
				ExpectContinueTimeout: time.Second,
			},
		},
		breaker:   b,
		log:       log,
		keepalive: keepalive,
	}
}

// BuildPlans 决定每条上游是直通还是纯文本转换。
// 客户端协议不在任何上游的能力范围内时返回 protocol_not_supported_for_model。
// 只有转换能接、但内容含工具或非文本时返回 protocol_conversion_unsupported。
func BuildPlans(protocol, alias string, body []byte, routes []Route) ([]Plan, string, string) {
	var plans []Plan
	unsupportedContent := false
	for _, rt := range routes {
		switch protocol {
		case "chat":
			if rt.ProtocolFamily == "openai" {
				plans = append(plans, Plan{Route: rt, Mode: modeDirect})
			}
		case "messages":
			if rt.ProtocolFamily == "anthropic" {
				plans = append(plans, Plan{Route: rt, Mode: modeDirect})
			}
		case "responses":
			if rt.ProtocolFamily == "openai" && rt.SupportsResponses {
				plans = append(plans, Plan{Route: rt, Mode: modeDirect})
				continue
			}
			if rt.ProtocolFamily == "openai" {
				if _, err := convert.ResponsesToChat(body, rt.UpstreamModel); err != nil {
					if errors.Is(err, convert.ErrUnsupported) {
						unsupportedContent = true
						continue
					}
					return nil, apierr.InvalidRequest, err.Error()
				}
				plans = append(plans, Plan{Route: rt, Mode: modeResponsesToChat})
			}
		}
	}
	if len(plans) > 0 {
		return plans, "", ""
	}
	if unsupportedContent {
		return nil, apierr.ProtocolConversionUnsupported, "protocol conversion only supports plain text without tools"
	}
	return nil, apierr.ProtocolNotSupportedForModel,
		fmt.Sprintf("protocol %s is not supported for model %s", protocol, alias)
}

func (p *Proxy) Serve(in Input) Output {
	if in.Started.IsZero() {
		in.Started = time.Now()
	}
	if in.Context == nil {
		in.Context = context.Background()
	}
	if in.Keepalive <= 0 {
		in.Keepalive = p.keepalive
	}
	stream := requestStream(in.Body)
	plans, code, msg := BuildPlans(in.Protocol, in.ModelAlias, in.Body, in.Routes)
	if code != "" {
		out := Output{ErrorCode: code, ErrorMessage: msg, Stream: stream}
		return p.finishClient(in, out)
	}

	// 按 priority 升序尝试。写出首字节之前才能换下一条；按延迟或成本选路留在 Roadmap。
	var last Output
	tried := 0
	for i, plan := range plans {
		if in.Context.Err() != nil {
			last = Output{ErrorCode: apierr.ClientDisconnected, ClientDisconnected: true, Stream: stream}
			break
		}
		allowed := true
		if p.breaker != nil {
			ok, err := p.breaker.Allow(in.Context, plan.Route.ProviderID, plan.Route.TotalTimeout)
			if err != nil {
				allowed = true
			} else {
				allowed = ok
			}
		}
		if !allowed {
			last = Output{
				ErrorCode:     apierr.ProviderCircuitOpen,
				ErrorMessage:  "provider circuit is open: " + plan.Route.ProviderName,
				Provider:      plan.Route.ProviderName,
				ProviderID:    plan.Route.ProviderID,
				UpstreamModel: plan.Route.UpstreamModel,
				Stream:        stream,
			}
			switched := ""
			if i < len(plans)-1 {
				switched = plans[i+1].Route.ProviderName
			}
			noteAttempt(in, plan, last, switched)
			continue
		}
		tried++
		startedAttempt := time.Now()
		out := p.attempt(in, plan, stream)
		out.RetryCount = tried - 1
		out.Provider = plan.Route.ProviderName
		out.Mode = plan.Mode
		out.ProviderID = plan.Route.ProviderID
		out.UpstreamModel = plan.Route.UpstreamModel
		out.Stream = stream
		switched := ""
		if out.ErrorCode != "" && !out.Written && out.Retryable && i < len(plans)-1 {
			switched = plans[i+1].Route.ProviderName
		}
		noteAttemptSince(in, plan, out, switched, startedAttempt)
		if out.ErrorCode == "" {
			if p.breaker != nil {
				p.breaker.Success(context.Background(), plan.Route.ProviderID)
			}
			return out
		}
		if isProviderFault(out.ErrorCode) && p.breaker != nil {
			p.breaker.Failure(context.Background(), plan.Route.ProviderID)
		}
		last = out
		// 已经写过正文，或者这种错误不允许换上游，就停。
		if out.Written || !out.Retryable || i == len(plans)-1 {
			return p.finishClient(in, out)
		}
		p.log.Warn("upstream failed before first byte, trying next",
			"request_id", in.RequestID,
			"provider", plan.Route.ProviderName,
			"error_code", out.ErrorCode,
			"err", out.ErrorMessage,
		)
	}
	if last.ErrorCode == "" {
		last.ErrorCode = apierr.ProviderCircuitOpen
		last.ErrorMessage = "provider circuit is open"
		last.Stream = stream
	}
	if tried > 0 {
		last.RetryCount = tried - 1
	}
	return p.finishClient(in, last)
}

func noteAttempt(in Input, plan Plan, out Output, switched string) {
	noteAttemptSince(in, plan, out, switched, time.Now())
}

func noteAttemptSince(in Input, plan Plan, out Output, switched string, started time.Time) {
	if in.OnAttempt == nil {
		return
	}
	in.OnAttempt(AttemptTrace{
		Provider: plan.Route.ProviderName, UpstreamModel: plan.Route.UpstreamModel,
		ErrorCode: out.ErrorCode, ErrorMessage: out.ErrorMessage, Duration: time.Since(started), SwitchedTo: switched,
	})
}

func isProviderFault(code string) bool {
	switch code {
	case apierr.UpstreamError, apierr.UpstreamTimeoutFirstByte, apierr.UpstreamTimeoutIdle, apierr.UpstreamTimeoutTotal:
		return true
	default:
		return false
	}
}

func (p *Proxy) finishClient(in Input, out Output) Output {
	if out.ClientDisconnected || in.Response == nil {
		if out.HTTPStatus == 0 && out.ErrorCode != "" {
			out.HTTPStatus = apierr.Status(out.ErrorCode)
		}
		return out
	}
	if out.ErrorCode == "" {
		if out.HTTPStatus == 0 {
			out.HTTPStatus = http.StatusOK
		}
		return out
	}
	msg := out.ErrorMessage
	if msg == "" {
		msg = defaultMessage(out.ErrorCode)
	}
	if out.Written {
		// 状态码已经随着第一段正文发出，只能再追加 SSE 错误。
		apierr.WriteStream(in.Response, in.Protocol, out.ErrorCode, msg, in.RequestID)
		if out.HTTPStatus == 0 {
			out.HTTPStatus = http.StatusOK
		}
		return out
	}
	apierr.Write(in.Response, in.Protocol, out.ErrorCode, msg, in.RequestID)
	out.HTTPStatus = apierr.Status(out.ErrorCode)
	return out
}

func defaultMessage(code string) string {
	switch code {
	case apierr.UpstreamTimeoutFirstByte:
		return "Upstream first-byte timeout"
	case apierr.UpstreamTimeoutIdle:
		return "Upstream idle timeout"
	case apierr.UpstreamTimeoutTotal:
		return "Upstream total timeout"
	case apierr.UpstreamError:
		return "Upstream error"
	case apierr.ProviderCircuitOpen:
		return "Provider circuit is open"
	case apierr.ClientDisconnected:
		return "Client disconnected"
	default:
		return code
	}
}

func requestStream(body []byte) bool {
	var m struct {
		Stream bool `json:"stream"`
	}
	_ = json.Unmarshal(body, &m)
	return m.Stream
}

func (p *Proxy) attempt(in Input, plan Plan, stream bool) Output {
	upstreamBody, strip, err := prepareBody(in, plan)
	if err != nil {
		code := apierr.InvalidRequest
		if errors.Is(err, convert.ErrUnsupported) {
			code = apierr.ProtocolConversionUnsupported
		}
		return Output{ErrorCode: code, ErrorMessage: err.Error(), Stream: stream}
	}
	path := endpointPath(in.Protocol, plan.Mode)
	url := joinURL(plan.Route.BaseURL, plan.Route.PathPrefix, path)
	parent := in.Context
	totalTimeout := plan.Route.TotalTimeout
	if totalTimeout <= 0 {
		totalTimeout = 5 * time.Minute
	}
	totalCtx, totalCancel := context.WithTimeout(parent, totalTimeout)
	defer totalCancel()
	upCtx, upCancel := context.WithCancelCause(totalCtx)
	defer upCancel(nil)

	req, err := http.NewRequestWithContext(upCtx, http.MethodPost, url, bytes.NewReader(upstreamBody))
	if err != nil {
		return Output{ErrorCode: apierr.Internal, ErrorMessage: err.Error(), Stream: stream}
	}
	applyHeaders(req, in, plan, stream)

	watch := &firstByteWatch{}
	fbTimeout := plan.Route.FirstByteTimeout
	if fbTimeout <= 0 {
		fbTimeout = 30 * time.Second
	}
	timer := time.AfterFunc(fbTimeout, func() {
		if watch.fire() {
			upCancel(errFirstByte)
		}
	})
	defer timer.Stop()

	if in.OnConnectStart != nil {
		in.OnConnectStart()
	}
	if in.OnConnected != nil {
		var once sync.Once
		req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
			GotConn: func(info httptrace.GotConnInfo) {
				once.Do(func() { in.OnConnected(info.Reused) })
			},
		}))
	}
	upstreamStarted := time.Now()
	resp, err := p.client.Do(req)
	if err != nil {
		timer.Stop()
		out := Output{Stream: stream}
		fillClassify(&out, parent, totalCtx, upCtx, false)
		if out.ErrorCode == apierr.UpstreamError {
			out.Retryable = true
			out.ErrorMessage = trimErr(err.Error())
		}
		if in.OnConnectEnd != nil {
			in.OnConnectEnd(false, out.ErrorCode)
		}
		return out
	}
	defer resp.Body.Close()
	out := Output{Stream: stream, UpstreamRequestID: upstreamRequestID(resp.Header)}
	if resp.StatusCode >= 500 {
		timer.Stop()
		out.ErrorCode = apierr.UpstreamError
		out.Retryable = true
		out.ErrorMessage = fmt.Sprintf("upstream status %d: %s", resp.StatusCode, trimErr(readSnippet(resp.Body)))
		if in.OnConnectEnd != nil {
			in.OnConnectEnd(false, out.ErrorCode)
		}
		return out
	}
	if resp.StatusCode >= 400 {
		timer.Stop()
		out.ErrorCode = apierr.UpstreamError
		out.Retryable = false
		out.ErrorMessage = fmt.Sprintf("upstream status %d: %s", resp.StatusCode, trimErr(readSnippet(resp.Body)))
		if in.OnConnectEnd != nil {
			in.OnConnectEnd(false, out.ErrorCode)
		}
		return out
	}
	if in.OnConnectEnd != nil {
		in.OnConnectEnd(true, "")
	}

	var got Output
	if !stream {
		got = p.readBuffered(in, plan, resp, &out, watch, timer, parent, totalCtx, upCtx, upCancel, upstreamStarted)
	} else {
		got = p.pipeStream(in, plan, resp, &out, strip, watch, timer, parent, totalCtx, upCtx, upCancel, upstreamStarted)
	}
	if in.OnFirstByte != nil {
		if got.HasUpstreamTTFT {
			in.OnFirstByte(true, "")
		} else {
			in.OnFirstByte(false, got.ErrorCode)
		}
	}
	if stream && in.OnStreamEnd != nil {
		if got.HasUpstreamTTFT && got.ErrorCode == "" {
			in.OnStreamEnd(true, "")
		} else if got.HasUpstreamTTFT {
			in.OnStreamEnd(false, got.ErrorCode)
		}
	}
	return got
}

func prepareBody(in Input, plan Plan) ([]byte, bool, error) {
	switch plan.Mode {
	case modeResponsesToChat:
		b, err := convert.ResponsesToChat(in.Body, plan.Route.UpstreamModel)
		return b, false, err
	default:
		switch in.Protocol {
		case "chat":
			return chat.PrepareUpstream(in.Body, plan.Route.UpstreamModel)
		case "responses":
			b, err := responses.PrepareUpstream(in.Body, plan.Route.UpstreamModel)
			return b, false, err
		case "messages":
			b, err := messages.PrepareUpstream(in.Body, plan.Route.UpstreamModel)
			return b, false, err
		default:
			return nil, false, fmt.Errorf("unknown protocol %s", in.Protocol)
		}
	}
}

// endpointPath 返回接口前缀之后的路径。前缀由供应商的 path_prefix 决定，不同厂商不一样。
func endpointPath(protocol, mode string) string {
	if mode == modeResponsesToChat {
		return "/chat/completions"
	}
	switch protocol {
	case "chat":
		return "/chat/completions"
	case "responses":
		return "/responses"
	case "messages":
		return "/messages"
	default:
		return "/"
	}
}

// joinURL 把连接地址、接口前缀和路径拼起来。地址末尾已经带了前缀时不再重复拼。
func joinURL(base, prefix, path string) string { return JoinURL(base, prefix, path) }

// JoinURL 供其他转发路径复用。
func JoinURL(base, prefix, path string) string {
	base = strings.TrimRight(base, "/")
	prefix = strings.Trim(prefix, "/")
	if prefix == "" {
		prefix = strings.Trim(store.DefaultPathPrefix, "/")
	}
	if strings.HasSuffix(base, "/"+prefix) {
		return base + path
	}
	return base + "/" + prefix + path
}

func applyHeaders(req *http.Request, in Input, plan Plan, stream bool) {
	req.Header.Set("Content-Type", "application/json")
	// 流式请求声明接受 SSE。有的厂商会按 Accept 决定返回格式，固定发 application/json 会让它们攒成整段 JSON。
	if stream {
		req.Header.Set("Accept", "text/event-stream")
		// 不接受压缩。压缩的 SSE 往往要凑够一块才能解压，会让流式变成最后一次性到达。
		req.Header.Set("Accept-Encoding", "identity")
	} else {
		req.Header.Set("Accept", "application/json")
	}
	req.Header.Set("X-Request-Id", in.RequestID)
	family := plan.Route.ProtocolFamily
	if plan.Mode == modeResponsesToChat {
		family = "openai"
	}
	if family == "anthropic" {
		req.Header.Set("x-api-key", plan.Route.UpstreamKey)
		ver := ""
		if in.Header != nil {
			ver = in.Header.Get("anthropic-version")
		}
		if ver == "" {
			ver = "2023-06-01"
		}
		req.Header.Set("anthropic-version", ver)
	} else if plan.Route.UpstreamKey != "" {
		req.Header.Set("Authorization", "Bearer "+plan.Route.UpstreamKey)
	}
	if in.ForwardMockHeaders && in.Header != nil {
		for k, vs := range in.Header {
			if strings.HasPrefix(k, "X-Mock-") {
				for _, v := range vs {
					req.Header.Add(k, v)
				}
			}
		}
	}
}

func upstreamRequestID(h http.Header) string {
	if v := h.Get("X-Request-Id"); v != "" {
		return v
	}
	return h.Get("Request-Id")
}

func fillClassify(out *Output, parent, total, up context.Context, written bool) {
	out.Written = written
	if parent.Err() != nil {
		out.ErrorCode = apierr.ClientDisconnected
		out.ClientDisconnected = true
		out.Retryable = false
		return
	}
	cause := context.Cause(up)
	if errors.Is(cause, errFirstByte) {
		out.ErrorCode = apierr.UpstreamTimeoutFirstByte
		out.Retryable = !written
		out.ErrorMessage = "upstream first-byte timeout"
		return
	}
	if errors.Is(cause, errIdle) {
		out.ErrorCode = apierr.UpstreamTimeoutIdle
		out.Retryable = false
		out.ErrorMessage = "upstream idle timeout"
		return
	}
	if total.Err() != nil {
		out.ErrorCode = apierr.UpstreamTimeoutTotal
		out.Retryable = false
		out.ErrorMessage = "upstream total timeout"
		return
	}
	out.ErrorCode = apierr.UpstreamError
	out.Retryable = !written
}

func readSnippet(r io.Reader) string {
	b, _ := io.ReadAll(io.LimitReader(r, 2048))
	return strings.TrimSpace(string(b))
}

func trimErr(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 300 {
		return s[:300]
	}
	return s
}
