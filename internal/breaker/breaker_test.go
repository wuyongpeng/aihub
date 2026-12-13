package breaker

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestOpenHalfOpenClosed(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	now := time.Unix(1_800_000_000, 0)
	b := New(rdb, "aigw:", 2, 30*time.Second, time.Hour, nil)
	b.SetNow(func() time.Time { return now })
	ctx := context.Background()
	ok, err := b.Allow(ctx, 4, time.Second)
	if err != nil || !ok {
		t.Fatal(err, ok)
	}
	b.Failure(ctx, 4)
	ok, _ = b.Allow(ctx, 4, time.Second)
	if !ok {
		t.Fatal("still closed after one failure")
	}
	b.Failure(ctx, 4)
	state, _ := b.State(ctx, 4)
	if state != "open" {
		t.Fatal(state)
	}
	ok, _ = b.Allow(ctx, 4, time.Second)
	if ok {
		t.Fatal("open should reject")
	}
	now = now.Add(31 * time.Second)
	ok, _ = b.Allow(ctx, 4, time.Second)
	if !ok {
		t.Fatal("half-open should allow one probe")
	}
	state, _ = b.State(ctx, 4)
	if state != "half_open" {
		t.Fatal(state)
	}
	ok, _ = b.Allow(ctx, 4, time.Second)
	if ok {
		t.Fatal("second probe must wait")
	}
	b.Success(ctx, 4)
	state, _ = b.State(ctx, 4)
	if state != "closed" {
		t.Fatal(state)
	}
	b.Failure(ctx, 4)
	b.Failure(ctx, 4)
	now = now.Add(31 * time.Second)
	ok, _ = b.Allow(ctx, 4, 5*time.Second)
	if !ok {
		t.Fatal("probe")
	}
	b.Failure(ctx, 4)
	state, _ = b.State(ctx, 4)
	if state != "open" {
		t.Fatal(state)
	}
}

func TestRedisDownFailsOpen(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	b := New(rdb, "aigw:", 1, time.Second, time.Minute, nil)
	mr.Close()
	ok, err := b.Allow(context.Background(), 1, time.Second)
	if err == nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
}
