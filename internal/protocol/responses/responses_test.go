package responses

import (
	"testing"

	"aihub/internal/sse"
)

func TestObserveCompletedUsage(t *testing.T) {
	var p sse.Parser
	var obs Observer
	raw := "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"hi\"}\n\n" +
		"event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":8,\"output_tokens\":2,\"total_tokens\":10}}}\n\n"
	var evs []sse.Event
	for i := 0; i < len(raw); i += 4 {
		j := i + 4
		if j > len(raw) {
			j = len(raw)
		}
		evs = append(evs, p.Feed([]byte(raw[i:j]))...)
	}
	for _, ev := range evs {
		obs.Observe(ev)
	}
	if !obs.SawContent() {
		t.Fatal("no content")
	}
	in, out, total := obs.Usage()
	if in == nil || *in != 8 || out == nil || *out != 2 || total == nil || *total != 10 {
		t.Fatalf("%v %v %v", in, out, total)
	}
	if obs.FinishReason() != "stop" {
		t.Fatal(obs.FinishReason())
	}
}
