package gateway

import (
	"net/http/httptest"
	"testing"
	"time"

	"aihub/internal/apierr"
	"aihub/internal/ratelimit"
	"aihub/internal/store"
)

func TestSetRateLimitHeadersUsesConfiguredLimitsOnly(t *testing.T) {
	w := httptest.NewRecorder()
	limits := store.Limits{RPM: 60, TPM: 0, TPD: 1000, Concurrency: 5}
	snap := ratelimit.Snapshot{RPM: 10, TPM: 0, TPD: 100, Concurrency: 2, RPMReset: 12 * time.Second, TPDResetAt: time.Now().Add(time.Hour)}
	setRateLimitHeaders(w, limits, snap, "")
	h := w.Result().Header
	if h.Get("X-RateLimit-Limit-Requests") != "60" {
		t.Fatalf("rpm limit=%q", h.Get("X-RateLimit-Limit-Requests"))
	}
	if h.Get("X-RateLimit-Remaining-Requests") != "50" {
		t.Fatalf("rpm remaining=%q", h.Get("X-RateLimit-Remaining-Requests"))
	}
	if h.Get("X-RateLimit-Limit-Tokens") != "" {
		t.Fatalf("tpm should be absent when limit is 0")
	}
	if h.Get("X-RateLimit-Limit-Tokens-Day") != "1000" {
		t.Fatalf("tpd limit=%q", h.Get("X-RateLimit-Limit-Tokens-Day"))
	}
	if h.Get("X-RateLimit-Limit-Concurrency") != "5" {
		t.Fatalf("conc=%q", h.Get("X-RateLimit-Limit-Concurrency"))
	}
	if h.Get("Retry-After") != "" {
		t.Fatalf("retry-after on success")
	}
}

func TestSetRateLimitHeadersRetryAfter(t *testing.T) {
	w := httptest.NewRecorder()
	limits := store.Limits{RPM: 10}
	snap := ratelimit.Snapshot{RPM: 10, RPMReset: 7 * time.Second}
	setRateLimitHeaders(w, limits, snap, apierr.RateLimitExceeded)
	if w.Result().Header.Get("Retry-After") != "7" {
		t.Fatalf("retry=%q", w.Result().Header.Get("Retry-After"))
	}
}
