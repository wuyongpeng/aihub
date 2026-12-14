package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
)

// 上游每 200 毫秒发一段时，网关记录的首包应该接近第一段的到达时间，而不是整段结束的时间；
// 流式请求发给上游的 Accept 要是 text/event-stream。
func TestStreamFirstByteAndAcceptHeader(t *testing.T) {
	var accept, encoding string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		accept = r.Header.Get("Accept")
		encoding = r.Header.Get("Accept-Encoding")
		w.Header().Set("Content-Type", "text/event-stream")
		f := w.(http.Flusher)
		time.Sleep(200 * time.Millisecond)
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"想一想\"}}]}\n\n"))
		f.Flush()
		for _, piece := range []string{"你", "好", "！"} {
			time.Sleep(200 * time.Millisecond)
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"" + piece + "\"}}]}\n\n"))
			f.Flush()
		}
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	t.Cleanup(up.Close)

	mem := seed(up.URL, 100, 2)
	sk := &sink{}
	gw := New(mem, nil, nil, sk, pinger{}, nil, time.Hour, 0, 1<<20, false)
	gw.SetBodyReadTimeout(time.Second)
	r := chi.NewRouter()
	gw.Routes(r)
	ts := httptest.NewServer(r)
	t.Cleanup(ts.Close)

	res := post(t, ts.URL+"/v1/chat/completions", "sk-test", `{"model":"eva-chat","stream":true,"messages":[{"role":"user","content":"hi"}]}`, nil)
	_, _ = io.ReadAll(res.Body)
	res.Body.Close()
	time.Sleep(30 * time.Millisecond)

	if accept != "text/event-stream" {
		t.Fatalf("upstream Accept %q", accept)
	}
	if encoding != "identity" {
		t.Fatalf("upstream Accept-Encoding %q", encoding)
	}
	rec := sk.last()
	if rec.UpstreamTTFTMs == nil || *rec.UpstreamTTFTMs > 500 {
		t.Fatalf("first byte measured at %v ms, want well under the 600 ms stream", rec.UpstreamTTFTMs)
	}
	if rec.TotalDurationMs < 700 {
		t.Fatalf("total %d ms, upstream chunks did not arrive over time", rec.TotalDurationMs)
	}
	// 思考首字在第一段，正文首字在其后 200 毫秒；调用过程的拆分里要有这段思考时间。
	if rec.UpstreamReasoningFirst == nil || rec.UpstreamFirstContent == nil || *rec.UpstreamFirstContent-*rec.UpstreamReasoningFirst < 150 {
		t.Fatalf("reasoning %v content %v", rec.UpstreamReasoningFirst, rec.UpstreamFirstContent)
	}
	if split := splitLatency(rec); split.ReasoningMs < 150 {
		t.Fatalf("reasoning split %d", split.ReasoningMs)
	}
	// 调用过程页的阶段拆分：等待首包在第一段到达时结束，流式输出占后面的时间。
	var firstByte, streamStage time.Duration
	for _, st := range rec.Trace.Stages {
		if st.ID == "first_byte" {
			firstByte = time.Duration(st.DurationMs) * time.Millisecond
		}
		if st.ID == "stream" {
			streamStage = time.Duration(st.DurationMs) * time.Millisecond
		}
	}
	if firstByte > 500*time.Millisecond || streamStage < 500*time.Millisecond {
		t.Fatalf("stage split: first_byte %v stream %v", firstByte, streamStage)
	}
}
