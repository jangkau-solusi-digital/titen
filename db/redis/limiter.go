package titenredis

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/resilience/ratelimit"
)

// neverInterval is the emission interval of a limit with a non-positive rate: effectively "never".
const neverInterval = 365 * 24 * time.Hour

// gcra is a generic cell rate algorithm (token bucket) in one atomic script. It stores the bucket's "theoretical
// arrival time" (TAT). A TAT more than one burst window ahead of now can't happen with a steady clock, only when
// the server clock stepped backwards (NTP, VM time sync); the bucket then starts fresh instead of blocking clients
// for the size of the step. Works on Redis 7+ and Valkey.
//
// KEYS[1] = bucket key; ARGV[1] = seconds between events; ARGV[2] = burst window in seconds.
// Returns {allowed (0/1), remaining, retry-after seconds as a string}.
var gcra = redis.NewScript(`
local emission = tonumber(ARGV[1])
local burst_window = tonumber(ARGV[2])

local t = redis.call("TIME")
local now = (t[1] - 1483228800) + t[2] / 1000000

local tat = tonumber(redis.call("GET", KEYS[1])) or now
if tat > now + burst_window then
  tat = now
end
tat = math.max(tat, now)

local new_tat = tat + emission
local allow_at = new_tat - burst_window
if now < allow_at then
  return {0, 0, tostring(allow_at - now)}
end

redis.call("SET", KEYS[1], tostring(new_tat), "PX", math.ceil((new_tat - now) * 1000) + 1)

return {1, math.floor((now - allow_at) / emission), "0"}
`)

var _ ratelimit.Limiter = (*Limiter)(nil)

// Limiter is a distributed ratelimit.Limiter backed by Redis or Valkey: one atomic script per decision, shared by
// every replica that uses the same server.
type Limiter struct {
	rdb         redis.Scripter
	prefix      string
	emission    string // seconds between events, formatted for the script
	burstWindow string // emission × burst, formatted for the script
}

// NewLimiter returns a limiter applying limit to every key, stored in rdb. Pass it to server.WithRateLimiter
// or client.WithRateLimiter.
func NewLimiter(rdb redis.Scripter, limit ratelimit.Limit, opts ...LimiterOption) *Limiter {
	cfg := limiterConfig{prefix: DefaultKeyPrefix}
	for _, o := range opts {
		o(&cfg)
	}

	emission, window := gcraParams(limit)

	return &Limiter{
		rdb:         rdb,
		prefix:      cfg.prefix,
		emission:    strconv.FormatFloat(emission.Seconds(), 'f', -1, 64),
		burstWindow: strconv.FormatFloat(window.Seconds(), 'f', -1, 64),
	}
}

// Allow implements ratelimit.Limiter. An error means Redis couldn't be asked; callers decide whether to fail open.
func (l *Limiter) Allow(ctx context.Context, key string) (ratelimit.Result, error) {
	vals, err := gcra.Run(ctx, l.rdb, []string{l.prefix + key}, l.emission, l.burstWindow).Slice()
	if err != nil {
		return ratelimit.Result{}, errs.Wrap(err, "titenredis: rate limit")
	}

	return parseGCRA(vals)
}

// gcraParams turns "Rate events per second, bursts of Burst" into the script's emission interval and burst window.
func gcraParams(l ratelimit.Limit) (emission, window time.Duration) {
	burst := max(l.Burst, 1)
	if l.Rate <= 0 {
		return neverInterval, neverInterval
	}

	emission = time.Duration(float64(time.Second) / l.Rate)

	return emission, emission * time.Duration(burst)
}

// parseGCRA converts the script's reply into a ratelimit.Result.
func parseGCRA(vals []any) (ratelimit.Result, error) {
	if len(vals) != 3 {
		return ratelimit.Result{}, errs.New(errs.Internal, fmt.Sprintf("titenredis: rate limit: unexpected reply %v", vals))
	}

	allowed, _ := vals[0].(int64)
	remaining, _ := vals[1].(int64)
	retryText, _ := vals[2].(string)

	retry, err := strconv.ParseFloat(retryText, 64)
	if err != nil {
		return ratelimit.Result{}, errs.Wrap(err, "titenredis: rate limit: retry-after %q", retryText)
	}

	res := ratelimit.Result{Allowed: allowed == 1, Remaining: int(remaining)}
	if !res.Allowed {
		res.RetryAfter = max(time.Duration(retry*float64(time.Second)), time.Millisecond)
	}

	return res, nil
}
