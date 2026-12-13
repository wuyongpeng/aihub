// Package ratelimit 用一条 Lua 脚本原子地预占 RPM、TPM 和并发。
// 请求结束时无论成功、失败、断连或 panic，都要调用 Lease.Release（由 defer 保证）。
// Redis 不可用时放行，并打告警日志，避免缓存故障拖垮网关。
package ratelimit

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
)

var ErrRPM = errors.New("rate_limit_exceeded")
var ErrTPM = errors.New("rate_limit_exceeded")
var ErrConcurrency = errors.New("concurrency_exceeded")

type Limits struct {
	RPM         int
	TPM         int
	Concurrency int
}

type Limiter struct {
	rdb    redis.Cmdable
	prefix string
	window time.Duration
	tpmTTL time.Duration
	conTTL time.Duration
	log    *slog.Logger
	now    func() time.Time
}

func New(rdb redis.Cmdable, prefix string, window, tpmTTL, conTTL time.Duration, log *slog.Logger) *Limiter {
	if window <= 0 {
		window = time.Minute
	}
	if tpmTTL <= 0 {
		tpmTTL = 2 * time.Minute
	}
	if conTTL <= 0 {
		conTTL = 15 * time.Minute
	}
	if log == nil {
		log = slog.Default()
	}
	return &Limiter{
		rdb: rdb, prefix: prefix, window: window, tpmTTL: tpmTTL, conTTL: conTTL, log: log,
		now: time.Now,
	}
}

// SetNow 仅测试使用，让滑动窗口可以按给定时钟前进。
func (l *Limiter) SetNow(fn func() time.Time) { l.now = fn }

type Lease struct {
	lim       *Limiter
	projectID int64
	minute    int64
	estimate  int64
	didTPM    bool
	didConc   bool
	actual    atomic.Int64
	known     atomic.Bool
	once      sync.Once
	stop      chan struct{}
	requestID string
	degraded  bool
}

// SetActual 在拿到真实 usage 后调用。未知时不要调用，Release 会按预估值结算（少退）。
func (l *Lease) SetActual(tokens int64) {
	if l == nil {
		return
	}
	l.actual.Store(tokens)
	l.known.Store(true)
}

func (l *Lease) Release() {
	if l == nil || l.degraded || l.lim == nil {
		return
	}
	l.once.Do(func() {
		if l.stop != nil {
			close(l.stop)
		}
		tokens := l.estimate
		if l.known.Load() {
			tokens = l.actual.Load()
		}
		delta := tokens - l.estimate
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		didTPM := "0"
		if l.didTPM {
			didTPM = "1"
		}
		didConc := "0"
		if l.didConc {
			didConc = "1"
		}
		err := releaseScript.Run(ctx, l.lim.rdb, []string{
			l.lim.tpmKey(l.projectID, l.minute),
			l.lim.concKey(l.projectID),
		}, delta, l.lim.conTTL.Milliseconds(), didTPM, didConc).Err()
		if err != nil && !errors.Is(err, redis.Nil) {
			l.lim.log.Warn("rate limit release failed", "request_id", l.requestID, "err", err, "project_id", l.projectID)
		}
	})
}

func (l *Limiter) Acquire(ctx context.Context, projectID int64, limits Limits, estimate int64, requestID string) (*Lease, error) {
	if estimate < 1 {
		estimate = 1
	}
	now := l.now()
	minute := now.Unix() / 60
	member := requestID + ":" + strconv.FormatInt(now.UnixNano(), 10)
	lease := &Lease{
		lim: l, projectID: projectID, minute: minute, estimate: estimate, requestID: requestID, stop: make(chan struct{}),
	}
	if limits.RPM <= 0 && limits.TPM <= 0 && limits.Concurrency <= 0 {
		return lease, nil
	}
	res, err := acquireScript.Run(ctx, l.rdb, []string{
		l.rpmKey(projectID),
		l.tpmKey(projectID, minute),
		l.concKey(projectID),
	},
		now.UnixMilli(),
		l.window.Milliseconds(),
		limits.RPM,
		estimate,
		limits.TPM,
		l.tpmTTL.Milliseconds(),
		limits.Concurrency,
		l.conTTL.Milliseconds(),
		member,
	).Slice()
	if err != nil {
		// Redis 故障降级为放行。并发和限流在这段时间失效，靠日志发现。
		l.log.Warn("redis unavailable, rate limit degraded to allow", "request_id", requestID, "err", err, "project_id", projectID)
		lease.degraded = true
		return lease, nil
	}
	code := toInt(res, 0)
	switch code {
	case 1:
		lease.didTPM = limits.TPM > 0
		lease.didConc = limits.Concurrency > 0
		if lease.didConc {
			go lease.heartbeat()
		}
		return lease, nil
	case 2:
		return nil, ErrRPM
	case 3:
		return nil, ErrTPM
	case 4:
		return nil, ErrConcurrency
	default:
		l.log.Warn("unexpected rate limit script result", "request_id", requestID, "code", code)
		lease.degraded = true
		return lease, nil
	}
}

// heartbeat 在请求存续期间刷新并发 key 的 TTL。进程崩溃后不再刷新，TTL 到期计数归零。
func (l *Lease) heartbeat() {
	interval := l.lim.conTTL / 3
	if interval < time.Second {
		interval = time.Second
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-l.stop:
			return
		case <-t.C:
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			err := l.lim.rdb.PExpire(ctx, l.lim.concKey(l.projectID), l.lim.conTTL).Err()
			cancel()
			if err != nil {
				l.lim.log.Warn("concurrency ttl refresh failed", "request_id", l.requestID, "err", err)
			}
		}
	}
}

func (l *Limiter) rpmKey(projectID int64) string {
	return l.prefix + "rpm:" + strconv.FormatInt(projectID, 10)
}
func (l *Limiter) tpmKey(projectID, minute int64) string {
	return l.prefix + "tpm:" + strconv.FormatInt(projectID, 10) + ":" + strconv.FormatInt(minute, 10)
}
func (l *Limiter) concKey(projectID int64) string {
	return l.prefix + "conc:" + strconv.FormatInt(projectID, 10)
}

func (l *Limiter) Conc(ctx context.Context, projectID int64) (int64, error) {
	v, err := l.rdb.Get(ctx, l.concKey(projectID)).Result()
	if errors.Is(err, redis.Nil) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n, _ := strconv.ParseInt(v, 10, 64)
	return n, nil
}

func (l *Limiter) TPM(ctx context.Context, projectID int64) (int64, error) {
	minute := l.now().Unix() / 60
	v, err := l.rdb.Get(ctx, l.tpmKey(projectID, minute)).Result()
	if errors.Is(err, redis.Nil) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n, _ := strconv.ParseInt(v, 10, 64)
	return n, nil
}

func toInt(res []any, idx int) int {
	if idx >= len(res) {
		return 0
	}
	switch v := res[idx].(type) {
	case int64:
		return int(v)
	case string:
		n, _ := strconv.Atoi(v)
		return n
	default:
		return 0
	}
}

// acquireScript 返回 {code, detail}。code: 1 成功，2 RPM，3 TPM，4 并发。
// 任一步失败都会回滚已经写入的计数，保证三种限制同时成功或同时不变。
var acquireScript = redis.NewScript(`
local now = tonumber(ARGV[1])
local window = tonumber(ARGV[2])
local rpmLimit = tonumber(ARGV[3])
local estimate = tonumber(ARGV[4])
local tpmLimit = tonumber(ARGV[5])
local tpmTTL = tonumber(ARGV[6])
local concLimit = tonumber(ARGV[7])
local concTTL = tonumber(ARGV[8])
local member = ARGV[9]

if rpmLimit > 0 then
  redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', now - window)
  local n = redis.call('ZCARD', KEYS[1])
  if n >= rpmLimit then
    return {2, n}
  end
end

if tpmLimit > 0 then
  local cur = tonumber(redis.call('GET', KEYS[2]) or '0')
  if cur + estimate > tpmLimit then
    return {3, cur}
  end
end

if concLimit > 0 then
  local c = tonumber(redis.call('GET', KEYS[3]) or '0')
  if c >= concLimit then
    return {4, c}
  end
end

if rpmLimit > 0 then
  redis.call('ZADD', KEYS[1], now, member)
  redis.call('PEXPIRE', KEYS[1], window)
end

if tpmLimit > 0 then
  local n = redis.call('INCRBY', KEYS[2], estimate)
  local pttl = redis.call('PTTL', KEYS[2])
  if pttl < 0 then
    redis.call('PEXPIRE', KEYS[2], tpmTTL)
  end
  if n > tpmLimit then
    redis.call('DECRBY', KEYS[2], estimate)
    if rpmLimit > 0 then
      redis.call('ZREM', KEYS[1], member)
    end
    return {3, n - estimate}
  end
end

if concLimit > 0 then
  local n = redis.call('INCR', KEYS[3])
  redis.call('PEXPIRE', KEYS[3], concTTL)
  if n > concLimit then
    redis.call('DECR', KEYS[3])
    if tonumber(redis.call('GET', KEYS[3]) or '0') <= 0 then
      redis.call('DEL', KEYS[3])
    end
    if tpmLimit > 0 then
      redis.call('DECRBY', KEYS[2], estimate)
    end
    if rpmLimit > 0 then
      redis.call('ZREM', KEYS[1], member)
    end
    return {4, n - 1}
  end
end

return {1, 0}
`)

// releaseScript 结算 TPM（多退少补）并释放并发。key 已过期时不再创建，避免污染下一个窗口。
var releaseScript = redis.NewScript(`
local delta = tonumber(ARGV[1])
local concTTL = tonumber(ARGV[2])
local didTPM = ARGV[3]
local didConc = ARGV[4]

if didConc == '1' and redis.call('EXISTS', KEYS[2]) == 1 then
  local n = redis.call('DECR', KEYS[2])
  if n <= 0 then
    redis.call('DEL', KEYS[2])
  else
    redis.call('PEXPIRE', KEYS[2], concTTL)
  end
end

if didTPM == '1' and redis.call('EXISTS', KEYS[1]) == 1 then
  redis.call('INCRBY', KEYS[1], delta)
end
return 1
`)
