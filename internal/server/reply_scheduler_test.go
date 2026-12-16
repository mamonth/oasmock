package server

import (
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mamonth/oasmock/internal/asyncapi"
	"github.com/mamonth/oasmock/internal/runtime"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

/*
Scenario: Reply scheduler preserves FIFO order across delayed and immediate writes
Given a delayed write followed by an immediate write
When both are submitted
Then the immediate write does not overtake the delayed one

Related spec scenarios: RS.ASP.14, RS.ASP.20
*/
func TestReplyScheduler_OrderedDelayedThenImmediate(t *testing.T) {
	t.Parallel()

	s := newReplyScheduler(8, nil)
	defer s.close()
	var mu sync.Mutex
	var order []int
	var firstDone time.Time
	start := time.Now()
	s.submit(80, func() {
		mu.Lock()
		order = append(order, 1)
		firstDone = time.Now()
		mu.Unlock()
	})
	s.submit(0, func() {
		mu.Lock()
		order = append(order, 2)
		mu.Unlock()
	})
	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(order) == 2
	}, time.Second, 5*time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []int{1, 2}, order)
	assert.GreaterOrEqual(t, firstDone.Sub(start), 60*time.Millisecond)
}

/*
Scenario: Closing a reply scheduler cancels pending delayed writes
Given a scheduler with a pending delayed write
When it is closed before the delay elapses
Then the write never runs

Related spec scenarios: RS.ASP.22
*/
func TestReplyScheduler_CloseCancelsPendingWrites(t *testing.T) {
	t.Parallel()

	s := newReplyScheduler(8, nil)
	var ran atomic.Bool
	s.submit(150, func() { ran.Store(true) })
	time.Sleep(20 * time.Millisecond)
	s.close()
	time.Sleep(200 * time.Millisecond)
	assert.False(t, ran.Load(), "pending delayed write must be cancelled on close")
	assert.False(t, s.submit(0, func() { ran.Store(true) }))
}

/*
Scenario: Reply scheduler queue overflow cancels pending writes and signals overflow
Given a scheduler with a small pending cap
When more writes than the cap are submitted
Then the overflow callback runs once, pending writes are cancelled, and further
submissions are rejected

Related spec scenarios: RS.ASP.23
*/
func TestReplyScheduler_OverflowClosesAndCancels(t *testing.T) {
	t.Parallel()

	var overflowed atomic.Int32
	var ran atomic.Bool
	s := newReplyScheduler(2, func() { overflowed.Add(1) })
	defer s.close()
	assert.True(t, s.submit(500, func() { ran.Store(true) }))
	assert.True(t, s.submit(500, func() { ran.Store(true) }))
	assert.False(t, s.submit(500, func() { ran.Store(true) }))
	assert.Equal(t, int32(1), overflowed.Load())
	assert.False(t, s.submit(0, func() { ran.Store(true) }))
	time.Sleep(600 * time.Millisecond)
	assert.False(t, ran.Load())
}

/*
Scenario: Dynamic example registry keys isolate protocol and channel
Given mappings for HTTP, WS and SignalR with identical method and path
When dynamic keys are computed
Then each protocol/channel mapping gets a distinct key while shapes stay stable

Related spec scenarios: RS.MAPI.69, RS.SHR.34
*/
func TestDynamicExampleKey_ProtocolIsolation(t *testing.T) {
	t.Parallel()

	httpMapping := &RouteMapping{Protocol: asyncapi.ProtocolHTTP, Method: http.MethodPost, ChiPattern: "/priceFeed"}
	wsMapping := &RouteMapping{Protocol: asyncapi.ProtocolWS, Method: http.MethodGet, ChiPattern: "/priceFeed"}
	signalrMapping := &RouteMapping{Protocol: asyncapi.ProtocolSignalR, Method: http.MethodGet, ChiPattern: "/priceFeed"}
	keys := map[string]bool{
		dynamicExampleKey(httpMapping):    true,
		dynamicExampleKey(wsMapping):      true,
		dynamicExampleKey(signalrMapping): true,
	}
	assert.Len(t, keys, 3, "protocols must not share dynamic example keys")
}

/*
Scenario: TTL sweep removes expired dynamic examples and their once markers
Given an expired once dynamic example in the registry
When the sweep runs
Then the example and its once marker are removed

Related spec scenarios: RS.MAPI.68
*/
func TestRegistry_SweepRemovesExpiredOnceMarker(t *testing.T) {
	t.Parallel()

	r := newExampleRegistry(false)
	ex := dynamicExample{onceID: "dynex-expired", once: true, ttl: 1, addedAt: time.Now().Add(-2 * time.Second)}
	r.addDynamic("ws GET /x", ex)
	r.markOnceUsed(ex.onceID)
	r.sweepExpired()
	r.dyMu.RLock()
	defer r.dyMu.RUnlock()
	assert.Empty(t, r.dynamicExamples["ws GET /x"])
	assert.False(t, r.onceExamples[ex.onceID])
}

/*
Scenario: Expired dynamic examples are ineligible and registry mutations are race-free
Given an expired dynamic example and concurrent add/select/delete/sweep calls
When selection and mutation run concurrently
Then expired examples are not selected and no data race occurs

Related spec scenarios: RS.MAPI.68, RS.MAPI.80
*/
func TestRegistry_ExpiredIneligibleAndConcurrentMutations(t *testing.T) {
	t.Parallel()

	r := newExampleRegistry(false)
	key := "ws GET /x"
	eval := runtime.NewEvaluator()
	r.addDynamic(key, dynamicExample{onceID: "dynex-expired", once: true, ttl: 1, addedAt: time.Now().Add(-2 * time.Second)})
	got, _ := r.selectDynamic(key, eval)
	assert.Nil(t, got, "expired example must not be selectable")

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(4)
		go func() { defer wg.Done(); r.addDynamic(key, dynamicExample{onceID: "dyn", addedAt: time.Now()}) }()
		go func() { defer wg.Done(); _, _ = r.selectDynamic(key, eval) }()
		go func() { defer wg.Done(); _ = r.removeDynamic("dyn") }()
		go func() { defer wg.Done(); r.sweepExpired() }()
	}
	wg.Wait()
}

/*
Scenario: Reply scheduler runs delayed drop actions in match order and cancels them
Given a scheduler with a delayed action followed by a write
When the scheduler executes or closes before the delay
Then the action is ordered with writes and cancelled on close

Related spec scenarios: RS.ASP.28
*/
func TestReplyScheduler_SubmitActionOrderedAndCancelled(t *testing.T) {
	t.Parallel()

	s := newReplyScheduler(8, nil)
	var mu sync.Mutex
	var order []int
	s.submitAction(60, func() {
		mu.Lock()
		order = append(order, 1)
		mu.Unlock()
	})
	s.submit(0, func() {
		mu.Lock()
		order = append(order, 2)
		mu.Unlock()
	})
	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(order) == 2
	}, time.Second, 5*time.Millisecond)
	mu.Lock()
	assert.Equal(t, []int{1, 2}, order)
	mu.Unlock()
	s.close()

	var cancelled atomic.Bool
	cancelledScheduler := newReplyScheduler(8, nil)
	cancelledScheduler.submitAction(150, func() { cancelled.Store(true) })
	time.Sleep(20 * time.Millisecond)
	cancelledScheduler.close()
	time.Sleep(180 * time.Millisecond)
	assert.False(t, cancelled.Load())
}
