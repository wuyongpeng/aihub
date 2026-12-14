package redact

import (
	"strings"
	"testing"
)

func TestText(t *testing.T) {
	in := `联系 a.b@example.com 或 13812345678，key=sk-abcdef123456，身份证 110101199001011234，Bearer eyJhbGciOi.abc，正文保留`
	out := Text(in)
	for _, secret := range []string{"a.b@example.com", "13812345678", "sk-abcdef123456", "110101199001011234", "eyJhbGciOi.abc"} {
		if strings.Contains(out, secret) {
			t.Fatalf("%q not redacted: %s", secret, out)
		}
	}
	if !strings.Contains(out, "正文保留") {
		t.Fatalf("plain text lost: %s", out)
	}
}
