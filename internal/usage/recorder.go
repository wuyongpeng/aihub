package usage

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

type Store interface {
	InsertUsage(ctx context.Context, rows []Record) error
}

// Recorder 用带缓冲 channel 接收记录，后台协程按条数或时间批量写入。
// 队列满时丢弃并计数，不阻塞请求。
type Recorder struct {
	ch       chan Record
	store    Store
	batch    int
	interval time.Duration
	log      *slog.Logger

	mu      sync.Mutex
	closed  bool
	dropped atomic.Int64

	wg sync.WaitGroup
}

func NewRecorder(store Store, queueSize, batch int, interval time.Duration, log *slog.Logger) *Recorder {
	if queueSize < 1 {
		queueSize = 1
	}
	if batch < 1 {
		batch = 1
	}
	if interval <= 0 {
		interval = time.Second
	}
	if log == nil {
		log = slog.Default()
	}
	r := &Recorder{
		ch:       make(chan Record, queueSize),
		store:    store,
		batch:    batch,
		interval: interval,
		log:      log,
	}
	r.wg.Add(1)
	go r.loop()
	return r
}

func (r *Recorder) Dropped() int64 { return r.dropped.Load() }

func (r *Recorder) Enqueue(rec Record) {
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = time.Now()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		n := r.dropped.Add(1)
		r.log.Warn("usage queue closed, dropping record", "request_id", rec.RequestID, "dropped", n)
		return
	}
	select {
	case r.ch <- rec:
	default:
		n := r.dropped.Add(1)
		r.log.Warn("usage queue full, dropping record", "request_id", rec.RequestID, "dropped", n)
	}
}

// Shutdown 拒绝新记录，把 channel 里剩余的记录刷盘。应在 HTTP 服务停止接收后调用。
func (r *Recorder) Shutdown(ctx context.Context) error {
	r.mu.Lock()
	if !r.closed {
		r.closed = true
		close(r.ch)
	}
	r.mu.Unlock()

	done := make(chan struct{})
	go func() {
		r.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *Recorder) loop() {
	defer r.wg.Done()
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()
	buf := make([]Record, 0, r.batch)
	flush := func() {
		if len(buf) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := r.store.InsertUsage(ctx, buf)
		cancel()
		if err != nil {
			// 再试一次。仍然失败就丢弃这一批，避免退出时无限重试。
			ctx2, cancel2 := context.WithTimeout(context.Background(), 10*time.Second)
			err = r.store.InsertUsage(ctx2, buf)
			cancel2()
		}
		if err != nil {
			r.dropped.Add(int64(len(buf)))
			r.log.Error("usage batch insert failed", "err", err, "count", len(buf))
		} else if traces, ok := r.store.(interface {
			InsertTraces(context.Context, []Record) error
		}); ok {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			if err := traces.InsertTraces(ctx, buf); err != nil {
				r.log.Error("trace insert failed", "err", err, "count", len(buf))
			}
			cancel()
		}
		buf = buf[:0]
	}
	for {
		select {
		case rec, ok := <-r.ch:
			if !ok {
				flush()
				return
			}
			buf = append(buf, rec)
			if len(buf) >= r.batch {
				flush()
			}
		case <-ticker.C:
			flush()
		}
	}
}
