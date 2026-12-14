package usage

import (
	"bytes"
	"encoding/json"
	"strings"
)

// Payload 是一次调用发给网关的请求正文和客户端收到的响应正文。
// 流式响应保存的是 SSE 原始帧，写入存储前由 ResponseText 拼回文本。
type Payload struct {
	Request             []byte
	Response            []byte
	ResponseContentType string
	RequestTruncated    bool
	ResponseTruncated   bool
}

// ResponseText 把响应正文转成可读文本。SSE 按事件提取增量文本后拼接，其他格式原样返回。
// 支持 OpenAI Chat Completions、Responses 和 Anthropic Messages 三种流式格式。
func ResponseText(contentType string, raw []byte) string {
	if !strings.Contains(contentType, "text/event-stream") {
		return string(raw)
	}
	var text strings.Builder
	for _, frame := range bytes.Split(raw, []byte("\n\n")) {
		for _, line := range bytes.Split(frame, []byte("\n")) {
			line = bytes.TrimSpace(line)
			if !bytes.HasPrefix(line, []byte("data:")) {
				continue
			}
			data := bytes.TrimSpace(line[len("data:"):])
			if len(data) == 0 || string(data) == "[DONE]" {
				continue
			}
			var event map[string]any
			if json.Unmarshal(data, &event) != nil {
				continue
			}
			if piece := streamText(event); piece != "" {
				text.WriteString(piece)
			}
		}
	}
	if text.Len() == 0 {
		return string(raw)
	}
	return text.String()
}

func streamText(event map[string]any) string {
	// Responses API：response.output_text.delta 的 delta 是字符串。
	if d, ok := event["delta"].(string); ok && event["type"] == "response.output_text.delta" {
		return d
	}
	delta, _ := event["delta"].(map[string]any)
	if t, ok := delta["text"].(string); ok {
		return t
	}
	choices, _ := event["choices"].([]any)
	if len(choices) == 0 {
		return ""
	}
	choice, _ := choices[0].(map[string]any)
	if d, ok := choice["delta"].(map[string]any); ok {
		if c, ok := d["content"].(string); ok {
			return c
		}
	}
	if m, ok := choice["message"].(map[string]any); ok {
		if c, ok := m["content"].(string); ok {
			return c
		}
	}
	if c, ok := choice["text"].(string); ok {
		return c
	}
	return ""
}
