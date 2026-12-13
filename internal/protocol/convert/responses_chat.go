// Package convert 实现阶段二的纯文本协议转换。
// 目前只做 Responses 请求 → Chat Completions 上游 → Responses 响应。
// 带 tools 或非文本内容时返回 ErrUnsupported，由网关映射为 protocol_conversion_unsupported。
package convert

import (
	"encoding/json"
	"errors"
	"fmt"
)

var ErrUnsupported = errors.New("protocol_conversion_unsupported")

type Messages struct {
	Messages []map[string]string
	Stream   bool
}

// ResponsesToChat 把 Responses 请求改写成 Chat Completions 请求。
func ResponsesToChat(body []byte, upstreamModel string) ([]byte, error) {
	var req map[string]any
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, err
	}
	if _, ok := req["tools"]; ok {
		return nil, ErrUnsupported
	}
	if _, ok := req["tool_choice"]; ok {
		return nil, ErrUnsupported
	}
	msgs, err := messagesFromResponses(req)
	if err != nil {
		return nil, err
	}
	stream, _ := req["stream"].(bool)
	out := map[string]any{
		"model":    upstreamModel,
		"messages": msgs,
		"stream":   stream,
	}
	if v, ok := req["temperature"]; ok {
		out["temperature"] = v
	}
	if v, ok := req["max_output_tokens"]; ok {
		out["max_tokens"] = v
	} else if v, ok := req["max_tokens"]; ok {
		out["max_tokens"] = v
	}
	if stream {
		// 转换路径始终向 chat 上游要 usage，客户端看到的是 Responses 事件，不需要剥离。
		out["stream_options"] = map[string]any{"include_usage": true}
	}
	return json.Marshal(out)
}

func messagesFromResponses(req map[string]any) ([]map[string]string, error) {
	var msgs []map[string]string
	if ins, ok := req["instructions"].(string); ok && ins != "" {
		msgs = append(msgs, map[string]string{"role": "system", "content": ins})
	}
	input, ok := req["input"]
	if !ok {
		return nil, fmt.Errorf("responses input is required")
	}
	switch v := input.(type) {
	case string:
		msgs = append(msgs, map[string]string{"role": "user", "content": v})
	case []any:
		for _, item := range v {
			m, err := oneItem(item)
			if err != nil {
				return nil, err
			}
			msgs = append(msgs, m)
		}
	default:
		return nil, ErrUnsupported
	}
	if len(msgs) == 0 {
		return nil, fmt.Errorf("responses input is empty")
	}
	return msgs, nil
}

func oneItem(item any) (map[string]string, error) {
	switch v := item.(type) {
	case string:
		return map[string]string{"role": "user", "content": v}, nil
	case map[string]any:
		role, _ := v["role"].(string)
		if role == "" {
			role = "user"
		}
		switch c := v["content"].(type) {
		case string:
			return map[string]string{"role": role, "content": c}, nil
		case []any:
			text, err := textParts(c)
			if err != nil {
				return nil, err
			}
			return map[string]string{"role": role, "content": text}, nil
		case nil:
			return nil, ErrUnsupported
		default:
			return nil, ErrUnsupported
		}
	default:
		return nil, ErrUnsupported
	}
}

func textParts(parts []any) (string, error) {
	var b string
	for _, p := range parts {
		m, ok := p.(map[string]any)
		if !ok {
			return "", ErrUnsupported
		}
		typ, _ := m["type"].(string)
		switch typ {
		case "", "text", "input_text", "output_text":
			t, _ := m["text"].(string)
			b += t
		default:
			return "", ErrUnsupported
		}
	}
	return b, nil
}

// ChatJSONToResponses 把非流式 chat JSON 转成 Responses JSON。
func ChatJSONToResponses(body []byte, alias, id string) ([]byte, error) {
	var resp struct {
		Choices []struct {
			Message struct {
				Content any `json:"content"`
			} `json:"message"`
			FinishReason *string `json:"finish_reason"`
		} `json:"choices"`
		Usage *struct {
			PromptTokens     int64 `json:"prompt_tokens"`
			CompletionTokens int64 `json:"completion_tokens"`
			TotalTokens      int64 `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, err
	}
	text := ""
	status := "completed"
	if len(resp.Choices) > 0 {
		switch c := resp.Choices[0].Message.Content.(type) {
		case string:
			text = c
		default:
			if c != nil {
				return nil, ErrUnsupported
			}
		}
		if resp.Choices[0].FinishReason != nil && *resp.Choices[0].FinishReason == "length" {
			status = "incomplete"
		}
	}
	out := map[string]any{
		"id":     id,
		"object": "response",
		"status": status,
		"model":  alias,
		"output": []any{
			map[string]any{
				"id":     "msg_" + id,
				"type":   "message",
				"role":   "assistant",
				"status": "completed",
				"content": []any{
					map[string]any{"type": "output_text", "text": text},
				},
			},
		},
	}
	if resp.Usage != nil {
		out["usage"] = map[string]any{
			"input_tokens":  resp.Usage.PromptTokens,
			"output_tokens": resp.Usage.CompletionTokens,
			"total_tokens":  resp.Usage.TotalTokens,
		}
	}
	return json.Marshal(out)
}
