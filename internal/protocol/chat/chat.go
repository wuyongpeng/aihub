// Package chat 实现 OpenAI Chat Completions 的请求改写、SSE 观察和 usage 提取。
package chat

import (
	"encoding/json"
	"strings"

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

// PrepareUpstream 替换上游模型名。流式请求若客户端没有要求 usage，注入
// stream_options.include_usage=true，并返回 strip=true，转发时去掉这个额外 chunk。
func PrepareUpstream(body []byte, upstreamModel string) ([]byte, bool, error) {
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, false, err
	}
	m["model"] = upstreamModel
	stream, _ := m["stream"].(bool)
	if !stream {
		out, err := json.Marshal(m)
		return out, false, err
	}
	so, _ := m["stream_options"].(map[string]any)
	clientWants := false
	if so != nil {
		if b, ok := so["include_usage"].(bool); ok && b {
			clientWants = true
		}
	}
	if clientWants {
		out, err := json.Marshal(m)
		return out, false, err
	}
	if so == nil {
		so = map[string]any{}
	}
	so["include_usage"] = true
	m["stream_options"] = so
	out, err := json.Marshal(m)
	return out, true, err
}

// IsInjectedUsageOnly 判断这是不是只有 usage、没有内容的那个额外 chunk。
func IsInjectedUsageOnly(ev sse.Event) bool {
	if ev.Data == "" || ev.Data == "[DONE]" {
		return false
	}
	var chunk struct {
		Choices []json.RawMessage `json:"choices"`
		Usage   *json.RawMessage  `json:"usage"`
	}
	if json.Unmarshal([]byte(ev.Data), &chunk) != nil {
		return false
	}
	if chunk.Usage == nil || string(*chunk.Usage) == "null" {
		return false
	}
	return len(chunk.Choices) == 0
}

type Observer struct {
	saw bool
	// sawReasoning 表示收到了思考过程的增量（reasoning_content）。
	sawReasoning bool
	finish       string
	in           *int64
	out          *int64
	total        *int64
	raw          []byte
}

func (o *Observer) SawContent() bool { return o.saw }

func (o *Observer) SawReasoning() bool { return o.sawReasoning }

func (o *Observer) FinishReason() string { return o.finish }

func (o *Observer) Usage() (in, out, total *int64) { return o.in, o.out, o.total }

func (o *Observer) UsageRaw() []byte { return o.raw }

func (o *Observer) Observe(ev sse.Event) {
	if ev.Data == "" || ev.Data == "[DONE]" {
		return
	}
	var chunk struct {
		Choices []struct {
			Delta struct {
				Content          *string `json:"content"`
				ReasoningContent *string `json:"reasoning_content"`
			} `json:"delta"`
			FinishReason *string `json:"finish_reason"`
		} `json:"choices"`
		Usage *struct {
			PromptTokens     *int64 `json:"prompt_tokens"`
			CompletionTokens *int64 `json:"completion_tokens"`
			TotalTokens      *int64 `json:"total_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal([]byte(ev.Data), &chunk) != nil {
		return
	}
	for _, c := range chunk.Choices {
		// 只有 role、没有 content 的 chunk 不算内容首 token。空字符串也不算。
		if c.Delta.Content != nil && *c.Delta.Content != "" {
			o.saw = true
		}
		if c.Delta.ReasoningContent != nil && *c.Delta.ReasoningContent != "" {
			o.sawReasoning = true
		}
		if c.FinishReason != nil && *c.FinishReason != "" {
			o.finish = MapFinish(*c.FinishReason)
		}
	}
	if chunk.Usage != nil && (chunk.Usage.PromptTokens != nil || chunk.Usage.CompletionTokens != nil || chunk.Usage.TotalTokens != nil) {
		o.in = chunk.Usage.PromptTokens
		o.out = chunk.Usage.CompletionTokens
		o.total = chunk.Usage.TotalTokens
	}
	var envelope struct {
		Usage json.RawMessage `json:"usage"`
	}
	if json.Unmarshal([]byte(ev.Data), &envelope) == nil {
		o.raw = usage.MergeRaw(o.raw, envelope.Usage)
	}
}

func ExtractJSON(body []byte) (in, out, total *int64, finish string, saw bool) {
	var resp struct {
		Choices []struct {
			Message struct {
				Content any `json:"content"`
			} `json:"message"`
			FinishReason *string `json:"finish_reason"`
		} `json:"choices"`
		Usage *struct {
			PromptTokens     *int64 `json:"prompt_tokens"`
			CompletionTokens *int64 `json:"completion_tokens"`
			TotalTokens      *int64 `json:"total_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(body, &resp) != nil {
		return nil, nil, nil, "", false
	}
	if resp.Usage != nil {
		in = resp.Usage.PromptTokens
		out = resp.Usage.CompletionTokens
		total = resp.Usage.TotalTokens
	}
	if len(resp.Choices) > 0 {
		if resp.Choices[0].FinishReason != nil {
			finish = MapFinish(*resp.Choices[0].FinishReason)
		}
		switch c := resp.Choices[0].Message.Content.(type) {
		case string:
			saw = strings.TrimSpace(c) != ""
		case []any:
			saw = len(c) > 0
		}
	}
	return in, out, total, finish, saw
}

func MapFinish(s string) string {
	switch s {
	case "stop":
		return "stop"
	case "length":
		return "length"
	case "tool_calls", "function_call":
		return "tool_use"
	case "content_filter":
		return "content_filter"
	default:
		if s == "" {
			return ""
		}
		return "unknown"
	}
}
