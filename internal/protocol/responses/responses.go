// Package responses 实现 OpenAI Responses API 的请求解析与 SSE 观察。
// usage 取自 response.completed 事件里的 response.usage。
// 内容首 token 是第一个 response.output_text.delta。
package responses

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

type Observer struct {
	saw          bool
	sawReasoning bool
	finish       string
	in           *int64
	out          *int64
	total        *int64
	raw          []byte
}

func (o *Observer) SawContent() bool               { return o.saw }
func (o *Observer) SawReasoning() bool             { return o.sawReasoning }
func (o *Observer) FinishReason() string           { return o.finish }
func (o *Observer) Usage() (in, out, total *int64) { return o.in, o.out, o.total }
func (o *Observer) UsageRaw() []byte               { return o.raw }

type payload struct {
	Type     string `json:"type"`
	Response struct {
		Status string `json:"status"`
		Usage  *struct {
			InputTokens  *int64 `json:"input_tokens"`
			OutputTokens *int64 `json:"output_tokens"`
			TotalTokens  *int64 `json:"total_tokens"`
		} `json:"usage"`
	} `json:"response"`
}

func (o *Observer) Observe(ev sse.Event) {
	if ev.Data == "" {
		return
	}
	var p payload
	if json.Unmarshal([]byte(ev.Data), &p) != nil {
		return
	}
	typ := p.Type
	if typ == "" {
		typ = ev.Event
	}
	if typ == "response.output_text.delta" {
		o.saw = true
	}
	if typ == "response.reasoning_summary_text.delta" || typ == "response.reasoning_text.delta" {
		o.sawReasoning = true
	}
	if typ == "response.completed" || typ == "response.incomplete" {
		if p.Response.Usage != nil {
			o.in = p.Response.Usage.InputTokens
			o.out = p.Response.Usage.OutputTokens
			o.total = p.Response.Usage.TotalTokens
		}
		var envelope struct {
			Response struct {
				Usage json.RawMessage `json:"usage"`
			} `json:"response"`
		}
		if json.Unmarshal([]byte(ev.Data), &envelope) == nil {
			o.raw = usage.MergeRaw(o.raw, envelope.Response.Usage)
		}
		switch p.Response.Status {
		case "completed":
			o.finish = "stop"
		case "incomplete":
			o.finish = "length"
		case "failed":
			o.finish = "error"
		}
		if typ == "response.incomplete" && o.finish == "" {
			o.finish = "length"
		}
	}
}

func ExtractJSON(body []byte) (in, out, total *int64, finish string, saw bool) {
	var resp struct {
		Status string `json:"status"`
		Output []struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
		Usage *struct {
			InputTokens  *int64 `json:"input_tokens"`
			OutputTokens *int64 `json:"output_tokens"`
			TotalTokens  *int64 `json:"total_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(body, &resp) != nil {
		return nil, nil, nil, "", false
	}
	if resp.Usage != nil {
		in, out, total = resp.Usage.InputTokens, resp.Usage.OutputTokens, resp.Usage.TotalTokens
	}
	switch resp.Status {
	case "completed":
		finish = "stop"
	case "incomplete":
		finish = "length"
	case "failed":
		finish = "error"
	}
	for _, item := range resp.Output {
		for _, c := range item.Content {
			if c.Text != "" {
				saw = true
			}
		}
	}
	return in, out, total, finish, saw
}
