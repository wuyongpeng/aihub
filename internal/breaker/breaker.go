// Package breaker 在 Redis 里维护每个 provider 的熔断状态，多实例看到同一份计数。
// 状态机：closed --连续失败达阈值--> open --冷却结束--> half-open --成功--> closed
// half-open 同时只放行一个试探；试探失败回到 open。试探进程如果崩溃，probe TTL 到期后允许下一次试探。
// Redis 不可用时失败开放（放行），避免熔断器本身成为故障源。
package breaker

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

type Breaker struct {
	rdb       redis.Cmdable
	prefix    string
	threshold int
	cooldown  time.Duration
	stateTTL  time.Duration
	log       *slog.Logger
	now       func() time.Time
}

func New(rdb redis.Cmdable, prefix string, threshold int, cooldown, stateTTL time.Duration, log *slog.Logger) *Breaker {
	if threshold < 1 {
		threshold = 5
	}
	if cooldown <= 0 {
		cooldown = 30 * time.Second
	}
	if stateTTL <= 0 {
		stateTTL = time.Hour
	}
	if log == nil {
		log = slog.Default()
	}
	return &Breaker{
		rdb: rdb, prefix: prefix, threshold: threshold, cooldown: cooldown, stateTTL: stateTTL, log: log,
		now: time.Now,
	}
}

func (b *Breaker) SetNow(fn func() time.Time) { b.now = fn }

func (b *Breaker) key(providerID int64) string {
	return b.prefix + "cb:" + strconv.FormatInt(providerID, 10)
}

// Allow 返回是否可以发起这次上游调用。
func (b *Breaker) Allow(ctx context.Context, providerID int64, probeTTL time.Duration) (bool, error) {
	if probeTTL <= 0 {
		probeTTL = 30 * time.Second
	}
	n, err := allowScript.Run(ctx, b.rdb, []string{b.key(providerID)},
		b.now().UnixMilli(),
		b.cooldown.Milliseconds(),
		probeTTL.Milliseconds(),
		b.stateTTL.Milliseconds(),
	).Int()
	if err != nil {
		b.log.Warn("circuit breaker redis error, failing open", "provider_id", providerID, "err", err)
		return true, err
	}
	return n == 1, nil
}

func (b *Breaker) Success(ctx context.Context, providerID int64) {
	err := successScript.Run(ctx, b.rdb, []string{b.key(providerID)}, b.stateTTL.Milliseconds()).Err()
	if err != nil && !errors.Is(err, redis.Nil) {
		b.log.Warn("circuit breaker success update failed", "provider_id", providerID, "err", err)
	}
}

func (b *Breaker) Failure(ctx context.Context, providerID int64) {
	err := failScript.Run(ctx, b.rdb, []string{b.key(providerID)},
		b.now().UnixMilli(),
		b.threshold,
		b.stateTTL.Milliseconds(),
	).Err()
	if err != nil && !errors.Is(err, redis.Nil) {
		b.log.Warn("circuit breaker failure update failed", "provider_id", providerID, "err", err)
	}
}

// State 返回 closed / open / half_open，仅用于测试和排查。
func (b *Breaker) State(ctx context.Context, providerID int64) (string, error) {
	v, err := b.rdb.HGet(ctx, b.key(providerID), "state").Result()
	if errors.Is(err, redis.Nil) || v == "" {
		return "closed", nil
	}
	return v, err
}

var allowScript = redis.NewScript(`
local state = redis.call('HGET', KEYS[1], 'state')
local now = tonumber(ARGV[1])
local cooldown = tonumber(ARGV[2])
local probeTTL = tonumber(ARGV[3])
local stateTTL = tonumber(ARGV[4])

if (not state) or state == 'closed' then
  return 1
end

if state == 'open' then
  local opened = tonumber(redis.call('HGET', KEYS[1], 'opened_at') or '0')
  if now - opened >= cooldown then
    redis.call('HSET', KEYS[1], 'state', 'half_open', 'probe_until', tostring(now + probeTTL))
    redis.call('PEXPIRE', KEYS[1], stateTTL)
    return 1
  end
  return 0
end

if state == 'half_open' then
  local until_ms = tonumber(redis.call('HGET', KEYS[1], 'probe_until') or '0')
  if until_ms > now then
    return 0
  end
  redis.call('HSET', KEYS[1], 'probe_until', tostring(now + probeTTL))
  redis.call('PEXPIRE', KEYS[1], stateTTL)
  return 1
end

return 1
`)

var successScript = redis.NewScript(`
redis.call('HSET', KEYS[1], 'state', 'closed', 'failures', '0', 'probe_until', '0', 'opened_at', '0')
redis.call('PEXPIRE', KEYS[1], ARGV[1])
return 1
`)

var failScript = redis.NewScript(`
local now = ARGV[1]
local threshold = tonumber(ARGV[2])
local stateTTL = ARGV[3]
local n = tonumber(redis.call('HINCRBY', KEYS[1], 'failures', 1))
local state = redis.call('HGET', KEYS[1], 'state')
if (not state) or state == '' then
  state = 'closed'
end
if state == 'half_open' or n >= threshold then
  redis.call('HSET', KEYS[1], 'state', 'open', 'opened_at', now, 'probe_until', '0')
end
redis.call('PEXPIRE', KEYS[1], stateTTL)
return n
`)
