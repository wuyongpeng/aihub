package gateway

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"aihub/internal/apierr"
	"aihub/internal/ratelimit"
	"aihub/internal/store"
)

// setRateLimitHeaders 只填写账号实际配置了上限的维度，不编造限额。
func setRateLimitHeaders(w http.ResponseWriter, limits store.Limits, snap ratelimit.Snapshot, errCode string) {
	if w == nil {
		return
	}
	if limits.RPM > 0 {
		w.Header().Set("X-RateLimit-Limit-Requests", strconv.Itoa(limits.RPM))
		rem := limits.RPM - int(snap.RPM)
		if rem < 0 {
			rem = 0
		}
		w.Header().Set("X-RateLimit-Remaining-Requests", strconv.Itoa(rem))
		if snap.RPMReset > 0 {
			w.Header().Set("X-RateLimit-Reset-Requests", fmt.Sprintf("%.0f", snap.RPMReset.Seconds()))
		}
	}
	if limits.TPM > 0 {
		w.Header().Set("X-RateLimit-Limit-Tokens", strconv.Itoa(limits.TPM))
		rem := limits.TPM - int(snap.TPM)
		if rem < 0 {
			rem = 0
		}
		w.Header().Set("X-RateLimit-Remaining-Tokens", strconv.Itoa(rem))
		sec := 60 - time.Now().Second()
		if sec <= 0 {
			sec = 60
		}
		w.Header().Set("X-RateLimit-Reset-Tokens", strconv.Itoa(sec))
	}
	if limits.TPD > 0 {
		w.Header().Set("X-RateLimit-Limit-Tokens-Day", strconv.Itoa(limits.TPD))
		rem := limits.TPD - int(snap.TPD)
		if rem < 0 {
			rem = 0
		}
		w.Header().Set("X-RateLimit-Remaining-Tokens-Day", strconv.Itoa(rem))
		if !snap.TPDResetAt.IsZero() {
			sec := int(time.Until(snap.TPDResetAt).Seconds())
			if sec < 0 {
				sec = 0
			}
			w.Header().Set("X-RateLimit-Reset-Tokens-Day", strconv.Itoa(sec))
		}
	}
	if limits.Concurrency > 0 {
		w.Header().Set("X-RateLimit-Limit-Concurrency", strconv.Itoa(limits.Concurrency))
		rem := limits.Concurrency - int(snap.Concurrency)
		if rem < 0 {
			rem = 0
		}
		w.Header().Set("X-RateLimit-Remaining-Concurrency", strconv.Itoa(rem))
	}

	switch errCode {
	case apierr.RateLimitExceeded:
		sec := int(snap.RPMReset.Seconds())
		if sec <= 0 {
			sec = 1
		}
		if limits.TPD > 0 && snap.TPD >= int64(limits.TPD) && !snap.TPDResetAt.IsZero() {
			sec = int(time.Until(snap.TPDResetAt).Seconds())
			if sec < 1 {
				sec = 1
			}
		}
		w.Header().Set("Retry-After", strconv.Itoa(sec))
	case apierr.ConcurrencyExceeded:
		w.Header().Set("Retry-After", "1")
	}
}
