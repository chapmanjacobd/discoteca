package server

import (
	"context"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chapmanjacobd/discoteca/internal/logging"
)

const (
	defaultMaxRateLimitEntries = 10000
	rateLimitWindow            = time.Minute
)

type rateBucket struct {
	count    int
	reset    time.Time
	lastSeen time.Time
}

type rateLimitDecision struct {
	Allowed    bool
	Remaining  int
	RetryAfter int
}

type rateLimiter struct {
	mu         sync.Mutex
	limit      int
	window     time.Duration
	maxEntries int
	entries    map[string]*rateBucket
	now        func() time.Time
}

func newRateLimiter(limit, maxEntries int, now func() time.Time) *rateLimiter {
	if limit <= 0 {
		return nil
	}
	if maxEntries <= 0 {
		maxEntries = defaultMaxRateLimitEntries
	}
	if now == nil {
		now = time.Now
	}
	return &rateLimiter{
		limit:      limit,
		window:     rateLimitWindow,
		maxEntries: maxEntries,
		entries:    make(map[string]*rateBucket),
		now:        now,
	}
}

func (l *rateLimiter) pruneExpired(now time.Time) {
	for key, bucket := range l.entries {
		if !now.Before(bucket.reset) {
			delete(l.entries, key)
		}
	}
}

func (l *rateLimiter) allow(key string) rateLimitDecision {
	if l == nil {
		return rateLimitDecision{Allowed: true, Remaining: math.MaxInt}
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	bucket, ok := l.entries[key]
	if ok && !now.Before(bucket.reset) {
		bucket.count = 0
		bucket.reset = time.Time{}
	}
	if !ok || bucket.count == 0 && bucket.reset.IsZero() {
		if len(l.entries) >= l.maxEntries {
			l.pruneExpired(now)
		}
		if len(l.entries) >= l.maxEntries {
			return rateLimitDecision{Allowed: false, RetryAfter: 1}
		}
		bucket = &rateBucket{reset: now.Add(l.window)}
		l.entries[key] = bucket
	}
	bucket.lastSeen = now
	if bucket.count >= l.limit {
		retryAfter := max(1, int(math.Ceil(bucket.reset.Sub(now).Seconds())))
		return rateLimitDecision{Allowed: false, RetryAfter: retryAfter}
	}
	bucket.count++
	return rateLimitDecision{Allowed: true, Remaining: l.limit - bucket.count}
}

func (c *Server) initRateLimiters() {
	c.limitersOnce.Do(func() {
		c.browseLimiter = newRateLimiter(c.RateLimitPerMinute, defaultMaxRateLimitEntries, nil)
		c.streamLimiter = newRateLimiter(c.StreamRateLimitPerMinute, defaultMaxRateLimitEntries, nil)
		c.healthLimiter = newRateLimiter(c.HealthRateLimitPerMinute, defaultMaxRateLimitEntries, nil)
	})
}

func hasPathSegment(path, marker string) bool {
	return strings.Contains(path, marker)
}

func (c *Server) limiterForPath(path string) *rateLimiter {
	if hasPathSegment(path, "/health") && strings.HasSuffix(path, "/health") {
		return c.healthLimiter
	}
	for _, marker := range []string{
		"/api/raw", "/api/hls/", "/api/subtitles", "/api/thumbnail",
		"/api/rsvp", "/api/epub/", "/api/zim/",
	} {
		if hasPathSegment(path, marker) {
			return c.streamLimiter
		}
	}
	return c.browseLimiter
}

func (c *Server) clientIP(r *http.Request) string {
	if c.BehindProxy && c.TrustedProxy {
		if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
			first := strings.TrimSpace(strings.Split(forwarded, ",")[0])
			if first != "" {
				return first
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	if r.RemoteAddr == "" {
		return "unknown"
	}
	return r.RemoteAddr
}

func (c *Server) applyRateLimit(w http.ResponseWriter, r *http.Request) bool {
	c.initRateLimiters()
	limiter := c.limiterForPath(r.URL.Path)
	if limiter == nil {
		return true
	}
	decision := limiter.allow(c.clientIP(r))
	if decision.Allowed {
		if decision.Remaining != math.MaxInt {
			w.Header().Set("X-Ratelimit-Limit", strconv.Itoa(limiter.limit))
			w.Header().Set("X-Ratelimit-Remaining", strconv.Itoa(decision.Remaining))
		}
		return true
	}
	retryAfter := max(1, decision.RetryAfter)
	w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
	w.Header().Set("X-Ratelimit-Limit", strconv.Itoa(limiter.limit))
	w.Header().Set("X-Ratelimit-Remaining", "0")
	logging.Log.Warn("Rate limit exceeded", "ip", c.clientIP(r), "path", r.URL.Path)
	writeMiddlewareError(w, r, http.StatusTooManyRequests, "Rate Limit Exceeded - Too Many Requests")
	return false
}

func (c *Server) ffmpegSemaphore() chan struct{} {
	c.ffmpegSemOnce.Do(func() {
		if c.MaxConcurrentFfmpeg > 0 {
			c.ffmpegSem = make(chan struct{}, c.MaxConcurrentFfmpeg)
		}
	})
	return c.ffmpegSem
}

func (c *Server) acquireFFmpegSlot(ctx context.Context) (func(), error) {
	sem := c.ffmpegSemaphore()
	if sem == nil {
		return func() {}, nil
	}
	select {
	case sem <- struct{}{}:
		return func() { <-sem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
