package server

import (
	"context"
	"encoding/json"
	"errors"
	"net"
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

func newDynamicReplyServerWithDelay(t *testing.T, delay time.Duration) *Server {
	t.Helper()
	doc, err := asyncapi.Parse([]byte(dynamicReplyDoc))
	require.NoError(t, err)
	srv, err := New(Config{
		Delay:            delay,
		HistorySize:      DefaultHistorySize,
		EnableControlAPI: true,
	}, []loader.SchemaInfo{{Kind: loader.KindAsyncAPI, Async: doc, Prefix: ""}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	return srv
}

func newSignalRReplyServerWithDelay(t *testing.T, delay time.Duration) *Server {
	t.Helper()
	doc, err := asyncapi.Parse([]byte(signalRIntegrationDoc))
	require.NoError(t, err)
	srv, err := New(Config{
		Delay:            delay,
		HistorySize:      DefaultHistorySize,
		EnableControlAPI: true,
	}, []loader.SchemaInfo{{Kind: loader.KindAsyncAPI, Async: doc, Prefix: ""}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	return srv
}

func readWSMessageError(conn *websocket.Conn, timeout time.Duration) error {
	_ = conn.SetReadDeadline(time.Now().Add(timeout))
	_, _, err := conn.ReadMessage()
	return err
}

func requireWSReadTimeout(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	err := readWSMessageError(conn, 150*time.Millisecond)
	require.Error(t, err)
	var netErr net.Error
	require.True(t, errors.As(err, &netErr) && netErr.Timeout(),
		"expected no frame or close action (read timeout), got %v", err)
}

func postHTTPWithTiming(url, body string) (int, time.Duration, error) {
	start := time.Now()
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		return 0, time.Since(start), err
	}
	defer resp.Body.Close() //nolint:errcheck
	return resp.StatusCode, time.Since(start), nil
}

/*
Scenario: AsyncAPI HTTP reply delay uses local override over global delay
Given a server with a global delay and HTTP reply examples with local zero or no delay
When matching HTTP requests are made
Then local zero overrides global and no-local examples use the global delay

Related spec scenarios: RS.ASP.24
*/
func TestAsyncHTTPReply_EffectiveDelayOverride(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServerWithDelay(t, 180*time.Millisecond)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	registerReplyExample(t, ts.URL, `{"channel":"/employees","conditions":{"{$message.payload.kind}":"zero"},"delay":0,"response":{"code":200,"body":{"src":"zero"}}}`)
	registerReplyExample(t, ts.URL, `{"channel":"/employees","conditions":{"{$message.payload.kind}":"global"},"response":{"code":200,"body":{"src":"global"}}}`)

	status, elapsed, err := postHTTPWithTiming(ts.URL+"/employees", `{"kind":"zero"}`)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, status)
	assert.Less(t, elapsed, 100*time.Millisecond, "local zero must override global delay")

	status, elapsed, err = postHTTPWithTiming(ts.URL+"/employees", `{"kind":"global"}`)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, status)
	assert.GreaterOrEqual(t, elapsed, 140*time.Millisecond, "no local delay uses global delay")
}

/*
Scenario: AsyncAPI HTTP reply drop reset and close
Given AsyncAPI HTTP reply examples declaring drop reset and close
When matching HTTP requests arrive
Then reset aborts the connection and close closes it cleanly without a response

Related spec scenarios: RS.ASP.26, RS.MSC.67, RS.MSC.68
*/
func TestAsyncHTTPReply_Drop(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck
	addr := ts.Listener.Addr().String()

	registerReplyExample(t, ts.URL, `{"channel":"/employees","conditions":{"{$message.payload.kind}":"drop-reset"},"delay":"60ms","drop":"reset","response":{"code":200,"body":{"x":1}}}`)
	registerReplyExample(t, ts.URL, `{"channel":"/employees","conditions":{"{$message.payload.kind}":"drop-close"},"drop":"close","response":{"code":200,"body":{"x":1}}}`)

	start := time.Now()
	data, err := rawTCPRequest(addr, http.MethodPost, "/employees", `{"kind":"drop-reset"}`)
	elapsed := time.Since(start)
	assert.Empty(t, data)
	require.Error(t, err)
	assert.GreaterOrEqual(t, elapsed, 45*time.Millisecond, "delay must run before drop")
	require.Eventually(t, func() bool {
		for _, rec := range srv.historyStore.GetAll() {
			if rec.Path == "/employees" && rec.Response != nil && rec.Response.StatusCode == 0 && rec.Delay == 60 {
				return true
			}
		}
		return false
	}, time.Second, 5*time.Millisecond, "dropped async HTTP exchange must record delay and responseCode 0")

	data, err = rawTCPRequest(addr, http.MethodPost, "/employees", `{"kind":"drop-close"}`)
	assert.Empty(t, data)
	require.NoError(t, err)
}

/*
Scenario: WS reply delay uses local override over global delay
Given a server with a global delay and WS reply examples with local zero or no delay
When frames arrive on separate connections
Then local zero replies immediately and no-local replies wait the global delay

Related spec scenarios: RS.ASP.25
*/
func TestWSReply_EffectiveDelayOverride(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServerWithDelay(t, 180*time.Millisecond)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	registerReplyExample(t, ts.URL, `{"channel":"/empty","conditions":{"{$message.payload.kind}":"zero"},"delay":0,"response":{"code":200,"body":{"src":"zero"}}}`)
	registerReplyExample(t, ts.URL, `{"channel":"/empty","conditions":{"{$message.payload.kind}":"global"},"response":{"code":200,"body":{"src":"global"}}}`)

	zeroConn := dialWS(t, ts.URL, "/empty")
	start := time.Now()
	require.NoError(t, zeroConn.WriteMessage(websocket.TextMessage, []byte(`{"kind":"zero"}`)))
	frame := readWSFrame(t, zeroConn, 2*time.Second)
	assert.JSONEq(t, `{"src":"zero"}`, frame)
	assert.Less(t, time.Since(start), 100*time.Millisecond)

	globalConn := dialWS(t, ts.URL, "/empty")
	start = time.Now()
	require.NoError(t, globalConn.WriteMessage(websocket.TextMessage, []byte(`{"kind":"global"}`)))
	frame = readWSFrame(t, globalConn, 2*time.Second)
	assert.JSONEq(t, `{"src":"global"}`, frame)
	assert.GreaterOrEqual(t, time.Since(start), 140*time.Millisecond)
}

/*
Scenario: WS drop reset/close and ordered delayed drop
Given WS reply examples with reset, close, and delayed drop ordering
When matching frames arrive
Then reset aborts without a close frame, close sends code 1000, and an earlier
delayed reply is emitted before a later drop closes the connection

Related spec scenarios: RS.ASP.27, RS.ASP.28
*/
func TestWSReply_DropResetCloseAndOrder(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	registerReplyExample(t, ts.URL, `{"channel":"/empty","conditions":{"{$message.payload.kind}":"reset"},"drop":"reset","response":{"code":200,"body":{"x":1}}}`)
	registerReplyExample(t, ts.URL, `{"channel":"/empty","conditions":{"{$message.payload.kind}":"close"},"drop":"close","response":{"code":200,"body":{"x":1}}}`)
	registerReplyExample(t, ts.URL, `{"channel":"/empty","conditions":{"{$message.payload.kind}":"slow"},"delay":120,"response":{"code":200,"body":{"n":1}}}`)
	registerReplyExample(t, ts.URL, `{"channel":"/empty","conditions":{"{$message.payload.kind}":"drop"},"drop":"reset","response":{"code":200,"body":{"x":1}}}`)

	resetConn := dialWS(t, ts.URL, "/empty")
	require.NoError(t, resetConn.WriteMessage(websocket.TextMessage, []byte(`{"kind":"reset"}`)))
	err := readWSMessageError(resetConn, 2*time.Second)
	require.Error(t, err)
	var closeErr *websocket.CloseError
	if errors.As(err, &closeErr) {
		assert.NotEqual(t, websocket.CloseNormalClosure, closeErr.Code, "reset must not send a normal close frame")
	}

	closeConn := dialWS(t, ts.URL, "/empty")
	require.NoError(t, closeConn.WriteMessage(websocket.TextMessage, []byte(`{"kind":"close"}`)))
	err = readWSMessageError(closeConn, 2*time.Second)
	require.Error(t, err)
	require.True(t, errors.As(err, &closeErr), "close drop should deliver a close frame, got %v", err)
	assert.Equal(t, websocket.CloseNormalClosure, closeErr.Code)

	orderConn := dialWS(t, ts.URL, "/empty")
	require.NoError(t, orderConn.WriteMessage(websocket.TextMessage, []byte(`{"kind":"slow"}`)))
	require.NoError(t, orderConn.WriteMessage(websocket.TextMessage, []byte(`{"kind":"drop"}`)))
	frame := readWSFrame(t, orderConn, 2*time.Second)
	assert.JSONEq(t, `{"n":1}`, frame)
	err = readWSMessageError(orderConn, 2*time.Second)
	require.Error(t, err)
}

/*
Scenario: Server shutdown cancels a pending delayed WS drop
Given a WS reply waiting on a delayed drop
When the server shuts down before the delay elapses
Then the pending drop action is cancelled and no close frame is emitted by it

Related spec scenarios: RS.ASP.28
*/
func TestWSReply_PendingDelayedDropCancelledOnShutdown(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck
	registerReplyExample(t, ts.URL, `{"channel":"/empty","conditions":{"{$message.payload.kind}":"shutdown"},"delay":5000,"drop":"reset","response":{"code":200,"body":{"x":1}}}`)

	conn := dialWS(t, ts.URL, "/empty")
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"kind":"shutdown"}`)))
	time.Sleep(30 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	require.NoError(t, srv.Shutdown(ctx))

	err := readWSMessageError(conn, 150*time.Millisecond)
	require.Error(t, err)
	var netErr net.Error
	assert.True(t, errors.As(err, &netErr) && netErr.Timeout(), "cancelled drop must not close the socket, got %v", err)
}

/*
Scenario: SignalR reply delay uses local override over global delay
Given a SignalR server with global delay and dynamic replies with local zero/no delay
When invocations are sent
Then local zero completes immediately and no-local waits the global delay

Related spec scenarios: RS.SHR.36
*/
func TestSignalRReply_EffectiveDelayOverride(t *testing.T) {
	t.Parallel()

	srv := newSignalRReplyServerWithDelay(t, 180*time.Millisecond)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	registerReplyExample(t, ts.URL, `{"protocol":"signalr","channel":"/priceFeed","conditions":{"{$message.payload.kind}":"zero"},"delay":0,"response":{"code":200,"body":{"src":"zero"}}}`)
	registerReplyExample(t, ts.URL, `{"protocol":"signalr","channel":"/priceFeed","conditions":{"{$message.payload.kind}":"global"},"response":{"code":200,"body":{"src":"global"}}}`)

	zeroConn := dialSignalRHub(t, ts.URL, "/hub")
	start := time.Now()
	require.NoError(t, zeroConn.WriteMessage(websocket.TextMessage, signalRInvocationFrame("i1", "getStatus", map[string]any{"kind": "zero"})))
	env := readSignalRFrame(t, zeroConn)
	assert.Equal(t, signalRTypeCompletion, env.Type)
	assert.Less(t, time.Since(start), 100*time.Millisecond)

	globalConn := dialSignalRHub(t, ts.URL, "/hub")
	start = time.Now()
	require.NoError(t, globalConn.WriteMessage(websocket.TextMessage, signalRInvocationFrame("i2", "getStatus", map[string]any{"kind": "global"})))
	env = readSignalRFrame(t, globalConn)
	assert.Equal(t, signalRTypeCompletion, env.Type)
	assert.GreaterOrEqual(t, time.Since(start), 140*time.Millisecond)
}

/*
Scenario: SignalR reply drop reset/close and snapshot drop
Given SignalR dynamic replies with reset, close, and wrapped invocation/snapshot
When invocations or an initial stream snapshot match
Then reset aborts without a close frame, close sends code 1000, and no payload is written

Related spec scenarios: RS.SHR.35
*/
func TestSignalRReply_Drop(t *testing.T) {
	t.Parallel()

	srv := newSignalRReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	registerReplyExample(t, ts.URL, `{"protocol":"signalr","channel":"/priceFeed","conditions":{"{$message.payload.kind}":"drop-reset"},"drop":"reset","response":{"code":200,"body":{"x":1}}}`)
	registerReplyExample(t, ts.URL, `{"protocol":"signalr","channel":"/priceFeed","conditions":{"{$message.payload.kind}":"drop-close"},"drop":"close","response":{"code":200,"body":{"x":1}}}`)
	registerReplyExample(t, ts.URL, `{"protocol":"signalr","channel":"/priceFeed","conditions":{"{$message.payload.kind}":"snap-close"},"drop":"close","response":{"code":200,"body":{"x":1}}}`)

	resetConn := dialSignalRHub(t, ts.URL, "/hub")
	require.NoError(t, resetConn.WriteMessage(websocket.TextMessage, signalRInvocationFrame("r1", "getStatus", map[string]any{"kind": "drop-reset"})))
	err := readWSMessageError(resetConn, 2*time.Second)
	require.Error(t, err)
	var closeErr *websocket.CloseError
	if errors.As(err, &closeErr) {
		assert.NotEqual(t, websocket.CloseNormalClosure, closeErr.Code)
	}

	closeConn := dialSignalRHub(t, ts.URL, "/hub")
	require.NoError(t, closeConn.WriteMessage(websocket.TextMessage, signalRInvocationFrame("c1", "getStatus", map[string]any{"kind": "drop-close"})))
	err = readWSMessageError(closeConn, 2*time.Second)
	require.Error(t, err)
	require.True(t, errors.As(err, &closeErr), "close drop should deliver close frame, got %v", err)
	assert.Equal(t, websocket.CloseNormalClosure, closeErr.Code)

	snapConn := dialSignalRHub(t, ts.URL, "/hub")
	require.NoError(t, snapConn.WriteMessage(websocket.TextMessage, signalRStreamFrame("s1", "priceFeed", map[string]any{"kind": "snap-close"})))
	err = readWSMessageError(snapConn, 2*time.Second)
	require.Error(t, err)
	require.True(t, errors.As(err, &closeErr), "snapshot close drop should deliver close frame, got %v", err)
	assert.Equal(t, websocket.CloseNormalClosure, closeErr.Code)
	require.Eventually(t, func() bool {
		for _, rec := range srv.historyStore.GetAll() {
			if rec.Protocol == asyncapi.ProtocolSignalR && rec.Response != nil && rec.Response.StatusCode == 0 {
				return true
			}
		}
		return false
	}, time.Second, 5*time.Millisecond, "dropped SignalR exchange must record responseCode 0")
}

/*
Scenario: SignalR delayed drop is cancelled on disconnect and once stays consumed
Given a once SignalR reply with a delayed drop and a static fallback example
When the connection closes during the delay and a new invocation arrives
Then the pending drop is cancelled and the fallback static example is returned

Related spec scenarios: RS.SHR.37
*/
func TestSignalRReply_DelayedDropDisconnectConsumesOnce(t *testing.T) {
	t.Parallel()

	srv := newSignalRReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	registerReplyExample(t, ts.URL, `{"protocol":"signalr","channel":"/priceFeed","conditions":{"{$message.payload.kind}":"once-drop"},"once":true,"delay":200,"drop":"reset","response":{"code":200,"body":{"x":1}}}`)

	conn1 := dialSignalRHub(t, ts.URL, "/hub")
	require.NoError(t, conn1.WriteMessage(websocket.TextMessage, signalRInvocationFrame("d1", "getStatus", map[string]any{"kind": "once-drop"})))
	time.Sleep(30 * time.Millisecond)
	require.NoError(t, conn1.Close())
	time.Sleep(250 * time.Millisecond)

	conn2 := dialSignalRHub(t, ts.URL, "/hub")
	require.NoError(t, conn2.WriteMessage(websocket.TextMessage, signalRInvocationFrame("d2", "getStatus", map[string]any{"kind": "once-drop"})))
	env := readSignalRFrame(t, conn2)
	assert.Equal(t, signalRTypeCompletion, env.Type)
	raw, err := json.Marshal(env.Result)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"symbol":"ETH"`, "once dynamic example stays consumed after disconnect")
}

/*
Scenario: Server shutdown cancels pending delayed SignalR drops
Given once SignalR reply examples with delayed drops for an Invocation and an initial stream snapshot
When the server shuts down before the delay elapses
Then the pending drops are cancelled with no completion, stream item, or post-shutdown close action, and once stays consumed

Related spec scenarios: RS.SHR.37
*/
func TestSignalRReply_DelayedDropShutdownCancelled(t *testing.T) {
	t.Parallel()

	srv := newSignalRReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	invocationID := registerReplyExample(t, ts.URL, `{"protocol":"signalr","channel":"/priceFeed","conditions":{"{$message.payload.kind}":"shutdown-invoke"},"once":true,"delay":500,"drop":"reset","response":{"code":200,"body":{"x":1}}}`)
	streamID := registerReplyExample(t, ts.URL, `{"protocol":"signalr","channel":"/priceFeed","conditions":{"{$message.payload.kind}":"shutdown-stream"},"once":true,"delay":500,"drop":"close","response":{"code":200,"body":{"x":1}}}`)

	invocationConn := dialSignalRHub(t, ts.URL, "/hub")
	streamConn := dialSignalRHub(t, ts.URL, "/hub")
	require.NoError(t, invocationConn.WriteMessage(websocket.TextMessage,
		signalRInvocationFrame("sd-inv", "getStatus", map[string]any{"kind": "shutdown-invoke"})))
	require.NoError(t, streamConn.WriteMessage(websocket.TextMessage,
		signalRStreamFrame("sd-stream", "priceFeed", map[string]any{"kind": "shutdown-stream"})))
	require.Eventually(t, func() bool {
		return srv.registry.isOnceUsed(invocationID) && srv.registry.isOnceUsed(streamID)
	}, 2*time.Second, 5*time.Millisecond, "both delayed examples must be selected before shutdown")

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	require.NoError(t, srv.Shutdown(ctx))

	time.Sleep(600 * time.Millisecond)
	requireWSReadTimeout(t, invocationConn)
	requireWSReadTimeout(t, streamConn)

	assert.True(t, srv.registry.isOnceUsed(invocationID), "selected once invocation example must stay consumed")
	assert.True(t, srv.registry.isOnceUsed(streamID), "selected once snapshot example must stay consumed")
}
