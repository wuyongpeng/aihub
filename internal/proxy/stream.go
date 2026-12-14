package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"

	"aihub/internal/apierr"
	"aihub/internal/protocol/chat"
	"aihub/internal/protocol/convert"
	"aihub/internal/protocol/messages"
	"aihub/internal/protocol/responses"
	"aihub/internal/sse"
	"aihub/internal/usage"
)

// firstByteWatch 保证「已经读到首字节」和「首包定时器触发」不会互相覆盖。
// 定时器若先赢，这次尝试按首包超时处理，读到的迟到字节也不写给客户端，以便还能切换上游。
type firstByteWatch struct {
	mu       sync.Mutex
	received bool
	fired    bool
}

func (w *firstByteWatch) fire() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.received {
		return false
	}
	w.fired = true
	return true
}

func (w *firstByteWatch) mark() (late bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.received = true
	return w.fired
}

type streamObserver interface {
	Observe(ev sse.Event)
	SawContent() bool
	SawReasoning() bool
	FinishReason() string
	Usage() (in, out, total *int64)
}

func newObserver(protocol, mode string) streamObserver {
	if mode == modeResponsesToChat || protocol == "chat" {
		return &chat.Observer{}
	}
	if protocol == "responses" {
		return &responses.Observer{}
	}
	return &messages.Observer{}
}

type chunk struct {
	b   []byte
	err error
}

func (p *Proxy) pipeStream(
	in Input,
	plan Plan,
	resp *http.Response,
	out *Output,
	strip bool,
	watch *firstByteWatch,
	fbTimer *time.Timer,
	parent, total, up context.Context,
	upCancel context.CancelCauseFunc,
	upstreamStarted time.Time,
) Output {
	ch := make(chan chunk, 8)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(ch)
		buf := make([]byte, 32*1024)
		for {
			n, err := resp.Body.Read(buf)
			if n > 0 {
				b := make([]byte, n)
				copy(b, buf[:n])
				select {
				case ch <- chunk{b: b}:
				case <-up.Done():
					return
				}
			}
			if err != nil {
				select {
				case ch <- chunk{err: err}:
				case <-up.Done():
				}
				return
			}
		}
	}()
	defer func() {
		upCancel(nil)
		wg.Wait()
	}()

	obs := newObserver(in.Protocol, plan.Mode)
	parser := &sse.Parser{}
	// 客户端要的是流，但上游可能返回 200 加 JSON 错误体。先攒够能判断的头部字节再决定，
	// 非 SSE 的正文不能按 text/event-stream 转给客户端，要当作上游错误处理，这样还能切换上游。
	var head []byte
	sseChecked := false
	var (
		gotFirst  bool
		lastChunk time.Time
		gaps      []time.Duration
		idleC     <-chan time.Time
		kaC       <-chan time.Time
	)
	idleTimer := time.NewTimer(time.Hour)
	if !idleTimer.Stop() {
		select {
		case <-idleTimer.C:
		default:
		}
	}
	kaTimer := time.NewTimer(time.Hour)
	if !kaTimer.Stop() {
		select {
		case <-kaTimer.C:
		default:
		}
	}
	defer idleTimer.Stop()
	defer kaTimer.Stop()

	idleTimeout := plan.Route.IdleTimeout
	if idleTimeout <= 0 {
		idleTimeout = 60 * time.Second
	}
	armIdle := func() {
		if !idleTimer.Stop() {
			select {
			case <-idleTimer.C:
			default:
			}
		}
		idleTimer.Reset(idleTimeout)
		idleC = idleTimer.C
		if !kaTimer.Stop() {
			select {
			case <-kaTimer.C:
			default:
			}
		}
		kaTimer.Reset(in.Keepalive)
		kaC = kaTimer.C
	}

	writeRaw := func(b []byte) error {
		if len(b) == 0 {
			return nil
		}
		if err := writeToClient(in.Response, in.RequestID, b, out, in.Started, true); err != nil {
			return err
		}
		return nil
	}

	for {
		select {
		case <-parent.Done():
			out.Written = out.Written
			fillClassify(out, parent, total, up, out.Written)
			return *out
		case <-total.Done():
			if parent.Err() == nil {
				upCancel(context.DeadlineExceeded)
			}
			fillClassify(out, parent, total, up, out.Written)
			return *out
		case <-idleC:
			upCancel(errIdle)
			fillClassify(out, parent, total, up, out.Written)
			applyObserver(out, obs)
			return *out
		case <-kaC:
			// 注释行保活。还没向客户端写过正文时不发，否则会堵死故障切换。
			if out.Written {
				if err := writeRaw([]byte(": keepalive\n\n")); err != nil {
					out.ClientDisconnected = true
					out.ErrorCode = apierr.ClientDisconnected
					applyObserver(out, obs)
					return *out
				}
			}
			kaTimer.Reset(in.Keepalive)
		case piece, ok := <-ch:
			if !ok {
				fillClassify(out, parent, total, up, out.Written)
				applyObserver(out, obs)
				return *out
			}
			if piece.err != nil {
				if errors.Is(piece.err, io.EOF) {
					p.finishEOF(in, plan, parser, obs, strip, writeRaw, out, upstreamStarted)
					if out.ErrorCode == "" {
						out.HTTPStatus = http.StatusOK
					}
					summarizeGaps(out, gaps)
					applyObserver(out, obs)
					return *out
				}
				fillClassify(out, parent, total, up, out.Written)
				if out.ErrorCode == apierr.UpstreamError {
					out.ErrorMessage = trimErr(piece.err.Error())
					out.Retryable = !out.Written
				}
				summarizeGaps(out, gaps)
				applyObserver(out, obs)
				return *out
			}

			now := time.Now()
			if !gotFirst {
				late := watch.mark()
				fbTimer.Stop()
				if late {
					out.ErrorCode = apierr.UpstreamTimeoutFirstByte
					out.ErrorMessage = "upstream first-byte timeout"
					out.Retryable = !out.Written
					return *out
				}
				gotFirst = true
				out.HasUpstreamTTFT = true
				out.UpstreamTTFT = now.Sub(upstreamStarted)
				if in.OnFirstByteArrived != nil {
					in.OnFirstByteArrived()
				}
				armIdle()
			} else {
				gaps = append(gaps, now.Sub(lastChunk))
				if !idleTimer.Stop() {
					select {
					case <-idleTimer.C:
					default:
					}
				}
				idleTimer.Reset(idleTimeout)
			}
			lastChunk = now
			body := piece.b
			if !sseChecked {
				head = append(head, piece.b...)
				switch sseHead(head) {
				case sseHeadPending:
					continue
				case sseHeadOther:
					out.ErrorCode = apierr.UpstreamError
					out.Retryable = true
					out.ErrorMessage = "upstream returned a non-SSE body: " + trimErr(string(head))
					return *out
				}
				sseChecked = true
				body = head
			}

			if plan.Mode == modeResponsesToChat {
				events := parser.Feed(body)
				for _, ev := range events {
					if err := p.emitConverted(in, ev, obs, writeRaw, out, now, upstreamStarted); err != nil {
						out.ClientDisconnected = true
						out.ErrorCode = apierr.ClientDisconnected
						applyObserver(out, obs)
						summarizeGaps(out, gaps)
						return *out
					}
				}
				continue
			}

			if strip {
				events := parser.Feed(body)
				for _, ev := range events {
					note(obs, ev, now, upstreamStarted, out)
					if chat.IsInjectedUsageOnly(ev) {
						continue
					}
					if err := writeRaw(ev.Raw); err != nil {
						out.ClientDisconnected = true
						out.ErrorCode = apierr.ClientDisconnected
						applyObserver(out, obs)
						summarizeGaps(out, gaps)
						return *out
					}
				}
				continue
			}

			if err := writeRaw(body); err != nil {
				out.ClientDisconnected = true
				out.ErrorCode = apierr.ClientDisconnected
				applyObserver(out, obs)
				summarizeGaps(out, gaps)
				return *out
			}
			for _, ev := range parser.Feed(body) {
				note(obs, ev, now, upstreamStarted, out)
			}
		}
	}
}

func (p *Proxy) finishEOF(in Input, plan Plan, parser *sse.Parser, obs streamObserver, strip bool, writeRaw func([]byte) error, out *Output, upstreamStarted time.Time) {
	if plan.Mode == modeResponsesToChat {
		for _, ev := range parser.Finish() {
			_ = p.emitConverted(in, ev, obs, writeRaw, out, time.Now(), upstreamStarted)
		}
		_ = p.writeResponsesCompleted(in, obs, writeRaw, out)
		return
	}
	if !strip {
		for _, ev := range parser.Finish() {
			note(obs, ev, time.Now(), upstreamStarted, out)
		}
		return
	}
	pending := append([]byte(nil), parser.Pending()...)
	evs := parser.Finish()
	forward := false
	now := time.Now()
	for _, ev := range evs {
		note(obs, ev, now, upstreamStarted, out)
		if ev.Data == "[DONE]" || (ev.Data != "" && !chat.IsInjectedUsageOnly(ev)) {
			forward = true
		}
	}
	if forward && len(pending) > 0 {
		_ = writeRaw(pending)
	}
}

func (p *Proxy) emitConverted(in Input, ev sse.Event, obs streamObserver, writeRaw func([]byte) error, out *Output, now, upstreamStarted time.Time) error {
	note(obs, ev, now, upstreamStarted, out)
	if ev.Data == "" || ev.Data == "[DONE]" || chat.IsInjectedUsageOnly(ev) {
		return nil
	}
	text := deltaText(ev.Data)
	if text == "" {
		return nil
	}
	payload, _ := json.Marshal(map[string]any{
		"type":  "response.output_text.delta",
		"delta": text,
	})
	var buf []byte
	buf = append(buf, "event: response.output_text.delta\ndata: "...)
	buf = append(buf, payload...)
	buf = append(buf, "\n\n"...)
	return writeRaw(buf)
}

func (p *Proxy) writeResponsesCompleted(in Input, obs streamObserver, writeRaw func([]byte) error, out *Output) error {
	inTok, outTok, total := obs.Usage()
	usageObj := map[string]any{}
	if inTok != nil {
		usageObj["input_tokens"] = *inTok
	}
	if outTok != nil {
		usageObj["output_tokens"] = *outTok
	}
	if total != nil {
		usageObj["total_tokens"] = *total
	} else if inTok != nil && outTok != nil {
		usageObj["total_tokens"] = *inTok + *outTok
	}
	status := "completed"
	if obs.FinishReason() == "length" {
		status = "incomplete"
	}
	payload, _ := json.Marshal(map[string]any{
		"type": "response.completed",
		"response": map[string]any{
			"id":     "resp_" + in.RequestID,
			"object": "response",
			"status": status,
			"model":  in.ModelAlias,
			"usage":  usageObj,
		},
	})
	var buf []byte
	buf = append(buf, "event: response.completed\ndata: "...)
	buf = append(buf, payload...)
	buf = append(buf, "\n\n"...)
	return writeRaw(buf)
}

func deltaText(data string) string {
	var chunk struct {
		Choices []struct {
			Delta struct {
				Content *string `json:"content"`
			} `json:"delta"`
		} `json:"choices"`
	}
	if json.Unmarshal([]byte(data), &chunk) != nil {
		return ""
	}
	var b []byte
	for _, c := range chunk.Choices {
		if c.Delta.Content != nil && *c.Delta.Content != "" {
			b = append(b, *c.Delta.Content...)
		}
	}
	return string(b)
}

func note(obs streamObserver, ev sse.Event, now, upstreamStarted time.Time, out *Output) {
	before, beforeReasoning := obs.SawContent(), obs.SawReasoning()
	obs.Observe(ev)
	if !before && obs.SawContent() && !out.HasFirstContent {
		out.HasFirstContent = true
		out.FirstContent = now.Sub(upstreamStarted)
	}
	if !beforeReasoning && obs.SawReasoning() && !out.HasReasoningFirst {
		out.HasReasoningFirst = true
		out.ReasoningFirst = now.Sub(upstreamStarted)
	}
}

func applyObserver(out *Output, obs streamObserver) {
	in, o, total := obs.Usage()
	out.InputTokens = in
	out.OutputTokens = o
	out.TotalTokens = total
	if raw, ok := obs.(interface{ UsageRaw() []byte }); ok {
		out.UsageRaw = raw.UsageRaw()
	}
	if out.FinishReason == "" {
		out.FinishReason = obs.FinishReason()
	}
	if out.ClientDisconnected && out.FinishReason == "" {
		out.FinishReason = "cancelled"
	}
}

func summarizeGaps(out *Output, gaps []time.Duration) {
	if len(gaps) == 0 {
		return
	}
	var sum time.Duration
	var max time.Duration
	for _, g := range gaps {
		sum += g
		if g > max {
			max = g
		}
	}
	out.ChunkGapAvg = sum / time.Duration(len(gaps))
	out.ChunkGapMax = max
	limit := len(gaps)
	if limit > 200 {
		limit = 200
	}
	out.ChunkGapsMs = make([]int64, 0, limit)
	for _, g := range gaps[:limit] {
		out.ChunkGapsMs = append(out.ChunkGapsMs, g.Milliseconds())
	}
}

func writeToClient(w http.ResponseWriter, reqID string, b []byte, out *Output, started time.Time, stream bool) error {
	if !out.Written {
		if stream {
			h := w.Header()
			h.Set("Content-Type", "text/event-stream")
			h.Set("Cache-Control", "no-cache")
			h.Set("X-Accel-Buffering", "no")
		}
		w.Header().Set("X-Request-Id", reqID)
		w.WriteHeader(http.StatusOK)
		out.HTTPStatus = http.StatusOK
	}
	n, err := w.Write(b)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	if n > 0 && !out.HasGatewayTTFT {
		out.HasGatewayTTFT = true
		out.GatewayTTFT = time.Since(started)
	}
	if n > 0 {
		out.Written = true
	}
	return err
}

func (p *Proxy) readBuffered(
	in Input,
	plan Plan,
	resp *http.Response,
	out *Output,
	watch *firstByteWatch,
	fbTimer *time.Timer,
	parent, total, up context.Context,
	upCancel context.CancelCauseFunc,
	upstreamStarted time.Time,
) Output {
	// 非流式也走同一套超时：首包、包间空闲、总时长。全部读完才写给客户端，因此失败仍可切换。
	ch := make(chan chunk, 8)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(ch)
		buf := make([]byte, 32*1024)
		for {
			n, err := resp.Body.Read(buf)
			if n > 0 {
				b := make([]byte, n)
				copy(b, buf[:n])
				select {
				case ch <- chunk{b: b}:
				case <-up.Done():
					return
				}
			}
			if err != nil {
				select {
				case ch <- chunk{err: err}:
				case <-up.Done():
				}
				return
			}
		}
	}()
	defer func() {
		upCancel(nil)
		wg.Wait()
	}()

	idleTimeout := plan.Route.IdleTimeout
	if idleTimeout <= 0 {
		idleTimeout = 60 * time.Second
	}
	var body []byte
	var gotFirst bool
	var last time.Time
	var gaps []time.Duration
	var idleC <-chan time.Time
	idleTimer := time.NewTimer(time.Hour)
	if !idleTimer.Stop() {
		select {
		case <-idleTimer.C:
		default:
		}
	}
	defer idleTimer.Stop()

	for {
		select {
		case <-parent.Done():
			fillClassify(out, parent, total, up, false)
			return *out
		case <-total.Done():
			fillClassify(out, parent, total, up, false)
			return *out
		case <-idleC:
			upCancel(errIdle)
			fillClassify(out, parent, total, up, false)
			return *out
		case piece, ok := <-ch:
			if !ok {
				fillClassify(out, parent, total, up, false)
				return *out
			}
			if piece.err != nil {
				if errors.Is(piece.err, io.EOF) {
					return p.writeFull(in, plan, resp, out, body, gaps, upstreamStarted)
				}
				fillClassify(out, parent, total, up, false)
				if out.ErrorCode == apierr.UpstreamError {
					out.ErrorMessage = trimErr(piece.err.Error())
					out.Retryable = true
				}
				return *out
			}
			now := time.Now()
			if !gotFirst {
				late := watch.mark()
				fbTimer.Stop()
				if late {
					out.ErrorCode = apierr.UpstreamTimeoutFirstByte
					out.ErrorMessage = "upstream first-byte timeout"
					out.Retryable = true
					return *out
				}
				gotFirst = true
				out.HasUpstreamTTFT = true
				out.UpstreamTTFT = now.Sub(upstreamStarted)
				if in.OnFirstByteArrived != nil {
					in.OnFirstByteArrived()
				}
				idleTimer.Reset(idleTimeout)
				idleC = idleTimer.C
			} else {
				gaps = append(gaps, now.Sub(last))
				if !idleTimer.Stop() {
					select {
					case <-idleTimer.C:
					default:
					}
				}
				idleTimer.Reset(idleTimeout)
			}
			last = now
			body = append(body, piece.b...)
			if len(body) > 32<<20 {
				out.ErrorCode = apierr.UpstreamError
				out.ErrorMessage = "upstream response too large"
				out.Retryable = false
				return *out
			}
		}
	}
}

func (p *Proxy) writeFull(in Input, plan Plan, resp *http.Response, out *Output, body []byte, gaps []time.Duration, upstreamStarted time.Time) Output {
	var payload []byte
	var inTok, outTok, total *int64
	var finish string
	var saw bool
	if plan.Mode == modeResponsesToChat {
		converted, err := convert.ChatJSONToResponses(body, in.ModelAlias, "resp_"+in.RequestID)
		if err != nil {
			out.ErrorCode = apierr.UpstreamError
			out.ErrorMessage = err.Error()
			out.Retryable = false
			return *out
		}
		payload = converted
		inTok, outTok, total, finish, saw = chat.ExtractJSON(body)
	} else {
		payload = body
		switch in.Protocol {
		case "chat":
			inTok, outTok, total, finish, saw = chat.ExtractJSON(body)
		case "responses":
			inTok, outTok, total, finish, saw = responses.ExtractJSON(body)
		case "messages":
			inTok, outTok, total, finish, saw = messages.ExtractJSON(body)
		}
	}
	ct := resp.Header.Get("Content-Type")
	if ct == "" || plan.Mode == modeResponsesToChat {
		ct = "application/json"
	}
	in.Response.Header().Set("Content-Type", ct)
	if err := writeToClient(in.Response, in.RequestID, payload, out, in.Started, false); err != nil {
		out.ClientDisconnected = true
		out.ErrorCode = apierr.ClientDisconnected
		return *out
	}
	out.InputTokens = inTok
	out.OutputTokens = outTok
	out.TotalTokens = total
	out.UsageRaw = usage.ObjectUsage(body)
	out.FinishReason = finish
	if saw {
		out.HasFirstContent = true
		out.FirstContent = time.Since(upstreamStarted)
	}
	out.HTTPStatus = http.StatusOK
	summarizeGaps(out, gaps)
	return *out
}

type sseHeadKind int

const (
	sseHeadPending sseHeadKind = iota
	sseHeadStream
	sseHeadOther
)

var ssePrefixes = []string{"data:", "event:", "id:", "retry:", ":"}

// sseHead 根据正文开头判断是不是 SSE。按 TCP 分片看不够，要等到能区分为止。
func sseHead(b []byte) sseHeadKind {
	b = bytes.TrimLeft(b, " \t\r\n")
	if len(b) == 0 {
		return sseHeadPending
	}
	matched := false
	for _, prefix := range ssePrefixes {
		if bytes.HasPrefix(b, []byte(prefix)) {
			return sseHeadStream
		}
		if bytes.HasPrefix([]byte(prefix), b) {
			matched = true
		}
	}
	if matched {
		return sseHeadPending
	}
	return sseHeadOther
}
