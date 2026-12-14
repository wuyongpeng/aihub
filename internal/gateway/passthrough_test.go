package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"aihub/internal/store"

	"github.com/go-chi/chi/v5"
)

// rerank 原样转发到上游的 /rerank，只替换 model，并从 Cohere 风格的 meta.tokens 里记下用量。
func TestRerankPassthroughAndUsage(t *testing.T) {
	var gotPath, gotBody string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		raw, _ := io.ReadAll(r.Body)
		gotBody = string(raw)
		_, _ = w.Write([]byte(`{"results":[{"index":1,"relevance_score":0.98}],"meta":{"tokens":{"input_tokens":40,"output_tokens":0}}}`))
	}))
	t.Cleanup(up.Close)

	mem := seed(up.URL, 100, 2)
	mem.PutModel(store.ResolvedModel{
		ID: 2, Alias: "bge-reranker", Protocols: []string{"rerank"},
		Routes: []store.Route{{
			ProviderID: 1, ProviderName: "mock", ProtocolFamily: "openai",
			BaseURL: up.URL, PathPrefix: "/v1", UpstreamKey: "k", UpstreamModel: "bge-reranker-v2-m3",
			FirstByte: time.Second, Idle: time.Second, Total: 3 * time.Second,
		}},
	}, &store.Price{Input: 2, Output: 8})
	sk := &sink{}
	gw := New(mem, nil, nil, sk, pinger{}, nil, time.Hour, 0, 1<<20, false)
	r := chi.NewRouter()
	gw.Routes(r)
	ts := httptest.NewServer(r)
	t.Cleanup(ts.Close)

	res := post(t, ts.URL+"/v1/rerank", "sk-test", `{"model":"bge-reranker","query":"流式","documents":["a","b"],"top_n":1}`, nil)
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 || !strings.Contains(string(body), "relevance_score") {
		t.Fatalf("status %d body %s", res.StatusCode, body)
	}
	if gotPath != "/v1/rerank" {
		t.Fatalf("upstream path %q", gotPath)
	}
	if !strings.Contains(gotBody, `"model":"bge-reranker-v2-m3"`) || !strings.Contains(gotBody, `"query":"流式"`) || !strings.Contains(gotBody, `"top_n":1`) {
		t.Fatalf("upstream body %s", gotBody)
	}
	rec := sk.last()
	if rec.Status != "success" || rec.Protocol != "rerank" || rec.InputTokens == nil || *rec.InputTokens != 40 || rec.TotalTokens == nil || *rec.TotalTokens != 40 {
		t.Fatalf("usage record %+v tokens %v", rec, rec.InputTokens)
	}
	if rec.Cost == nil {
		t.Fatal("cost not charged")
	}
}

// 模型没有开放 rerank 协议时返回 protocol_not_supported_for_model。
func TestRerankRequiresProtocol(t *testing.T) {
	mem := seed("http://127.0.0.1:1", 100, 2)
	ts := serveMem(t, mem)
	res := post(t, ts.URL+"/v1/rerank", "sk-test", `{"model":"eva-chat","query":"q","documents":["a"]}`, nil)
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != 400 || !strings.Contains(string(body), "protocol_not_supported_for_model") {
		t.Fatalf("status %d body %s", res.StatusCode, body)
	}
}
