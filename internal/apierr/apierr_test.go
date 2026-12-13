package apierr

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestShapesAndStatus(t *testing.T) {
	if Status(InvalidAPIKey) != 401 || Status(UpstreamTimeoutIdle) != 504 || Status(ProviderCircuitOpen) != 503 || Status(RateLimitExceeded) != 429 {
		t.Fatal(Status(InvalidAPIKey), Status(UpstreamTimeoutIdle), Status(ProviderCircuitOpen))
	}
	rec := httptest.NewRecorder()
	Write(rec, "chat", ModelNotFound, "missing", "rid-1")
	var openai struct {
		Error struct {
			Message, Type, Code, RequestID string `json:"message"`
		} `json:"error"`
	}
	// decode with a dedicated struct
	var body struct {
		Error struct {
			Message   string `json:"message"`
			Type      string `json:"type"`
			Code      string `json:"code"`
			RequestID string `json:"request_id"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Code != ModelNotFound || body.Error.RequestID != "rid-1" || rec.Code != http.StatusNotFound || rec.Header().Get("X-Request-Id") != "rid-1" {
		t.Fatalf("%d %+v", rec.Code, body)
	}
	_ = openai

	rec = httptest.NewRecorder()
	Write(rec, "messages", InvalidAPIKey, "nope", "rid-2")
	var anth struct {
		Type  string `json:"type"`
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
		RequestID string `json:"request_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &anth); err != nil {
		t.Fatal(err)
	}
	if anth.Type != "error" || anth.Error.Type != InvalidAPIKey || anth.RequestID != "rid-2" || rec.Code != 401 {
		t.Fatalf("%+v", anth)
	}

	rec = httptest.NewRecorder()
	WriteStream(rec, "chat", UpstreamTimeoutFirstByte, "slow", "rid-3")
	if !json.Valid(extractData(rec.Body.Bytes())) {
		t.Fatal(rec.Body.String())
	}
	rec = httptest.NewRecorder()
	WriteStream(rec, "messages", UpstreamError, "boom", "rid-4")
	s := rec.Body.String()
	if len(s) < 12 || s[:12] != "event: error" {
		t.Fatal(s)
	}
}

func extractData(b []byte) []byte {
	const p = "data: "
	s := string(b)
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\n') {
		i++
	}
	if len(s) >= len(p) && s[:len(p)] == p {
		s = s[len(p):]
	}
	if n := len(s) - 2; n > 0 && s[n:] == "\n\n" {
		s = s[:n]
	}
	return []byte(s)
}
