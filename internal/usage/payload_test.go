package usage

import "testing"

func TestResponseText(t *testing.T) {
	sse := []byte("data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"},\"finish_reason\":null}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"content\":\"你\"},\"finish_reason\":null}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"content\":\"好\"}}]}\n\n" +
		"data: [DONE]\n\n")
	if got := ResponseText("text/event-stream; charset=utf-8", sse); got != "你好" {
		t.Fatalf("chat stream: %q", got)
	}
	responses := []byte("event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"答\"}\n\n" +
		"data: {\"type\":\"response.output_text.delta\",\"delta\":\"案\"}\n\n" +
		"data: {\"type\":\"response.completed\",\"response\":{}}\n\n")
	if got := ResponseText("text/event-stream", responses); got != "答案" {
		t.Fatalf("responses stream: %q", got)
	}
	messages := []byte("data: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"嗨\"}}\n\n")
	if got := ResponseText("text/event-stream", messages); got != "嗨" {
		t.Fatalf("messages stream: %q", got)
	}
	plain := []byte("{\"choices\":[{\"message\":{\"content\":\"非流式\"}}]}")
	if got := ResponseText("application/json", plain); got != string(plain) {
		t.Fatalf("json: %q", got)
	}
}
