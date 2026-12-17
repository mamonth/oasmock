package server

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/gorilla/websocket"
	"github.com/mamonth/oasmock/internal/asyncapi"
	"github.com/mamonth/oasmock/internal/loader"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

/*
Scenario: Acknowledging a ws send with no reply via echo
Given an AsyncAPI ws channel with a send operation and no reply message
When a ws client sends a message
Then the server acknowledges receipt with a frame

Related spec scenarios: RS.ASP.6, RS.ASP.9
*/
func TestWSProtocolAdapter_SendEchoAck(t *testing.T) {
	t.Parallel()

	srv, _, stateStore, _ := newMockedServerWithGeneratedMocks(t, Config{HistorySize: DefaultHistorySize})
	stateStore.EXPECT().GetNamespace(gomock.Any()).Return(map[string]any{}).AnyTimes()

	mapping := &RouteMapping{
		Protocol: asyncapi.ProtocolWS,
		Action:   "send",
		Path:     "/socket",
		Pattern:  "/socket",
		Messages: nil,
	}

	adapter := srv.adapterForProtocol(asyncapi.ProtocolWS)
	require.NotNil(t, adapter)

	ts := httptest.NewServer(adapter.Handler(mapping, srv.asyncMessageHandler(mapping)))
	defer ts.Close() //nolint:errcheck
	wsURL := "ws" + ts.URL[4:] + "/socket"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	require.NoError(t, err)
	defer conn.Close() //nolint:errcheck
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"hello":"world"}`)))

	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, msg, err := conn.ReadMessage()
	require.NoError(t, err)
	assert.JSONEq(t, `{}`, string(msg))
}

/*
Scenario: Receive operation emits the message example on connect
Given an AsyncAPI ws channel with a receive operation and a message example
When a ws client connects
Then the server emits the operation's message example

Related spec scenarios: RS.ASP.2, RS.ASP.7
*/
func TestWSProtocolAdapter_ReceiveEmitsOnConnect(t *testing.T) {
	t.Parallel()

	srv, _, stateStore, _ := newMockedServerWithGeneratedMocks(t, Config{HistorySize: DefaultHistorySize})
	stateStore.EXPECT().GetNamespace(gomock.Any()).Return(map[string]any{}).AnyTimes()

	mapping := &RouteMapping{
		Protocol: asyncapi.ProtocolWS,
		Action:   "receive",
		Path:     "/prices",
		Pattern:  "/prices",
		Messages: []*loader.MessageSpec{
			{
				Name: "priceMsg",
				Examples: []*loader.MessageExampleSpec{
					{Payload: map[string]any{"symbol": "ETH", "price": 3000}},
				},
			},
		},
	}

	adapter := srv.adapterForProtocol(asyncapi.ProtocolWS)
	require.NotNil(t, adapter)

	ts := httptest.NewServer(adapter.Handler(mapping, srv.asyncMessageHandler(mapping)))
	defer ts.Close() //nolint:errcheck
	wsURL := "ws" + ts.URL[4:] + "/prices"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	require.NoError(t, err)
	defer conn.Close() //nolint:errcheck
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, msg, err := conn.ReadMessage()
	require.NoError(t, err)
	assert.JSONEq(t, `{"symbol":"ETH","price":3000}`, string(msg))
}

/*
Scenario: Connection registry tracks and removes connections
Given a registry with a registered connection
When unregister is called
Then the connection is no longer listed

Related spec scenarios: RS.AMG.8
*/
func TestConnectionRegistry_Lifecycle(t *testing.T) {
	t.Parallel()

	registry := newConnectionRegistry()
	id := registry.register("/chan", "", nil, nil, nil)
	assert.Equal(t, "/chan", registry.connections("/chan")[0].channel)

	registry.unregister(id)
	assert.Empty(t, registry.connections("/chan"))
	assert.Nil(t, registry.byID[id])
}

// --- WebSocket keepalive tests ---

func durPtr(d time.Duration) *time.Duration { return &d }
func boolPtr(b bool) *bool                  { return &b }

func keepaliveMapping(path string) *RouteMapping {
	return &RouteMapping{Protocol: asyncapi.ProtocolWS, Action: "send", Path: path, Pattern: path}
}

// newKeepaliveAdapter builds a raw ws adapter with the given global keepalive
// config and returns it with the ws base URL for the mapping path.
func newKeepaliveAdapter(t *testing.T, global *asyncapi.WSKeepalive, mapping *RouteMapping) (*wsProtocolAdapter, string) {
	t.Helper()
	adapter := newWSProtocolAdapter(global)
	handler := MessageHandlerFunc(func(context.Context, InboundMessage) (ReplyResult, error) {
		return ReplyResult{Produced: true, Payload: []byte("{}")}, nil
	})
	ts := httptest.NewServer(adapter.Handler(mapping, handler))
	t.Cleanup(ts.Close)
	return adapter, "ws" + ts.URL[4:]
}

func dialKeepalive(t *testing.T, base, path string) *websocket.Conn {
	t.Helper()
	conn, _, err := websocket.DefaultDialer.Dial(base+path, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

/*
Scenario: A silent peer is closed after the idle window
Given a raw ws channel with a short ws_read_idle and a client that sends nothing
When the idle window elapses
Then the server closes the connection

Related spec scenarios: RS.WSK.1
*/
func TestWSKeepalive_SilentPeerClosed(t *testing.T) {
	t.Parallel()

	_, base := newKeepaliveAdapter(t, &asyncapi.WSKeepalive{ReadIdle: durPtr(150 * time.Millisecond)}, keepaliveMapping("/s"))
	conn := dialKeepalive(t, base, "/s")

	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, _, err := conn.ReadMessage()
	require.Error(t, err, "server should close a silent peer")
}

/*
Scenario: Disabled idle does not reap a silent connection
Given ws_read_idle disabled with 0s and a client that sends nothing for longer
When the client finally sends a data frame
Then the connection is still open and the server replies

Related spec scenarios: RS.WSK.2
*/
func TestWSKeepalive_DisabledIdleKeepsConnection(t *testing.T) {
	t.Parallel()

	_, base := newKeepaliveAdapter(t, &asyncapi.WSKeepalive{ReadIdle: durPtr(0)}, keepaliveMapping("/s"))
	conn := dialKeepalive(t, base, "/s")

	time.Sleep(300 * time.Millisecond)
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"x":1}`)))
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, msg, err := conn.ReadMessage()
	require.NoError(t, err)
	assert.JSONEq(t, `{}`, string(msg))
}

/*
Scenario: Control-only pings keep the connection alive
Given a short ws_read_idle and a client sending only WebSocket pings
When pings arrive at an interval shorter than the idle window
Then the connection stays open and still accepts data afterwards

Related spec scenarios: RS.WSK.3
*/
func TestWSKeepalive_ControlPingsKeepAlive(t *testing.T) {
	_, base := newKeepaliveAdapter(t, &asyncapi.WSKeepalive{ReadIdle: durPtr(300 * time.Millisecond)}, keepaliveMapping("/s"))
	conn := dialKeepalive(t, base, "/s")

	for i := 0; i < 8; i++ {
		require.NoError(t, conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(time.Second)))
		time.Sleep(50 * time.Millisecond)
	}
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"x":1}`)))
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, msg, err := conn.ReadMessage()
	require.NoError(t, err)
	assert.JSONEq(t, `{}`, string(msg))
}

/*
Scenario: Server answers a client ping with a pong
Given a raw ws channel with idle reaping enabled
When the client sends a WebSocket ping
Then the server echoes a pong with the same application data

Related spec scenarios: RS.WSK.3
*/
func TestWSKeepalive_ServerAnswersPingWithPong(t *testing.T) {
	_, base := newKeepaliveAdapter(t, &asyncapi.WSKeepalive{ReadIdle: durPtr(time.Second)}, keepaliveMapping("/s"))
	conn := dialKeepalive(t, base, "/s")

	pong := make(chan string, 1)
	conn.SetPongHandler(func(appData string) error {
		select {
		case pong <- appData:
		default:
		}
		return nil
	})
	go func() {
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()

	require.NoError(t, conn.WriteControl(websocket.PingMessage, []byte("probe"), time.Now().Add(time.Second)))
	select {
	case appData := <-pong:
		assert.Equal(t, "probe", appData, "server must echo the ping payload in its pong")
	case <-time.After(2 * time.Second):
		t.Fatal("server did not answer the client ping with a pong")
	}
}

/*
Scenario: Pong frames refresh the deadline
Given a short ws_read_idle and a client sending only pong frames
When pongs arrive at an interval shorter than the idle window
Then the connection stays open and still accepts data afterwards

Related spec scenarios: RS.WSK.4
*/
func TestWSKeepalive_PongsKeepAlive(t *testing.T) {
	_, base := newKeepaliveAdapter(t, &asyncapi.WSKeepalive{ReadIdle: durPtr(300 * time.Millisecond)}, keepaliveMapping("/s"))
	conn := dialKeepalive(t, base, "/s")

	for i := 0; i < 8; i++ {
		require.NoError(t, conn.WriteControl(websocket.PongMessage, []byte("x"), time.Now().Add(time.Second)))
		time.Sleep(50 * time.Millisecond)
	}
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"x":1}`)))
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, msg, err := conn.ReadMessage()
	require.NoError(t, err)
	assert.JSONEq(t, `{}`, string(msg))
}

/*
Scenario: Grace lets boundary-timed pings survive
Given ws_read_idle plus a positive extension and a client pinging at the idle interval
When several ping cycles pass
Then the connection stays open

Related spec scenarios: RS.WSK.5
*/
func TestWSKeepalive_ExtensionClearsBoundary(t *testing.T) {
	global := &asyncapi.WSKeepalive{
		ReadIdle:          durPtr(200 * time.Millisecond),
		ReadIdleExtension: durPtr(300 * time.Millisecond),
	}
	_, base := newKeepaliveAdapter(t, global, keepaliveMapping("/s"))
	conn := dialKeepalive(t, base, "/s")

	for i := 0; i < 5; i++ {
		time.Sleep(150 * time.Millisecond)
		require.NoError(t, conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(time.Second)))
	}
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"x":1}`)))
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, msg, err := conn.ReadMessage()
	require.NoError(t, err)
	assert.JSONEq(t, `{}`, string(msg))
}

/*
Scenario: Server ping keeps a passive responsive client alive
Given an enabled server ping interval and a client that sends no data but reads
When several ping cycles pass
Then the connection stays open and still accepts data afterwards

Related spec scenarios: RS.WSK.6
*/
func TestWSKeepalive_ServerPingKeepsPassiveClientAlive(t *testing.T) {
	t.Parallel()

	global := &asyncapi.WSKeepalive{
		ReadIdle:     durPtr(200 * time.Millisecond),
		PingInterval: durPtr(50 * time.Millisecond),
	}
	_, base := newKeepaliveAdapter(t, global, keepaliveMapping("/s"))
	conn := dialKeepalive(t, base, "/s")

	acks := make(chan []byte, 8)
	go func() {
		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				close(acks)
				return
			}
			select {
			case acks <- msg:
			default:
			}
		}
	}()

	time.Sleep(600 * time.Millisecond)
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"x":1}`)))
	select {
	case msg, ok := <-acks:
		require.True(t, ok, "connection closed before ack")
		assert.JSONEq(t, `{}`, string(msg))
	case <-time.After(2 * time.Second):
		t.Fatal("no ack received; server ping did not keep the connection alive")
	}
}

/*
Scenario: Server ping is disabled by default
Given no configured server ping interval
When a client observes the connection for a while
Then the server sends no keepalive pings of its own

Related spec scenarios: RS.WSK.7
*/
func TestWSKeepalive_ServerPingDisabledByDefault(t *testing.T) {
	t.Parallel()

	_, base := newKeepaliveAdapter(t, nil, keepaliveMapping("/s"))
	conn := dialKeepalive(t, base, "/s")

	var pings atomic.Int32
	conn.SetPingHandler(func(string) error {
		pings.Add(1)
		return nil
	})
	go func() {
		_ = conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()

	time.Sleep(300 * time.Millisecond)
	assert.EqualValues(t, 0, pings.Load(), "no server pings should be sent by default")
}

/*
Scenario: Server writes keep a passive listener alive when enabled
Given write-triggered extension enabled and periodic server pushes
When the client sends nothing
Then the connection stays open and still accepts data afterwards

Related spec scenarios: RS.WSK.8
*/
func TestWSKeepalive_WriteExtendsRead(t *testing.T) {
	global := &asyncapi.WSKeepalive{
		ReadIdle:         durPtr(250 * time.Millisecond),
		WriteExtendsRead: boolPtr(true),
	}
	adapter, base := newKeepaliveAdapter(t, global, keepaliveMapping("/w"))
	conn := dialKeepalive(t, base, "/w")

	acks := make(chan []byte, 64)
	go func() {
		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				close(acks)
				return
			}
			acks <- msg
		}
	}()

	for i := 0; i < 10; i++ {
		for _, c := range adapter.registry.connections("/w") {
			c.writer.write([]byte(`{"push":true}`))
		}
		time.Sleep(40 * time.Millisecond)
	}
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"x":1}`)))
	deadline := time.After(2 * time.Second)
	for {
		select {
		case msg, ok := <-acks:
			require.True(t, ok, "connection closed before ack")
			if string(msg) == "{}" {
				return
			}
		case <-deadline:
			t.Fatal("no ack received; write-triggered extension did not keep the connection alive")
		}
	}
}

/*
Scenario: Write-triggered extension is disabled by default
Given write-triggered extension off and periodic server pushes
When the client sends nothing
Then the idle deadline still closes the connection

Related spec scenarios: RS.WSK.9
*/
func TestWSKeepalive_WriteDoesNotExtendByDefault(t *testing.T) {
	global := &asyncapi.WSKeepalive{ReadIdle: durPtr(200 * time.Millisecond)}
	adapter, base := newKeepaliveAdapter(t, global, keepaliveMapping("/w"))
	conn := dialKeepalive(t, base, "/w")

	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			for _, c := range adapter.registry.connections("/w") {
				c.writer.write([]byte(`{"push":true}`))
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()

	// The client sends no frames. With write-triggered extension off, the
	// server must still reap the idle connection even though it keeps pushing.
	// A client-side timeout would also return an error, so distinguish the two:
	// a client read timeout means the server never closed the connection.
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	start := time.Now()
	for {
		_, _, err := conn.ReadMessage()
		if err == nil {
			continue
		}
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			t.Fatalf("connection was not reaped within the idle window; write-triggered extension appears to be on by mistake (client timed out after %s)", time.Since(start))
		}
		break
	}
	assert.Less(t, time.Since(start), 3*time.Second, "server closed far later than the idle window")
}

/*
Scenario: Channel override takes precedence over global
Given a global disabled idle and a channel x-ws-read-idle override
When the channel stays silent
Then the channel value applies and the connection closes after that window

Related spec scenarios: RS.WSK.10
*/
func TestWSKeepalive_ChannelOverrideBeatsGlobal(t *testing.T) {
	t.Parallel()

	mapping := keepaliveMapping("/s")
	mapping.WSKeepalive = &asyncapi.WSKeepalive{ReadIdle: durPtr(150 * time.Millisecond)}
	_, base := newKeepaliveAdapter(t, &asyncapi.WSKeepalive{ReadIdle: durPtr(0)}, mapping)
	conn := dialKeepalive(t, base, "/s")

	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, _, err := conn.ReadMessage()
	require.Error(t, err, "channel override should re-enable the idle deadline")
}

/*
Scenario: Channel can explicitly disable a knob
Given a global positive idle and a channel x-ws-read-idle of 0s
When the channel stays silent
Then idle reaping is disabled for that channel

Related spec scenarios: RS.WSK.11
*/
func TestWSKeepalive_ChannelOverrideDisablesIdle(t *testing.T) {
	t.Parallel()

	mapping := keepaliveMapping("/s")
	mapping.WSKeepalive = &asyncapi.WSKeepalive{ReadIdle: durPtr(0)}
	_, base := newKeepaliveAdapter(t, &asyncapi.WSKeepalive{ReadIdle: durPtr(150 * time.Millisecond)}, mapping)
	conn := dialKeepalive(t, base, "/s")

	time.Sleep(400 * time.Millisecond)
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"x":1}`)))
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, msg, err := conn.ReadMessage()
	require.NoError(t, err)
	assert.JSONEq(t, `{}`, string(msg))
}

/*
Scenario: SignalR and management stream unaffected
Given a SignalR hub server configured with a short ws_read_idle
When a SignalR client stays silent past that window and then sends a ping
Then the SignalR session is still alive and answers, proving the raw ws keepalive config does not apply to it

Related spec scenarios: RS.WSK.13
*/
func TestWSKeepalive_SignalRUnaffected(t *testing.T) {
	t.Parallel()

	doc, err := asyncapi.Parse([]byte(signalRIntegrationDoc))
	require.NoError(t, err)
	schemas := []loader.SchemaInfo{{Kind: loader.KindAsyncAPI, Async: doc, Prefix: ""}}
	srv, err := New(Config{
		HistorySize: DefaultHistorySize,
		WSKeepalive: &asyncapi.WSKeepalive{ReadIdle: durPtr(50 * time.Millisecond)},
	}, schemas)
	require.NoError(t, err)

	ts := httptest.NewServer(srv.router)
	defer ts.Close()
	wsURL := "ws" + ts.URL[4:] + "/hub"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	require.NoError(t, err)
	defer conn.Close() //nolint:errcheck

	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"protocol":"json","version":1}`)))
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, hs, err := conn.ReadMessage()
	require.NoError(t, err)
	require.Equal(t, "{}\x1e", string(hs))

	time.Sleep(250 * time.Millisecond)
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"type":6}`+"\x1e")))
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, pong, err := conn.ReadMessage()
	require.NoError(t, err, "SignalR session must remain alive despite the raw ws idle config")
	assert.Contains(t, string(pong), `"type":6`)
}

/*
Scenario: Management stream is unaffected by raw WebSocket keepalive settings
Given a server configured with short raw ws idle and server ping intervals
When a management stream subscriber stays silent past the raw idle window and receives an event envelope
Then the management stream stays open, sends no raw ws keepalive pings, and delivers the envelope

Related spec scenarios: RS.WSK.13
*/
func TestWSKeepalive_ManagementStreamUnaffected(t *testing.T) {
	t.Parallel()

	srv, err := New(Config{
		HistorySize:      DefaultHistorySize,
		EnableControlAPI: true,
		WSKeepalive: &asyncapi.WSKeepalive{
			ReadIdle:          durPtr(50 * time.Millisecond),
			ReadIdleExtension: durPtr(0),
			PingInterval:      durPtr(20 * time.Millisecond),
			WriteExtendsRead:  boolPtr(true),
		},
	}, []loader.SchemaInfo{{Kind: loader.KindAsyncAPI, Async: parsePushDoc(t), Prefix: ""}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	ts := httptest.NewServer(srv.router)
	defer ts.Close()

	stream := dialManageStream(t, ts.URL, "")
	defer stream.Close() //nolint:errcheck
	var pings atomic.Int32
	stream.SetPingHandler(func(string) error {
		pings.Add(1)
		return nil
	})
	envelopes := make(chan manageEnvelope, 4)
	go func() {
		for {
			_, raw, rerr := stream.ReadMessage()
			if rerr != nil {
				return
			}
			var env manageEnvelope
			if json.Unmarshal(raw, &env) == nil {
				envelopes <- env
			}
		}
	}()

	time.Sleep(250 * time.Millisecond)
	assert.Zero(t, pings.Load(), "raw ws keepalive pings must not be sent on the management stream")

	resp, err := http.Post(ts.URL+"/_mock/events", "application/json",
		strings.NewReader(`{"name":"streamAlive","payload":{"ok":true}}`))
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	resp.Body.Close() //nolint:errcheck

	deadline := time.After(2 * time.Second)
	for {
		select {
		case env := <-envelopes:
			if env.Type == "subscribed" {
				continue
			}
			assert.Equal(t, "event", env.Type)
			require.NotNil(t, env.Event)
			assert.Equal(t, "streamAlive", env.Event.Name)
			return
		case <-deadline:
			t.Fatal("management stream did not remain active after the raw ws idle window")
		}
	}
}
