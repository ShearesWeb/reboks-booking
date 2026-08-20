package booking

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fastBackoff shrinks the retry backoff for tests and restores it afterwards.
func fastBackoff(t *testing.T) {
	t.Helper()
	old := retryBackoffBase
	retryBackoffBase = time.Millisecond
	t.Cleanup(func() { retryBackoffBase = old })
}

func TestRetryQueue_succeedsOnSecondAttempt(t *testing.T) {
	fastBackoff(t)
	var attempts int32
	q := newRetryQueue(context.Background(), 4, "", func(sh shot) bool { // "" targetISO: not the contested date, full catch-up policy applies
		return atomic.AddInt32(&attempts, 1) >= 2
	})
	q.push(shot{ISO: "2026-09-01"}, 0)
	q.Drain()
	if got := atomic.LoadInt32(&attempts); got != 2 {
		t.Fatalf("attempts = %d, want 2 (fail once, succeed on retry 2)", got)
	}
}

func TestRetryQueue_exhaustsAtMaxRetries(t *testing.T) {
	fastBackoff(t)
	var attempts int32
	q := newRetryQueue(context.Background(), 4, "", func(sh shot) bool { // "" targetISO: not the contested date, full catch-up policy applies
		atomic.AddInt32(&attempts, 1)
		return false
	})
	q.push(shot{ISO: "2026-09-01"}, 0)
	q.Drain()
	if got := atomic.LoadInt32(&attempts); got != maxShotRetries {
		t.Fatalf("attempts = %d, want %d (retry cap)", got, maxShotRetries)
	}
}

// TestRetryQueue_targetDateGetsNoRetry pins the contested-date policy: a shot on
// the target date is NOT re-fired (the wave already tried it once and lost the
// race). Across 6 production fires the target-date retry resolved 0 of ~250
// attempts while blocking checkout ~11s, so it is skipped entirely; Drain must
// return immediately without re-firing.
func TestRetryQueue_targetDateGetsNoRetry(t *testing.T) {
	fastBackoff(t)
	var attempts int32
	q := newRetryQueue(context.Background(), 4, "2026-10-14", func(sh shot) bool {
		atomic.AddInt32(&attempts, 1)
		return false // always fails
	})
	q.push(shot{ISO: "2026-10-14"}, 0) // the contested target date
	q.Drain()                          // must return immediately — nothing queued
	if got := atomic.LoadInt32(&attempts); got != 0 {
		t.Fatalf("target-date shot re-fired %d time(s), want 0 (retry skipped)", got)
	}
}

func TestRetryQueue_doesNotBlockPusher(t *testing.T) {
	fastBackoff(t)
	// A slow retry must not block push: the wave path only enqueues.
	block := make(chan struct{})
	q := newRetryQueue(context.Background(), 8, "", func(sh shot) bool { // "" targetISO: not the contested date, full catch-up policy applies
		<-block
		return true
	})
	done := make(chan struct{})
	go func() {
		for i := 0; i < 8; i++ {
			q.push(shot{ISO: "2026-09-01"}, 0)
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("push blocked on a busy retry worker")
	}
	close(block)
	q.Drain()
}

func TestRetryQueue_boundedWorkerConcurrency(t *testing.T) {
	fastBackoff(t)
	var cur, peak int32
	var mu sync.Mutex
	q := newRetryQueue(context.Background(), 16, "", func(sh shot) bool { // "" targetISO: not the contested date, full catch-up policy applies
		n := atomic.AddInt32(&cur, 1)
		mu.Lock()
		if n > peak {
			peak = n
		}
		mu.Unlock()
		time.Sleep(5 * time.Millisecond)
		atomic.AddInt32(&cur, -1)
		return true
	})
	for i := 0; i < 16; i++ {
		q.push(shot{ISO: "2026-09-01"}, 0)
	}
	q.Drain()
	mu.Lock()
	defer mu.Unlock()
	if peak > retryWorkerCount {
		t.Fatalf("peak concurrent retries = %d, want <= %d", peak, retryWorkerCount)
	}
}

func TestRetryQueue_cancelledContextResolvesWithoutFiring(t *testing.T) {
	fastBackoff(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var attempts int32
	q := newRetryQueue(ctx, 4, "", func(sh shot) bool { // "" targetISO: not the contested date, full catch-up policy applies
		atomic.AddInt32(&attempts, 1)
		return false
	})
	q.push(shot{ISO: "2026-09-01"}, 0)
	q.Drain() // must not hang
	if got := atomic.LoadInt32(&attempts); got != 0 {
		t.Fatalf("attempts = %d, want 0 after cancel", got)
	}
}

func TestRetryBackoffDoubles(t *testing.T) {
	if retryBackoff(1) != retryBackoffBase || retryBackoff(2) != 2*retryBackoffBase || retryBackoff(3) != 4*retryBackoffBase {
		t.Fatalf("backoff = %v/%v/%v, want 1x/2x/4x base",
			retryBackoff(1), retryBackoff(2), retryBackoff(3))
	}
}
