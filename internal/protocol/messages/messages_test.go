package messages

import (
	"testing"

	"aihub/internal/sse"
)

func TestMergeUsage(t *testing.T) {
	raw := "" +
		"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":11,\"output_tokens\":1}}}\n\n" +
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"你\"}}\n\n" +
		"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":6}}\n\n"
	var p sse.Parser
	var obs Observer
	parts := []string{raw[:10], raw[10:25], raw[25:80], raw[80:]}
	var evs []sse.Event
	for _, part := range parts {
		evs = append(evs, p.Feed([]byte(part))...)
	}
	evs = append(evs, p.Finish()...)
	for _, ev := range evs {
		obs.Observe(ev)
	}
	if !obs.SawContent() {
		t.Fatal("content")
	}
	in, out, total := obs.Usage()
	if in == nil || *in != 11 || out == nil || *out != 6 || total == nil || *total != 17 {
		t.Fatalf("in=%v out=%v total=%v", in, out, total)
	}
	if obs.FinishReason() != "stop" {
		t.Fatal(obs.FinishReason())
	}
}

func TestToolDeltaIsNotText(t *testing.T) {
	var obs Observer
	obs.Observe(sse.Event{Data: `{"type":"content_block_delta","delta":{"type":"input_json_delta","partial_json":"{"}}`})
	if obs.SawContent() {
		t.Fatal("tool delta counted as text")
	}
}
