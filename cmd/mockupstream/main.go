// Command mockupstream 同时模拟 OpenAI Chat、OpenAI Responses 和 Anthropic Messages。
// 用请求头控制延迟、拆包和故障，方便演示和手工验证。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"math/rand"
	"net/http"
	"strconv"
	"time"
)

func main() {
	addr := flag.String("addr", ":9090", "listen address")
	flag.Parse()
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) { serve(w, r, "chat") })
	mux.HandleFunc("/v1/responses", func(w http.ResponseWriter, r *http.Request) { serve(w, r, "responses") })
	mux.HandleFunc("/v1/messages", func(w http.ResponseWriter, r *http.Request) { serve(w, r, "messages") })
	mux.HandleFunc("/v1/models", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"object":"list","data":[
			{"id":"gpt-4o-mini","object":"model","owned_by":"openai"},
			{"id":"gpt-4o","object":"model","owned_by":"openai"},
			{"id":"gpt-3.5-turbo","object":"model","owned_by":"openai"},
			{"id":"fail-500","object":"model","owned_by":"openai"},
			{"id":"claude-3-5-sonnet","object":"model","owned_by":"anthropic"},
			{"id":"deepseek/deepseek-chat-v3.1","object":"model","owned_by":"deepseek","pricing":{"prompt":"0.00000027","completion":"0.0000011"}},
			{"id":"deepseek/deepseek-v3.1","object":"model","owned_by":"deepseek"}
		]}`))
	})
	fmt.Println("mock upstream listening on", *addr)
	if err := http.ListenAndServe(*addr, mux); err != nil {
		panic(err)
	}
}

type spec struct {
	model   string
	stream  bool
	first   time.Duration
	gap     time.Duration
	tokens  int
	split   int
	random  bool
	errKind string
	prompt  int
}

func serve(w http.ResponseWriter, r *http.Request, kind string) {
	defer r.Body.Close()
	var raw map[string]any
	_ = json.NewDecoder(r.Body).Decode(&raw)
	model, _ := raw["model"].(string)
	stream, _ := raw["stream"].(bool)
	sp := spec{
		model:  model,
		stream: stream,
		tokens: 12,
		prompt: 8 + len(mustJSON(raw))/8,
	}
	if v := r.Header.Get("X-Mock-First-Delay"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			sp.first = time.Duration(n) * time.Millisecond
		}
	}
	if v := r.Header.Get("X-Mock-Chunk-Delay"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			sp.gap = time.Duration(n) * time.Millisecond
		}
	}
	if v := r.Header.Get("X-Mock-Tokens"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			sp.tokens = n
		}
	}
	if v := r.Header.Get("X-Mock-Split"); v != "" {
		if v == "random" {
			sp.random = true
			sp.split = 1
		} else if n, err := strconv.Atoi(v); err == nil && n > 0 {
			sp.split = n
		}
	}
	sp.errKind = r.Header.Get("X-Mock-Error")
	switch model {
	case "fail-500":
		sp.errKind = "500"
	case "slow-first":
		if sp.first == 0 {
			sp.first = 8 * time.Second
		}
	case "slow-idle":
		if sp.gap == 0 {
			sp.gap = 30 * time.Second
		}
	case "disconnect":
		sp.errKind = "disconnect"
	}
	if sp.first > 0 {
		time.Sleep(sp.first)
	}
	if sp.errKind == "500" {
		http.Error(w, `{"error":{"message":"mock 500"}}`, http.StatusInternalServerError)
		return
	}
	text := mockText(sp.tokens)
	if !sp.stream {
		writeJSON(w, kind, model, text, sp.prompt, sp.tokens)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Request-Id", "mock-"+kind)
	flusher, _ := w.(http.Flusher)
	var buf []byte
	flush := func(b []byte) {
		buf = append(buf, b...)
		writeSplit(w, flusher, buf, sp)
		buf = buf[:0]
	}
	switch kind {
	case "chat":
		flush([]byte("data: {\"id\":\"chatcmpl-mock\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\"},\"finish_reason\":null}]}\n\n"))
		for _, piece := range splitRunes(text, 1) {
			if sp.gap > 0 {
				time.Sleep(sp.gap)
			}
			payload, _ := json.Marshal(map[string]any{
				"id": "chatcmpl-mock", "object": "chat.completion.chunk",
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": piece}, "finish_reason": nil}},
			})
			flush(append(append([]byte("data: "), payload...), '\n', '\n'))
			if sp.errKind == "disconnect" {
				dropConn(w)
				return
			}
		}
		flush([]byte("data: {\"id\":\"chatcmpl-mock\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n"))
		usage, _ := json.Marshal(map[string]any{
			"id": "chatcmpl-mock", "object": "chat.completion.chunk", "choices": []any{},
			"usage": map[string]any{"prompt_tokens": sp.prompt, "completion_tokens": sp.tokens, "total_tokens": sp.prompt + sp.tokens},
		})
		flush(append(append([]byte("data: "), usage...), '\n', '\n'))
		flush([]byte("data: [DONE]\n\n"))
	case "responses":
		flush([]byte("event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_mock\",\"status\":\"in_progress\"}}\n\n"))
		for _, piece := range splitRunes(text, 1) {
			if sp.gap > 0 {
				time.Sleep(sp.gap)
			}
			payload, _ := json.Marshal(map[string]any{"type": "response.output_text.delta", "delta": piece})
			flush(append(append([]byte("event: response.output_text.delta\ndata: "), payload...), '\n', '\n'))
			if sp.errKind == "disconnect" {
				dropConn(w)
				return
			}
		}
		done, _ := json.Marshal(map[string]any{
			"type": "response.completed",
			"response": map[string]any{
				"id": "resp_mock", "object": "response", "status": "completed", "model": model,
				"usage": map[string]any{"input_tokens": sp.prompt, "output_tokens": sp.tokens, "total_tokens": sp.prompt + sp.tokens},
			},
		})
		flush(append(append([]byte("event: response.completed\ndata: "), done...), '\n', '\n'))
	default:
		start, _ := json.Marshal(map[string]any{
			"type": "message_start",
			"message": map[string]any{
				"id": "msg_mock", "type": "message", "role": "assistant", "model": model, "content": []any{},
				"usage": map[string]any{"input_tokens": sp.prompt, "output_tokens": 1},
			},
		})
		flush(append(append([]byte("event: message_start\ndata: "), start...), '\n', '\n'))
		flush([]byte("event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n"))
		for _, piece := range splitRunes(text, 1) {
			if sp.gap > 0 {
				time.Sleep(sp.gap)
			}
			payload, _ := json.Marshal(map[string]any{
				"type": "content_block_delta", "index": 0,
				"delta": map[string]any{"type": "text_delta", "text": piece},
			})
			flush(append(append([]byte("event: content_block_delta\ndata: "), payload...), '\n', '\n'))
			if sp.errKind == "disconnect" {
				dropConn(w)
				return
			}
		}
		end, _ := json.Marshal(map[string]any{
			"type":  "message_delta",
			"delta": map[string]any{"stop_reason": "end_turn"},
			"usage": map[string]any{"output_tokens": sp.tokens},
		})
		flush(append(append([]byte("event: message_delta\ndata: "), end...), '\n', '\n'))
		flush([]byte("event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"))
	}
}

func dropConn(w http.ResponseWriter) {
	hj, ok := w.(http.Hijacker)
	if !ok {
		return
	}
	conn, bufrw, err := hj.Hijack()
	if err != nil {
		return
	}
	_ = bufrw.Flush()
	_ = conn.Close()
}

func writeSplit(w http.ResponseWriter, f http.Flusher, b []byte, sp spec) {
	if sp.split <= 0 && !sp.random {
		_, _ = w.Write(b)
		if f != nil {
			f.Flush()
		}
		return
	}
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	for len(b) > 0 {
		n := sp.split
		if sp.random {
			n = 1 + rng.Intn(8)
		}
		if n > len(b) {
			n = len(b)
		}
		_, _ = w.Write(b[:n])
		b = b[n:]
		if f != nil {
			f.Flush()
		}
	}
}

func writeJSON(w http.ResponseWriter, kind, model, text string, prompt, completion int) {
	w.Header().Set("Content-Type", "application/json")
	var body any
	switch kind {
	case "chat":
		body = map[string]any{
			"id": "chatcmpl-mock", "object": "chat.completion", "model": model,
			"choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": text}, "finish_reason": "stop"}},
			"usage":   map[string]any{"prompt_tokens": prompt, "completion_tokens": completion, "total_tokens": prompt + completion},
		}
	case "responses":
		body = map[string]any{
			"id": "resp_mock", "object": "response", "status": "completed", "model": model,
			"output": []any{map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": text}}}},
			"usage":  map[string]any{"input_tokens": prompt, "output_tokens": completion, "total_tokens": prompt + completion},
		}
	default:
		body = map[string]any{
			"id": "msg_mock", "type": "message", "role": "assistant", "model": model,
			"content":     []any{map[string]any{"type": "text", "text": text}},
			"stop_reason": "end_turn",
			"usage":       map[string]any{"input_tokens": prompt, "output_tokens": completion},
		}
	}
	_ = json.NewEncoder(w).Encode(body)
}

func mockText(n int) string {
	const src = "你好，我是模拟模型。这段文字用来演示流式输出，网关会原样转发给客户端。"
	runes := []rune(src)
	if n > len(runes) {
		n = len(runes)
	}
	if n < 1 {
		n = 1
	}
	return string(runes[:n])
}

func splitRunes(s string, n int) []string {
	if n < 1 {
		n = 1
	}
	var out []string
	rs := []rune(s)
	for i := 0; i < len(rs); i += n {
		j := i + n
		if j > len(rs) {
			j = len(rs)
		}
		out = append(out, string(rs[i:j]))
	}
	return out
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}
