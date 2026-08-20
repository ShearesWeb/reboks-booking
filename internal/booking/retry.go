package booking

import (
	"context"
	"log"
	"sync"
	"time"
)

// Retry policy: a shot that fails its wave attempt gets up to maxShotRetries
// more attempts, each preceded by exponential backoff (1s, 2s, 4s). Retries run
// on a small dedicated worker pool fed by a channel, so a retrying shot never
// occupies a wave goroutine and the backoff never stalls wave dispatch. The
// contested target date is the exception: it gets just ONE immediate
// (zero-backoff) retry rather than the full ladder — see
// maxRetriesFor/backoffFor below.
const (
	maxShotRetries   = 3
	retryWorkerCount = 2
)

// retryBackoffBase is the backoff unit (shrunk in tests).
var retryBackoffBase = time.Second

// retryBackoff returns the delay before retry n (1-based): 1s, 2s, 4s.
func retryBackoff(n int) time.Duration {
	return retryBackoffBase * time.Duration(1<<(n-1))
}

// retryItem is one queued re-attempt. retriesDone counts retries already
// consumed (0 = only the wave attempt has run).
type retryItem struct {
	sh          shot
	retriesDone int
}

// retryQueue drains failed shots through fire on retryWorkerCount workers.
// Each unresolved item holds one wg count from push until it terminally
// resolves (success, retries exhausted, or ctx cancelled), so Drain can block
// checkout until every retry has settled. The channel is buffered to the total
// shot count — a shot has at most one outstanding item, so sends never block.
type retryQueue struct {
	ch        chan retryItem
	wg        sync.WaitGroup
	fire      func(sh shot) bool // one attempt; true = resolved (added or nothing left to do)
	targetISO string             // contested date: one immediate (backoff-free) retry, then stop
}

// newRetryQueue starts the workers. capacity must be >= the total number of
// shots that can ever be pushed.
func newRetryQueue(ctx context.Context, capacity int, targetISO string, fire func(sh shot) bool) *retryQueue {
	q := &retryQueue{ch: make(chan retryItem, capacity), fire: fire, targetISO: targetISO}
	for i := 0; i < retryWorkerCount; i++ {
		go q.worker(ctx)
	}
	return q
}

// maxRetriesFor caps retries per date. The target date is the contested race and
// gets ZERO retries: a slot missed at fire was grabbed by a faster competitor,
// not window-flipping. Across 6 production fires the target-date retry resolved 0
// of ~250 attempts while its Drain blocked checkout ~11s — delaying the commit,
// costing slots to competitors, and (under a search snowball) aging the earliest
// cart items out before checkout. So skip it and check out right after the first
// wave. Older catch-up dates keep maxShotRetries — a retry there catches
// genuinely freed slots.
func (q *retryQueue) maxRetriesFor(sh shot) int {
	if sh.ISO == q.targetISO {
		return 0
	}
	return maxShotRetries
}

// backoffFor is 0 (immediate) on the target date — a contested slot is gone or
// freed NOW, not in 1s — and the 1/2/4s ladder on catch-up dates.
func (q *retryQueue) backoffFor(retriesDone int, sh shot) time.Duration {
	if sh.ISO == q.targetISO {
		return 0
	}
	return retryBackoff(retriesDone + 1)
}

// push schedules the next retry for sh after its backoff. retriesDone is the
// number of retries already consumed; callers push with 0 after a failed wave
// attempt.
func (q *retryQueue) push(sh shot, retriesDone int) {
	if retriesDone >= q.maxRetriesFor(sh) {
		return
	}
	q.wg.Add(1)
	time.AfterFunc(q.backoffFor(retriesDone, sh), func() {
		q.ch <- retryItem{sh: sh, retriesDone: retriesDone}
	})
}

func (q *retryQueue) worker(ctx context.Context) {
	for it := range q.ch {
		if ctx.Err() != nil {
			q.wg.Done() // cancelled: resolve without firing so Drain can return
			continue
		}
		done := it.retriesDone + 1
		if q.fire(it.sh) {
			log.Printf("  retry %d/%d %s %s: resolved", done, q.maxRetriesFor(it.sh), it.sh.Group.SubVenue, it.sh.ISO)
			q.wg.Done()
			continue
		}
		if done < q.maxRetriesFor(it.sh) {
			// Re-arm BEFORE releasing this item's count so wg never hits zero early.
			q.push(it.sh, done)
			q.wg.Done()
			continue
		}
		log.Printf("  retry %d/%d %s %s: exhausted", done, q.maxRetriesFor(it.sh), it.sh.Group.SubVenue, it.sh.ISO)
		q.wg.Done()
	}
}

// Drain blocks until every pushed item has terminally resolved, then stops the
// workers. Call exactly once, after the last possible push.
func (q *retryQueue) Drain() {
	q.wg.Wait()
	close(q.ch)
}
