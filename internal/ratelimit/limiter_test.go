package ratelimit

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func newTest(t *testing.T) (*Limiter, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	l := New(rdb, "aigw:", time.Minute, 2*time.Minute, time.Minute, nil)
	return l, mr
}

func TestRPMAndRelease(t *testing.T) {
	l, _ := newTest(t)
	ctx := context.Background()
	lim := Limits{RPM: 2, TPM: 100, Concurrency: 2}
	a, err := l.Acquire(ctx, 1, lim, 10, "r1")
	if err != nil {
		t.Fatal(err)
	}
	b, err := l.Acquire(ctx, 1, lim, 10, "r2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Acquire(ctx, 1, lim, 10, "r3"); !errors.Is(err, ErrRPM) {
		t.Fatal(err)
	}
	a.Release()
	b.Release()
	n, err := l.Conc(ctx, 1)
	if err != nil || n != 0 {
		t.Fatalf("conc %d %v", n, err)
	}
	tpm, err := l.TPM(ctx, 1)
	if err != nil || tpm != 20 {
		t.Fatalf("tpm %d %v", tpm, err)
	}
}

func TestTPMSettle(t *testing.T) {
	l, _ := newTest(t)
	ctx := context.Background()
	lease, err := l.Acquire(ctx, 7, Limits{TPM: 100}, 40, "r")
	if err != nil {
		t.Fatal(err)
	}
	lease.SetActual(10)
	lease.Release()
	n, err := l.TPM(ctx, 7)
	if err != nil || n != 10 {
		t.Fatalf("tpm %d %v", n, err)
	}
}

func TestConcurrencyReleasedOnEveryPath(t *testing.T) {
	l, _ := newTest(t)
	ctx := context.Background()
	lim := Limits{Concurrency: 1}
	lease, err := l.Acquire(ctx, 3, lim, 1, "hold")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Acquire(ctx, 3, lim, 1, "other"); !errors.Is(err, ErrConcurrency) {
		t.Fatal(err)
	}
	lease.Release()
	lease.Release()
	again, err := l.Acquire(ctx, 3, lim, 1, "after")
	if err != nil {
		t.Fatal(err)
	}
	again.Release()
	n, _ := l.Conc(ctx, 3)
	if n != 0 {
		t.Fatal(n)
	}
}

func TestRedisDownAllows(t *testing.T) {
	l, mr := newTest(t)
	mr.Close()
	lease, err := l.Acquire(context.Background(), 1, Limits{RPM: 1, TPM: 1, Concurrency: 1}, 5, "x")
	if err != nil || lease == nil {
		t.Fatal(err)
	}
	lease.Release()
}

func TestTPDRejectsAndSnapshotMatchesRedis(t *testing.T) {
	l, mr := newTest(t)
	ctx := context.Background()
	lim := Limits{TPD: 5}
	lease, err := l.Acquire(ctx, 4, lim, 5, "day")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Acquire(ctx, 4, lim, 1, "over"); !errors.Is(err, ErrTPD) {
		t.Fatal(err)
	}
	snap, err := l.Snapshot(ctx, 4)
	if err != nil || snap.TPD != 5 {
		t.Fatalf("snapshot %+v %v", snap, err)
	}
	day, _ := shanghaiDay(l.now())
	got, err := mr.Get(l.tpdKey(4, day))
	if err != nil || got != "5" {
		t.Fatalf("redis %s %v", got, err)
	}
	lease.SetActual(2)
	lease.Release()
	snap, err = l.Snapshot(ctx, 4)
	if err != nil || snap.TPD != 2 {
		t.Fatalf("settled %+v %v", snap, err)
	}
}

func TestWindowSlides(t *testing.T) {
	l, _ := newTest(t)
	now := time.Unix(1_700_000_000, 0)
	l.SetNow(func() time.Time { return now })
	lim := Limits{RPM: 1}
	lease, err := l.Acquire(context.Background(), 9, lim, 1, "a")
	if err != nil {
		t.Fatal(err)
	}
	lease.Release()
	if _, err := l.Acquire(context.Background(), 9, lim, 1, "b"); !errors.Is(err, ErrRPM) {
		t.Fatal(err)
	}
	now = now.Add(61 * time.Second)
	if _, err := l.Acquire(context.Background(), 9, lim, 1, "c"); err != nil {
		t.Fatal(err)
	}
}
