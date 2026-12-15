package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mamonth/oasmock/internal/asyncapi"
	"github.com/mamonth/oasmock/internal/loader"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newSignalRReplyServer(t *testing.T) *Server {
	t.Helper()
	doc, err := asyncapi.Parse([]byte(signalRIntegrationDoc))
	require.NoError(t, err)
	srv, err := New(Config{HistorySize: DefaultHistorySize, EnableControlAPI: true}, []loader.SchemaInfo{{
		Kind:  loader.KindAsyncAPI,
		Async: doc,
	}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	return srv
}

func signalRInvocationFrame(invocationID, target string, args ...any) []byte {
	data, _ := json.Marshal(map[string]any{
		"type":         1,
		"invocationId": invocationID,
		"target":       target,
		"arguments":    args,
	})
	return append(data, recordSeparator)
}

func signalRStreamFrame(invocationID, channelID string, args ...any) []byte {
	data, _ := json.Marshal(map[string]any{
		"type":         4,
		"invocationId": invocationID,
		"target":       channelID,
		"arguments":    args,
	})
	return append(data, recordSeparator)
}

/*
Scenario: Dynamic reply overrides SignalR Invocation completion
Given a SignalR hub channel with a dynamic reply matching invocation arguments
When a client sends an Invocation for an operation mapped to that channel
Then the Completion result carries the dynamic reply payload

Related spec scenarios: RS.SHR.29
*/
func TestSignalRDynamicReply_InvocationOverride(t *testing.T) {
	t.Parallel()

	srv := newSignalRReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck
	registerReplyExample(t, ts.URL, `{"protocol":"signalr","channel":"/priceFeed","conditions":{"{$message.payload.kind}":"invoke"},"response":{"code":200,"body":{"dynamic":"invocation"}}}`)

	conn := dialSignalRHub(t, ts.URL, "/hub")
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, signalRInvocationFrame("i1", "getStatus", map[string]any{"kind": "invoke"})))
	env := readSignalRFrame(t, conn)
	assert.Equal(t, signalRTypeCompletion, env.Type)
	raw, _ := json.Marshal(env.Result)
	assert.JSONEq(t, `{"dynamic":"invocation"}`, string(raw))
}

/*
Scenario: Dynamic reply overrides SignalR initial StreamInvocation snapshot
Given a SignalR hub channel with a matching dynamic reply
When a client opens a stream by channel ID
Then the initial StreamItem carries the dynamic payload and later pushes remain emission

Related spec scenarios: RS.SHR.30, RS.SHR.31
*/
func TestSignalRDynamicReply_StreamSnapshotAndSubsequentPushEmission(t *testing.T) {
	t.Parallel()

	srv := newSignalRReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck
	registerReplyExample(t, ts.URL, `{"protocol":"signalr","channel":"/priceFeed","conditions":{"{$message.payload.kind}":"stream"},"response":{"code":200,"body":{"dynamic":"stream"}}}`)
	registerReplyExample(t, ts.URL, `{"protocol":"signalr","channel":"/priceFeed","conditions":{"{$event.name}":"levelUp"},"response":{"code":200,"body":{"emission":true}}}`)

	conn := dialSignalRHub(t, ts.URL, "/hub")
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, signalRStreamFrame("s1", "priceFeed", map[string]any{"kind": "stream"})))
	snap := readSignalRFrame(t, conn)
	assert.Equal(t, signalRTypeStreamItem, snap.Type)
	raw, _ := json.Marshal(snap.Item)
	assert.JSONEq(t, `{"dynamic":"stream"}`, string(raw))

	fire, err := http.Post(ts.URL+"/_mock/events", "application/json", strings.NewReader(`{"name":"levelUp"}`))
	require.NoError(t, err)
	fire.Body.Close() //nolint:errcheck
	push := readSignalRFrame(t, conn)
	assert.Equal(t, signalRTypeStreamItem, push.Type)
	rawPush, _ := json.Marshal(push.Item)
	assert.JSONEq(t, `{"emission":true}`, string(rawPush))
}

/*
Scenario: SignalR dynamic reply fields, once, and delay semantics
Given a SignalR dynamic reply declaring code, headers, once, and delay
When two invocations arrive
Then code/headers are ignored, the first result is delayed and dynamic, and
the once example is consumed for the second invocation

Related spec scenarios: RS.SHR.32
*/
func TestSignalRDynamicReply_FieldsOnceDelay(t *testing.T) {
	t.Parallel()

	srv := newSignalRReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck
	registerReplyExample(t, ts.URL, `{"protocol":"signalr","channel":"/priceFeed","conditions":{"{$message.payload.kind}":"sr-once"},"once":true,"delay":120,"response":{"code":201,"headers":{"X-Test":"v"},"body":{"dynamic":"once"}}}`)

	conn := dialSignalRHub(t, ts.URL, "/hub")
	start := time.Now()
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, signalRInvocationFrame("i1", "getStatus", map[string]any{"kind": "sr-once"})))
	first := readSignalRFrame(t, conn)
	elapsed := time.Since(start)
	raw, _ := json.Marshal(first.Result)
	assert.JSONEq(t, `{"dynamic":"once"}`, string(raw))
	assert.GreaterOrEqual(t, elapsed, 80*time.Millisecond)

	require.NoError(t, conn.WriteMessage(websocket.TextMessage, signalRInvocationFrame("i2", "getStatus", map[string]any{"kind": "sr-once"})))
	second := readSignalRFrame(t, conn)
	raw2, _ := json.Marshal(second.Result)
	assert.JSONEq(t, `{"symbol":"ETH","price":3000}`, string(raw2), "second invocation falls back to static example")
}

/*
Scenario: Delayed SignalR snapshot prevents event pushes overtaking it
Given a delayed StreamInvocation initial snapshot
When an event push for that channel fires during the delay
Then the snapshot is delivered before the push

Related spec scenarios: RS.SHR.33
*/
func TestSignalRDynamicReply_DelayedSnapshotOrdering(t *testing.T) {
	t.Parallel()

	srv := newSignalRReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck
	registerReplyExample(t, ts.URL, `{"protocol":"signalr","channel":"/priceFeed","conditions":{"{$message.payload.kind}":"slow-snap"},"delay":200,"response":{"code":200,"body":{"dynamic":"snapshot"}}}`)
	registerReplyExample(t, ts.URL, `{"protocol":"signalr","channel":"/priceFeed","conditions":{"{$event.name}":"levelUp"},"response":{"code":200,"body":{"emission":true}}}`)

	conn := dialSignalRHub(t, ts.URL, "/hub")
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, signalRStreamFrame("s1", "priceFeed", map[string]any{"kind": "slow-snap"})))
	time.Sleep(40 * time.Millisecond)
	fire, err := http.Post(ts.URL+"/_mock/events", "application/json", strings.NewReader(`{"name":"levelUp"}`))
	require.NoError(t, err)
	fire.Body.Close() //nolint:errcheck

	first := readSignalRFrame(t, conn)
	assert.Equal(t, signalRTypeStreamItem, first.Type)
	raw, _ := json.Marshal(first.Item)
	assert.JSONEq(t, `{"dynamic":"snapshot"}`, string(raw))

	second := readSignalRFrame(t, conn)
	assert.Equal(t, signalRTypeStreamItem, second.Type)
	raw2, _ := json.Marshal(second.Item)
	assert.JSONEq(t, `{"emission":true}`, string(raw2))
}

/*
Scenario: SignalR dynamic reply connection conditions and channel isolation
Given a SignalR dynamic reply conditioned on connection metadata
When invocations arrive on connections with different query values
Then only the matching connection selects the dynamic reply

Related spec scenarios: RS.SHR.34, RS.MAPI.54, RS.EXT.40
*/
func TestSignalRDynamicReply_ConnectionConditions(t *testing.T) {
	t.Parallel()

	srv := newSignalRReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck
	registerReplyExample(t, ts.URL, `{"protocol":"signalr","channel":"/priceFeed","conditions":{"{$connection.query.region}":"eu","{$message.payload.kind}":"conn"},"response":{"code":200,"body":{"region":"eu"}}}`)

	dial := func(query string) *websocket.Conn {
		wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/hub" + query
		conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
		require.NoError(t, err)
		t.Cleanup(func() { _ = conn.Close() })
		handshakeSignalR(t, conn)
		return conn
	}

	eu := dial("?region=eu")
	require.NoError(t, eu.WriteMessage(websocket.TextMessage, signalRInvocationFrame("i1", "getStatus", map[string]any{"kind": "conn"})))
	euFrame := readSignalRFrame(t, eu)
	rawEU, _ := json.Marshal(euFrame.Result)
	assert.JSONEq(t, `{"region":"eu"}`, string(rawEU))

	us := dial("?region=us")
	require.NoError(t, us.WriteMessage(websocket.TextMessage, signalRInvocationFrame("i2", "getStatus", map[string]any{"kind": "conn"})))
	usFrame := readSignalRFrame(t, us)
	rawUS, _ := json.Marshal(usFrame.Result)
	assert.JSONEq(t, `{"symbol":"ETH","price":3000}`, string(rawUS))
}
