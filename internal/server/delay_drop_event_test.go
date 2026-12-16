package server

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/mamonth/oasmock/internal/eventbus"
	"github.com/mamonth/oasmock/internal/loader"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newDelayDelivery(global time.Duration) (*messageDelivery, *atomic.Int64) {
	var pushed atomic.Int64
	delivery := newMessageDelivery(&stubMessageRenderer{}, &stubConsumerBus{
		wsPush: func(ConsumerInfo, []byte) { pushed.Add(1) },
	}, false)
	delivery.globalDelay = global
	return delivery, &pushed
}

func eventSubForTest() eventbus.ChannelSubscription {
	return eventbus.ChannelSubscription{
		Address: "/alerts",
		Event:   "orderCreated",
		Messages: []*eventbus.MessageDeliverable{{
			Spec: &loader.MessageSpec{
				Name:     "alertMsg",
				Examples: []*loader.MessageExampleSpec{loaderExampleSpecForTest(map[string]any{"msg": "hi"}, nil)},
			},
		}},
	}
}

/*
Scenario: Global delay applies to event pushes and is overridden locally
Given a message delivery with a global delay and event/periodic emissions
When an emission has no local delay, explicit zero, or a positive local delay
Then the effective delay follows local-when-present else global

Related spec scenarios: RS.EVT.27, RS.EVT.28
*/
func TestMessageDelivery_GlobalDelayAndLocalOverride(t *testing.T) {
	t.Parallel()

	delivery, pushed := newDelayDelivery(100 * time.Millisecond)
	sub := eventSubForTest()

	start := time.Now()
	delivery.deliver(sub, map[string]any{"tag": "global"})
	elapsed, ok := waitForPush(t, pushed, start)
	require.True(t, ok)
	assert.GreaterOrEqual(t, elapsed, 75*time.Millisecond, "global delay must delay emission without a local delay")

	pushed.Store(0)
	sub.HasDelay = true
	sub.Delay = 0
	start = time.Now()
	delivery.deliver(sub, map[string]any{"tag": "zero"})
	elapsed, ok = waitForPush(t, pushed, start)
	require.True(t, ok)
	assert.Less(t, elapsed, 80*time.Millisecond, "explicit local zero must cancel global delay")

	delivery.globalDelay = 250 * time.Millisecond
	pushed.Store(0)
	sub.HasDelay = true
	sub.Delay = 50
	start = time.Now()
	delivery.deliver(sub, map[string]any{"tag": "local"})
	elapsed, ok = waitForPush(t, pushed, start)
	require.True(t, ok)
	assert.GreaterOrEqual(t, elapsed, 35*time.Millisecond)
	assert.Less(t, elapsed, 190*time.Millisecond, "local delay must replace global delay")

	// Periodic emission uses the same effective-delay policy.
	delivery.globalDelay = 80 * time.Millisecond
	pushed.Store(0)
	start = time.Now()
	delivery.deliverPeriodic("/alerts", "", loaderExampleSpecForTest(map[string]any{"periodic": true}, nil), "event:interval:/alerts", 0, false)
	elapsed, ok = waitForPush(t, pushed, start)
	require.True(t, ok)
	assert.GreaterOrEqual(t, elapsed, 60*time.Millisecond)

	pushed.Store(0)
	start = time.Now()
	delivery.deliverPeriodic("/alerts", "", loaderExampleSpecForTest(map[string]any{"periodic": true}, nil), "event:interval:/alerts", 0, true)
	elapsed, ok = waitForPush(t, pushed, start)
	require.True(t, ok)
	assert.Less(t, elapsed, 60*time.Millisecond, "local zero periodic delay must override global")
}

/*
Scenario: Management delivery suppresses the global base but keeps local and request delays
Given a message delivery with a global delay base
When deliverManagement is called with no local delay, a local delay, and a request delay
Then the global base is ignored while local and request delays apply and history records the wait

Related spec scenarios: RS.AMG.33, RS.EVT.27, RS.EVT.28, RS.MAPI.89
*/
func TestMessageDelivery_DeliverManagementDelayPolicy(t *testing.T) {
	t.Parallel()

	var pushed atomic.Int64
	bus := &stubConsumerBus{
		candidates: []ConsumerInfo{{ConnectionID: "c1", Channel: "/alerts", Protocol: "ws"}},
		wsPush:     func(ConsumerInfo, []byte) { pushed.Add(1) },
	}
	delivery := newMessageDelivery(&stubMessageRenderer{}, bus, false)
	delivery.globalDelay = 200 * time.Millisecond
	var recorded atomic.Int64
	delivery.setOutboundRecorder(func(protocol, address string, payload []byte, delayMs ...int) {
		if len(delayMs) > 0 {
			recorded.Store(int64(delayMs[0]))
		}
	})
	sub := eventSubForTest()

	start := time.Now()
	delivery.deliverManagement(sub, map[string]any{"tag": "immediate"}, 0)
	elapsed, ok := waitForPush(t, &pushed, start)
	require.True(t, ok)
	assert.Less(t, elapsed, 100*time.Millisecond, "management delivery must ignore global delay")
	assert.Zero(t, recorded.Load(), "no delay should be recorded for an immediate delivery")

	pushed.Store(0)
	recorded.Store(0)
	sub.HasDelay = true
	sub.Delay = 0
	start = time.Now()
	delivery.deliverManagement(sub, map[string]any{"tag": "request"}, 80)
	elapsed, ok = waitForPush(t, &pushed, start)
	require.True(t, ok)
	assert.GreaterOrEqual(t, elapsed, 60*time.Millisecond, "request delay must be honored")
	assert.Less(t, elapsed, 180*time.Millisecond, "global base must not be added to request delay")
	assert.Equal(t, int64(80), recorded.Load(), "recorded delay must include request delay")

	pushed.Store(0)
	recorded.Store(0)
	sub.HasDelay = true
	sub.Delay = 50
	start = time.Now()
	delivery.deliverManagement(sub, map[string]any{"tag": "local"}, 0)
	elapsed, ok = waitForPush(t, &pushed, start)
	require.True(t, ok)
	assert.GreaterOrEqual(t, elapsed, 35*time.Millisecond, "local x-mock-delay must still apply")
	assert.Less(t, elapsed, 130*time.Millisecond, "local delay must replace global base")
	assert.Equal(t, int64(50), recorded.Load())
}

/*
Scenario: Shutdown cancels a pending global-delay emission
Given an emission waiting on the global delay
When the delivery engine shuts down before the delay elapses
Then no message is delivered after shutdown

Related spec scenarios: RS.EVT.29
*/
func TestMessageDelivery_ShutdownCancelsGlobalDelay(t *testing.T) {
	t.Parallel()

	delivery, pushed := newDelayDelivery(500 * time.Millisecond)
	sub := eventSubForTest()
	delivery.deliver(sub, map[string]any{"tag": "shutdown"})
	time.Sleep(30 * time.Millisecond)
	delivery.shutdown()
	time.Sleep(600 * time.Millisecond)
	assert.Zero(t, pushed.Load(), "no emission may be delivered after shutdown")
}
