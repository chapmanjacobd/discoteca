package server

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRateLimiterWindowAndCapacity(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	limiter := newRateLimiter(2, 2, func() time.Time { return now })

	for i := range 2 {
		if decision := limiter.allow("a"); !decision.Allowed {
			t.Fatalf("attempt %d should be allowed: %+v", i, decision)
		}
	}
	denied := limiter.allow("a")
	if denied.Allowed || denied.RetryAfter < 1 || denied.Remaining != 0 {
		t.Fatalf("third attempt should be rate limited: %+v", denied)
	}
	if decision := limiter.allow("b"); !decision.Allowed {
		t.Fatalf("second key should be allowed: %+v", decision)
	}
	if decision := limiter.allow("c"); decision.Allowed {
		t.Fatal("new key must not evict active rate limit buckets")
	}

	now = now.Add(time.Minute + time.Second)
	if decision := limiter.allow("c"); !decision.Allowed {
		t.Fatalf("expired buckets should be pruned for new key: %+v", decision)
	}
}

func TestFFmpegConcurrencySemaphore(t *testing.T) {
	cmd := &Server{MaxConcurrentFfmpeg: 1}
	release, err := cmd.acquireFFmpegSlot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, acquireErr := cmd.acquireFFmpegSlot(ctx); !errors.Is(acquireErr, context.DeadlineExceeded) {
		t.Fatalf("second slot acquisition error = %v, want deadline exceeded", acquireErr)
	}
	release()
	secondRelease, err := cmd.acquireFFmpegSlot(context.Background())
	if err != nil {
		t.Fatalf("slot should be available after release: %v", err)
	}
	secondRelease()
}
