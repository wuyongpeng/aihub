// Package messages 实现 Anthropic Messages API 的请求解析与 SSE 观察。
// input_tokens 来自 message_start.message.usage，output_tokens 来自 message_delta.usage（累计值，后来的覆盖先前的）。
// 内容首 token 是第一个 content_block_delta 且 delta.type == text_delta 的事件。
package messages

import (
	"encoding/json"

	"aihub/internal/sse"
	"aihub/internal/usage"
)

type Request struct {
	Model  string
	Stream bool
}

func Parse(body []byte) (Request, error) {
	var raw struct {
		Model  string `json:"model"`
		Stream bool   `json:"stream"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return Request{}, err
	}
	return Request{Model: raw.Model, Stream: raw.Stream}, nil
}

func PrepareUpstream(body []byte, upstreamModel string) ([]byte, error) {
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, err
	}
	m["model"] = upstreamModel
	return json.Marshal(m)
}

type tokenUsage struct {
	InputTokens  *int64 `json:"input_tokens"`
	OutputTokens *int64 `json:"output_tokens"`
}

type Observer struct {
	saw          bool
	sawReasoning bool
	finish       string
	in           *int64
	out          *int64
	raw          []byte
}

func (o *Observer) SawContent() bool     { return o.saw }
func (o *Observer) SawReasoning() bool   { return o.sawReasoning }
func (o *Observer) FinishReason() string { return o.finish }
func (o *Observer) UsageRaw() []byte     { return o.raw }

func (o *Observer) Usage() (in, out, total *int64) {
	if o.in == nil && o.out == nil {
		return nil, nil, nil
	}
	in, out = o.in, o.out
	if o.in != nil && o.out != nil {
		v := *o.in + *o.out
		total = &v
	}
	return in, out, total
}

func (o *Observer) Observe(ev sse.Event) {
	if ev.Data == "" {
		return
	}
	var p struct {
		Type  string `json:"type"`
		Delta struct {
			Type       string  `json:"type"`
			Text       string  `json:"text"`
			StopReason *string `json:"stop_reason"`
		} `json:"delta"`
		Message struct {
			Usage *tokenUsage `json:"usage"`
		} `json:"message"`
		Usage *tokenUsage `json:"usage"`
	}
	if json.Unmarshal([]byte(ev.Data), &p) != nil {
		return
	}
	var envelope struct {
		Message struct {
			Usage json.RawMessage `json:"usage"`
		} `json:"message"`
		Usage json.RawMessage `json:"usage"`
	}
	if json.Unmarshal([]byte(ev.Data), &envelope) == nil {
		o.raw = usage.MergeRaw(o.raw, envelope.Message.Usage)
		o.raw = usage.MergeRaw(o.raw, envelope.Usage)
	}
	typ := p.Type
	if typ == "" {
		typ = ev.Event
	}
	switch typ {
	case "message_start":
		if p.Message.Usage != nil {
			if p.Message.Usage.InputTokens != nil {
				o.in = p.Message.Usage.InputTokens
			}
			// message_start 里的 output_tokens 通常是初始值，后面的 message_delta 会覆盖。
			if o.out == nil && p.Message.Usage.OutputTokens != nil {
				o.out = p.Message.Usage.OutputTokens
			}
		}
	case "message_delta":
		if p.Usage != nil && p.Usage.OutputTokens != nil {
			o.out = p.Usage.OutputTokens
		}
		if p.Delta.StopReason != nil && *p.Delta.StopReason != "" {
			o.finish = MapStop(*p.Delta.StopReason)
		}
	case "content_block_delta":
		if p.Delta.Type == "text_delta" {
			if p.Delta.Type == "thinking_delta" {
				o.sawReasoning = true
			}
			o.saw = true
		}
	}
}

func ExtractJSON(body []byte) (in, out, total *int64, finish string, saw bool) {
	var resp struct {
		StopReason string `json:"stop_reason"`
		Content    []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Usage *tokenUsage `json:"usage"`
	}
	if json.Unmarshal(body, &resp) != nil {
		return nil, nil, nil, "", false
	}
	if resp.Usage != nil {
		in = resp.Usage.InputTokens
		out = resp.Usage.OutputTokens
		if in != nil && out != nil {
			v := *in + *out
			total = &v
		}
	}
	finish = MapStop(resp.StopReason)
	for _, c := range resp.Content {
		if c.Type == "text" && c.Text != "" {
			saw = true
		}
	}
	return in, out, total, finish, saw
}

func MapStop(s string) string {
	switch s {
	case "end_turn", "stop_sequence":
		return "stop"
	case "max_tokens":
		return "length"
	case "tool_use":
		return "tool_use"
	case "":
		return ""
	default:
		return "unknown"
	}
}
