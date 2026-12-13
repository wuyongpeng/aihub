package chat

import (
	"strings"
	"testing"

	"aihub/internal/sse"
)

func TestUsageAndContentAcrossSplits(t *testing.T) {
	stream := "" +
		"data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"content\":\"你\"}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n" +
		"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":2,\"total_tokens\":5}}\n\n" +
		"data: [DONE]\n\n"
	var p sse.Parser
	var obs Observer
	var contentAt int
	for i := 0; i < len(stream); i++ {
		for _, ev := range p.Feed([]byte(stream[i : i+1])) {
			before := obs.SawContent()
			obs.Observe(ev)
			if !before && obs.SawContent() {
				contentAt = i
			}
		}
	}
	if !obs.SawContent() || contentAt == 0 && !strings.Contains(stream[:1], "") {
		t.Fatal("content not detected")
	}
	in, out, total := obs.Usage()
	if in == nil || *in != 3 || out == nil || *out != 2 || total == nil || *total != 5 {
		t.Fatalf("usage %v %v %v", in, out, total)
	}
	if obs.FinishReason() != "stop" {
		t.Fatal(obs.FinishReason())
	}
}

func TestStripOnlyUsageChunk(t *testing.T) {
	ev := sse.Event{Data: `{"choices":[],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`}
	if !IsInjectedUsageOnly(ev) {
		t.Fatal("expected usage chunk")
	}
	content := sse.Event{Data: `{"choices":[{"delta":{"content":"a"}}],"usage":null}`}
	if IsInjectedUsageOnly(content) {
		t.Fatal("content chunk stripped")
	}
}

func TestPrepareInjectsUsage(t *testing.T) {
	body, strip, err := PrepareUpstream([]byte(`{"model":"alias","stream":true}`), "gpt")
	if err != nil || !strip || !strings.Contains(string(body), `"include_usage":true`) {
		t.Fatalf("strip=%v body=%s err=%v", strip, body, err)
	}
	if !strings.Contains(string(body), `"model":"gpt"`) {
		t.Fatal(string(body))
	}
	body, strip, err = PrepareUpstream([]byte(`{"model":"alias","stream":true,"stream_options":{"include_usage":true}}`), "gpt")
	if err != nil || strip {
		t.Fatalf("client usage should not strip: %v %s", strip, body)
	}
}

func TestExtractJSON(t *testing.T) {
	in, out, total, finish, saw := ExtractJSON([]byte(`{"choices":[{"message":{"content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":4,"completion_tokens":1,"total_tokens":5}}`))
	if !saw || finish != "stop" || *in != 4 || *out != 1 || *total != 5 {
		t.Fatalf("%v %v %v %s %v", in, out, total, finish, saw)
	}
}
