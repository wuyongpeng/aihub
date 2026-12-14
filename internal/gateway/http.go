package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"time"
)

// readBody 读取请求体并设置读取时限。ReadHeaderTimeout 只管请求头，
// 正文不设时限的话，慢速发送的客户端可以一直占住连接和 goroutine。
func readBody(w http.ResponseWriter, r *http.Request, max int64, timeout time.Duration) ([]byte, error) {
	rc := http.NewResponseController(w)
	if timeout > 0 {
		_ = rc.SetReadDeadline(time.Now().Add(timeout))
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, max))
	// 读完才清掉截止时间，避免 keep-alive 连接上的下一个请求继承它。
	// 读失败时保留截止时间，否则 Body.Close 里对剩余正文的读取会一直阻塞。
	if err == nil && timeout > 0 {
		_ = rc.SetReadDeadline(time.Time{})
	}
	r.Body.Close()
	return body, err
}

func parseModel(body []byte) (model string, stream bool, ok bool) {
	var m struct {
		Model  string `json:"model"`
		Stream bool   `json:"stream"`
	}
	if err := json.Unmarshal(body, &m); err != nil {
		return "", false, false
	}
	return m.Model, m.Stream, true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
