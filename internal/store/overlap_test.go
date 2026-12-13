package store

import (
	"testing"
	"time"
)

func TestPeriodsOverlap(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	mid := start.Add(24 * time.Hour)
	later := start.Add(48 * time.Hour)
	if !PeriodsOverlap(start, nil, mid, nil) {
		t.Fatal("open ranges overlap")
	}
	if PeriodsOverlap(start, &mid, mid, &later) {
		t.Fatal("touching ranges do not overlap")
	}
	if !PeriodsOverlap(start, &later, mid, nil) {
		t.Fatal("contained range overlaps")
	}
}
