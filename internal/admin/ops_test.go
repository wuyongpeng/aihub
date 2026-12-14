package admin

import (
	"net/http"
	"strings"
	"testing"
)

func TestRedactUpstreamRemovesSecretsAndAddresses(t *testing.T) {
	got := redactUpstream("upstream status 502 from http://10.0.0.8:8080 key sk-secret-value bearer abc.def")
	if strings.Contains(got, "sk-secret-value") || strings.Contains(got, "http://10.0.0.8") || strings.Contains(got, "10.0.0.8") || strings.Contains(got, "abc.def") {
		t.Fatalf("%s", got)
	}
}

// auditWriter 包在所有控制台接口外面，必须能透传 Flush，否则游乐场的流式内容会攒到最后。
var _ http.Flusher = (*auditWriter)(nil)
