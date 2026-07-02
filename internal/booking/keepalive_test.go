package booking

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestStartKeepalive_ticksThenStops(t *testing.T) {
	var hits int32
	ctx, cancel := context.WithCancel(context.Background())
	stop := startKeepalive(ctx, 0, func() { atomic.AddInt32(&hits, 1) })
	time.Sleep(120 * time.Millisecond)
	stop()
	cancel()

	if atomic.LoadInt32(&hits) < 1 {
		t.Fatalf("keepalive never ticked (hits=%d)", atomic.LoadInt32(&hits))
	}
	after := atomic.LoadInt32(&hits)
	time.Sleep(120 * time.Millisecond)
	if atomic.LoadInt32(&hits) != after {
		t.Fatal("keepalive kept ticking after stop()")
	}
	// stop() is idempotent.
	stop()
}
