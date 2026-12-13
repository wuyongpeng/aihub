package admin

import (
	"strings"
	"testing"
)

func TestRedactUpstreamRemovesSecretsAndAddresses(t *testing.T) {
	got := redactUpstream("upstream status 502 from http://10.0.0.8:8080 key sk-secret-value bearer abc.def")
	if strings.Contains(got, "sk-secret-value") || strings.Contains(got, "http://10.0.0.8") || strings.Contains(got, "10.0.0.8") || strings.Contains(got, "abc.def") {
		t.Fatalf("%s", got)
	}
}
