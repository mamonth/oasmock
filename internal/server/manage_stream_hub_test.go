package server

import (
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

/*
Scenario: The event hub advances the global sequence even without subscribers
Given a management stream hub with no subscribers
When domain events are published and a history-only sequence is allocated
Then every call receives a unique increasing sequence number

Related spec scenarios: RS.AMG.53
*/
func TestManageStreamHub_SequenceAdvancesWithoutSubscribers(t *testing.T) {
	t.Parallel()

	ms := newManageStream(false)
	first := ms.publish(manageEnvelope{Type: "event", Event: &manageEventEnvelope{Name: "a"}})
	second := ms.publish(manageEnvelope{Type: "push", Push: &managePushEnvelope{Channel: "/c"}})
	allocated := ms.allocateSeq()

	assert.Equal(t, uint64(1), first)
	assert.Equal(t, uint64(2), second)
	assert.Equal(t, uint64(3), allocated)
}

/*
Scenario: Concurrent publishers deliver envelopes in global sequence order
Given a management stream hub with a subscriber and many concurrent publishers
When all goroutines publish domain events simultaneously
Then the subscriber receives frames in strictly increasing sequence order with no duplicates

Related spec scenarios: RS.AMG.54, RS.AMG.53
*/
func TestManageStreamHub_ConcurrentPublishPreservesSeqOrder(t *testing.T) {
	t.Parallel()

	ms := newManageStream(false)
	ms.queueCap = 512
	frames := make(chan []byte, 256)
	writer := &wsWriter{writeHook: func(messageType int, data []byte) {
		if messageType == websocket.TextMessage {
			frames <- append([]byte(nil), data...)
		}
	}}
	ms.add(writer, streamFilter{})
	defer ms.remove(writer)

	const publishers = 40
	const perPublisher = 4
	var wg sync.WaitGroup
	for i := 0; i < publishers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < perPublisher; j++ {
				ms.publish(manageEnvelope{Type: "event", Event: &manageEventEnvelope{Name: "e"}})
			}
		}(i)
	}
	wg.Wait()

	// First frame is the subscribed control frame; skip it.
	deadline := time.After(3 * time.Second)
	var subscribed manageEnvelope
	select {
	case raw := <-frames:
		require.NoError(t, json.Unmarshal(raw, &subscribed))
		assert.Equal(t, "subscribed", subscribed.Type)
		assert.Zero(t, subscribed.Seq)
	case <-deadline:
		t.Fatal("subscribed frame not delivered")
	}

	total := publishers * perPublisher
	seqs := make([]uint64, 0, total)
	for len(seqs) < total {
		select {
		case raw := <-frames:
			var env manageEnvelope
			require.NoError(t, json.Unmarshal(raw, &env))
			seqs = append(seqs, env.Seq)
		case <-deadline:
			t.Fatalf("timed out after %d/%d frames", len(seqs), total)
		}
	}
	for i := 1; i < len(seqs); i++ {
		assert.Greater(t, seqs[i], seqs[i-1], "delivered order must match sequence order at %d", i)
	}
	assert.Equal(t, uint64(total), seqs[len(seqs)-1], "sequence values must be dense for this publisher set")
}

/*
Scenario: A slow subscriber overflow closes it with 1013 without blocking publishers or other subscribers
Given a hub with a small queue, a blocked subscriber writer, and a fast subscriber
When enough events are published to overflow the slow subscriber queue
Then the publisher returns without blocking, the slow subscriber is closed with close code 1013, and the fast subscriber keeps receiving

Related spec scenarios: RS.AMG.47
*/
//nolint:gocyclo // slow/fast subscriber overflow and close-code assertion matrix
func TestManageStreamHub_OverflowClosesSubscriberWith1013(t *testing.T) {
	t.Parallel()

	ms := newManageStream(false)
	ms.queueCap = 1
	started := make(chan struct{})
	release := make(chan struct{})
	closeFrames := make(chan []byte, 2)
	slowWriter := &wsWriter{writeHook: func(messageType int, data []byte) {
		if messageType == websocket.CloseMessage {
			closeFrames <- append([]byte(nil), data...)
			return
		}
		if messageType == websocket.TextMessage {
			select {
			case <-started:
			default:
				close(started)
			}
			<-release
		}
	}}
	ms.add(slowWriter, streamFilter{})

	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("slow writer did not start consuming the subscribed frame")
	}

	fastFrames := make(chan []byte, 16)
	fastWriter := &wsWriter{writeHook: func(messageType int, data []byte) {
		if messageType == websocket.TextMessage {
			fastFrames <- append([]byte(nil), data...)
		}
	}}
	// Insert a fast subscriber with a large queue directly so it cannot
	// overflow while the slow subscriber is blocked.
	fastSub := newManageStreamSub(fastWriter, streamFilter{}, 64)
	ms.mu.Lock()
	ms.subs[fastWriter] = fastSub
	ms.mu.Unlock()
	defer ms.remove(fastWriter)

	start := time.Now()
	ms.publish(manageEnvelope{Type: "event", Event: &manageEventEnvelope{Name: "one"}})
	ms.publish(manageEnvelope{Type: "event", Event: &manageEventEnvelope{Name: "two"}})
	elapsed := time.Since(start)
	assert.Less(t, elapsed, 500*time.Millisecond, "overflow must not block the publisher")

	close(release)

	select {
	case raw := <-closeFrames:
		require.GreaterOrEqual(t, len(raw), 2)
		code := int(binary.BigEndian.Uint16(raw[:2]))
		assert.Equal(t, websocket.CloseTryAgainLater, code)
	case <-time.After(2 * time.Second):
		t.Fatal("overflowed subscriber was not closed")
	}

	select {
	case raw := <-fastFrames:
		if strings.Contains(string(raw), `"subscribed"`) {
			raw = <-fastFrames
		}
		assert.Contains(t, string(raw), `"seq":1`)
	case <-time.After(2 * time.Second):
		t.Fatal("fast subscriber did not receive events while slow subscriber overflowed")
	}
}

/*
Scenario: Envelope JSON preserves the existing wire shape and adds seq and new payloads
Given domain envelopes and the subscribed control frame
When they are marshaled to JSON
Then domain envelopes carry seq, subscribed omits it, and new request/response/example/consumer fields are present

Related spec scenarios: RS.AMG.35, RS.AMG.53, RS.AMG.37, RS.AMG.39, RS.AMG.42, RS.AMG.44
*/
func TestManageEnvelope_JSONShape(t *testing.T) {
	t.Parallel()

	subscribed, err := json.Marshal(manageEnvelope{Type: "subscribed", TS: 10})
	require.NoError(t, err)
	var sub map[string]any
	require.NoError(t, json.Unmarshal(subscribed, &sub))
	assert.Equal(t, "subscribed", sub["type"])
	assert.NotContains(t, sub, "seq")

	env := manageEnvelope{
		Type: "request",
		Seq:  7,
		TS:   10,
		Request: &manageRequestEnvelope{
			Action: "accepted", RequestID: "r1", Protocol: "http", Method: "POST",
			Path: "/orders", ResolvedPath: "/orders", Query: "v=1",
			Headers: map[string]string{"X-A": "1"}, Body: map[string]any{"a": 1}, RawBody: `{"a":1}`,
		},
		Response: &manageResponseEnvelope{
			Action: "sent", RequestID: "r1", StatusCode: 201,
			Headers: map[string]string{"X-B": "2"}, Body: map[string]any{"ok": true}, RawBody: `{"ok":true}`, DurationMs: 5, DelayMs: 2,
		},
		Example: &manageExampleEnvelope{
			Action: "picked", ExampleID: "ex1", Route: "/orders", Protocol: "http", Once: true, Consumed: true, RequestID: "r1",
		},
		Consumer: &manageConsumerEnvelope{
			Action: "disconnected", ConnectionID: "c1", Channel: "/alerts", Protocol: "signalr",
			Path: "/hub", Query: map[string][]string{"x": {"1"}}, Headers: map[string][]string{"x-a": {"1"}},
			Streams: []map[string]string{{"streamId": "s1"}}, CloseCode: 4001, CloseReason: "bye",
		},
	}
	raw, err := json.Marshal(env)
	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))
	assert.EqualValues(t, 7, decoded["seq"])

	request := decoded["request"].(map[string]any)
	for _, key := range []string{"action", "requestId", "protocol", "method", "path", "resolvedPath", "query", "headers", "body", "rawBody"} {
		assert.Contains(t, request, key)
	}
	response := decoded["response"].(map[string]any)
	for _, key := range []string{"action", "requestId", "statusCode", "headers", "body", "rawBody", "durationMs", "delayMs"} {
		assert.Contains(t, response, key)
	}
	assert.NotContains(t, response, "path")
	assert.NotContains(t, response, "method")
	example := decoded["example"].(map[string]any)
	for _, key := range []string{"action", "exampleId", "route", "protocol", "once", "consumed", "requestId"} {
		assert.Contains(t, example, key)
	}
	consumer := decoded["consumer"].(map[string]any)
	for _, key := range []string{"action", "connectionId", "channel", "protocol", "path", "query", "headers", "streams", "closeCode", "closeReason"} {
		assert.Contains(t, consumer, key)
	}
}

/*
Scenario: A live subscriber receives subscribed first and no replayed events
Given a server where an event fires before a client subscribes
When the client connects to /_mock/stream and another event fires afterwards
Then the first frame is subscribed without seq, the earlier event is not replayed, and the later event follows with a seq

Related spec scenarios: RS.AMG.35, RS.AMG.36, RS.AMG.53
*/
func TestManageStream_SubscribedFirstAndNoReplay(t *testing.T) {
	t.Parallel()

	srv := newPushServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	// Fire an event before any subscriber exists.
	resp, err := http.Post(ts.URL+"/_mock/events", "application/json", strings.NewReader(`{"name":"before","payload":{}}`))
	require.NoError(t, err)
	_ = resp.Body.Close()

	stream := dialManageStream(t, ts.URL, "")
	defer stream.Close() //nolint:errcheck
	_ = stream.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, firstRaw, err := stream.ReadMessage()
	require.NoError(t, err)
	var first map[string]any
	require.NoError(t, json.Unmarshal(firstRaw, &first))
	assert.Equal(t, "subscribed", first["type"])
	assert.NotContains(t, first, "seq")

	// Fire an event after subscription.
	resp, err = http.Post(ts.URL+"/_mock/events", "application/json", strings.NewReader(`{"name":"after","payload":{}}`))
	require.NoError(t, err)
	_ = resp.Body.Close()

	var gotEvent bool
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		_ = stream.SetReadDeadline(deadline)
		_, raw, rerr := stream.ReadMessage()
		require.NoError(t, rerr)
		var env manageEnvelope
		require.NoError(t, json.Unmarshal(raw, &env))
		if env.Type == "event" && env.Event != nil {
			assert.Equal(t, "after", env.Event.Name, "event fired before subscription must not be replayed")
			assert.Greater(t, env.Seq, uint64(0))
			gotEvent = true
			break
		}
	}
	assert.True(t, gotEvent)
	assert.Greater(t, atomic.LoadUint64(&srv.manageStream.seq), uint64(1))
}
