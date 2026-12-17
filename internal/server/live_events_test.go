package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mamonth/oasmock/internal/asyncapi"
	"github.com/mamonth/oasmock/internal/loader"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// connectStreamAck dials /_mock/stream and consumes the subscribed control
// frame, returning the connection for domain-envelope reads.
func connectStreamAck(t *testing.T, tsURL, query string) *websocket.Conn {
	t.Helper()
	conn := dialManageStream(t, tsURL, query)
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, raw, err := conn.ReadMessage()
	require.NoError(t, err)
	var env manageEnvelope
	require.NoError(t, json.Unmarshal(raw, &env))
	require.Equal(t, "subscribed", env.Type)
	require.Zero(t, env.Seq)
	require.Equal(t, `{"type":"subscribed"` /* ensure no seq key */, string(raw[:min(len(raw), len(`{"type":"subscribed"`))]))
	return conn
}

// streamEnvelopeCollector reads envelopes into a channel for asynchronous
// assertions. The goroutine exits when the socket closes.
func streamEnvelopeCollector(conn *websocket.Conn) <-chan manageEnvelope {
	ch := make(chan manageEnvelope, 256)
	go func() {
		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var env manageEnvelope
			if json.Unmarshal(raw, &env) == nil {
				ch <- env
			}
		}
	}()
	return ch
}

func waitStreamEnvelope(t *testing.T, ch <-chan manageEnvelope, timeout time.Duration, what string, match func(manageEnvelope) bool) manageEnvelope {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case env := <-ch:
			if match(env) {
				return env
			}
		case <-deadline:
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func expectNoStreamEnvelope(t *testing.T, ch <-chan manageEnvelope, dur time.Duration, what string, match func(manageEnvelope) bool) {
	t.Helper()
	timer := time.NewTimer(dur)
	defer timer.Stop()
	for {
		select {
		case env := <-ch:
			if match(env) {
				t.Fatalf("unexpected envelope while waiting quiet for %s: %+v", what, env)
			}
		case <-timer.C:
			return
		}
	}
}

func postJSON(t *testing.T, url, body string) *http.Response {
	t.Helper()
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	require.NoError(t, err)
	return resp
}

/*
Scenario: Live HTTP exchanges emit accepted, example, and sent envelopes in lifecycle order
Given a stream subscriber and a delayed mocked HTTP route
When the route is requested
Then request.accepted precedes response completion, example.picked is emitted, and response.sent carries matching requestId with response-only data

Related spec scenarios: RS.AMG.37, RS.AMG.39, RS.AMG.42, RS.AMG.53
*/
func TestLiveEvents_HTTPAcceptedExampleAndResponseOrder(t *testing.T) {
	t.Parallel()

	srv := newFaultServer(t, 150*time.Millisecond)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck
	stream := connectStreamAck(t, ts.URL, "")
	envs := streamEnvelopeCollector(stream)

	done := make(chan struct{})
	go func() {
		defer close(done)
		resp, err := http.Get(ts.URL + "/global")
		if err == nil {
			_ = resp.Body.Close()
		}
	}()

	accepted := waitStreamEnvelope(t, envs, 2*time.Second, "request.accepted", func(env manageEnvelope) bool {
		return env.Type == "request" && env.Request != nil && env.Request.Action == "accepted"
	})
	assert.Equal(t, "http", accepted.Request.Protocol)
	assert.Equal(t, "GET", accepted.Request.Method)
	assert.Equal(t, "/global", accepted.Request.Path)
	assert.NotEmpty(t, accepted.Request.RequestID)
	select {
	case <-done:
		t.Fatal("request completed before request.accepted was delivered")
	default:
	}

	picked := waitStreamEnvelope(t, envs, 2*time.Second, "example.picked", func(env manageEnvelope) bool {
		return env.Type == "example" && env.Example != nil && env.Example.RequestID == accepted.Request.RequestID
	})
	assert.Equal(t, "picked", picked.Example.Action)
	assert.NotEmpty(t, picked.Example.ExampleID)
	assert.Equal(t, "/global", picked.Example.Route)
	assert.Equal(t, "http", picked.Example.Protocol)
	assert.False(t, picked.Example.Once)
	assert.False(t, picked.Example.Consumed)

	sent := waitStreamEnvelope(t, envs, 2*time.Second, "response.sent", func(env manageEnvelope) bool {
		return env.Type == "response" && env.Response != nil && env.Response.RequestID == accepted.Request.RequestID
	})
	assert.Equal(t, "sent", sent.Response.Action)
	assert.Equal(t, http.StatusOK, sent.Response.StatusCode)
	assert.Equal(t, `{"ok":true}`, sent.Response.RawBody)
	assert.Equal(t, "application/json", sent.Response.Headers["Content-Type"])
	assert.Equal(t, 150, sent.Response.DelayMs)
	assert.GreaterOrEqual(t, sent.Response.DurationMs, int64(100))
	assert.Greater(t, sent.Seq, picked.Seq)
	assert.Greater(t, picked.Seq, accepted.Seq)
	<-done
}

/*
Scenario: Historical envelope shape keeps request fields out of response.sent
Given a live subscribed stream and a normal mocked HTTP request
When the response is written
Then response.sent carries the same requestId but repeats no request fields

Related spec scenarios: RS.AMG.39
*/
func TestLiveEvents_ResponseSentHasNoRequestFields(t *testing.T) {
	t.Parallel()

	srv := newFaultServer(t, 0)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck
	stream := connectStreamAck(t, ts.URL, "types=response.sent")
	envs := streamEnvelopeCollector(stream)

	resp, err := http.Get(ts.URL + "/global")
	require.NoError(t, err)
	_ = resp.Body.Close()

	sent := waitStreamEnvelope(t, envs, 2*time.Second, "response.sent", func(env manageEnvelope) bool {
		return env.Type == "response" && env.Response != nil
	})
	raw, err := json.Marshal(sent.Response)
	require.NoError(t, err)
	var body map[string]any
	require.NoError(t, json.Unmarshal(raw, &body))
	assert.NotEmpty(t, body["requestId"])
	for _, forbidden := range []string{"path", "resolvedPath", "method", "query", "body", "rawBody", "headers"} {
		if forbidden == "rawBody" || forbidden == "body" || forbidden == "headers" {
			continue // response-phase fields are allowed
		}
		assert.NotContains(t, body, forbidden)
	}
	assert.NotContains(t, body, "connectionId")
}

/*
Scenario: Dropped and cancelled exchanges emit no response.sent
Given a dropped mock example and a client-cancelled delayed request
When each exchange terminates without a written response
Then request.accepted is emitted but no response.sent is emitted

Related spec scenarios: RS.AMG.41, RS.AMG.40
*/
func TestLiveEvents_NoResponseSentOnDropOrCancel(t *testing.T) {
	t.Parallel()

	t.Run("drop", func(t *testing.T) {
		srv := newFaultServer(t, 0)
		ts := httptest.NewServer(srv.router)
		defer ts.Close() //nolint:errcheck
		stream := connectStreamAck(t, ts.URL, "")
		envs := streamEnvelopeCollector(stream)

		resp, err := http.Get(ts.URL + "/drop-reset")
		if err == nil {
			_ = resp.Body.Close()
		}
		accepted := waitStreamEnvelope(t, envs, 2*time.Second, "request.accepted", func(env manageEnvelope) bool {
			return env.Type == "request" && env.Request != nil && env.Request.Path == "/drop-reset"
		})
		assert.NotEmpty(t, accepted.Request.RequestID)
		expectNoStreamEnvelope(t, envs, 250*time.Millisecond, "response.sent after drop", func(env manageEnvelope) bool {
			return env.Type == "response"
		})
	})

	t.Run("cancel", func(t *testing.T) {
		srv := newFaultServer(t, 200*time.Millisecond)
		ts := httptest.NewServer(srv.router)
		defer ts.Close() //nolint:errcheck
		stream := connectStreamAck(t, ts.URL, "")
		envs := streamEnvelopeCollector(stream)

		client := &http.Client{Timeout: 30 * time.Millisecond}
		resp, err := client.Get(ts.URL + "/global")
		if err == nil {
			_ = resp.Body.Close()
		}
		waitStreamEnvelope(t, envs, 2*time.Second, "request.accepted", func(env manageEnvelope) bool {
			return env.Type == "request" && env.Request != nil
		})
		expectNoStreamEnvelope(t, envs, 300*time.Millisecond, "response.sent for cancelled exchange", func(env manageEnvelope) bool {
			return env.Type == "response"
		})
	})
}

/*
Scenario: Management traffic and outbound pushes do not produce request lifecycle events
Given a stream subscriber and management endpoints that fire events and push messages
When management requests execute and an event delivers a push
Then event and push envelopes share the global sequence but no request.accepted is emitted

Related spec scenarios: RS.AMG.38, RS.AMG.53, RS.AMG.41
*/
func TestLiveEvents_ManagementAndOutboundExcludeRequestLifecycle(t *testing.T) {
	t.Parallel()

	doc, err := asyncapi.Parse([]byte(fireEventWsDoc))
	require.NoError(t, err)
	srv, err := New(Config{HistorySize: DefaultHistorySize, EnableControlAPI: true}, []loader.SchemaInfo{{Kind: loader.KindAsyncAPI, Async: doc, Prefix: ""}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck
	stream := connectStreamAck(t, ts.URL, "")
	envs := streamEnvelopeCollector(stream)

	resp, err := http.Get(ts.URL + "/_mock/requests")
	require.NoError(t, err)
	_ = resp.Body.Close()

	// Connect a consumer, then fire an event that delivers a push.
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/alerts"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	require.NoError(t, err)
	defer conn.Close() //nolint:errcheck
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, _, _ = conn.ReadMessage() // connect snapshot

	resp = postJSON(t, ts.URL+"/_mock/events", `{"name":"levelUp","payload":{"msg":"hi"}}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	_ = resp.Body.Close()

	eventEnv := waitStreamEnvelope(t, envs, 2*time.Second, "event envelope", func(env manageEnvelope) bool {
		return env.Type == "event" && env.Event != nil && env.Event.Name == "levelUp"
	})
	pushEnv := waitStreamEnvelope(t, envs, 2*time.Second, "push envelope", func(env manageEnvelope) bool {
		return env.Type == "push" && env.Push != nil && env.Push.Channel == "/alerts"
	})
	assert.Greater(t, pushEnv.Seq, eventEnv.Seq)

	expectNoStreamEnvelope(t, envs, 200*time.Millisecond, "request.accepted for management/outbound traffic", func(env manageEnvelope) bool {
		return env.Type == "request" && env.Request != nil && env.Request.Action == "accepted"
	})
}

/*
Scenario: AsyncAPI HTTP exchanges emit accepted and sent with history anchored to accepted seq
Given an AsyncAPI HTTP channel and a stream subscriber
When the channel is invoked
Then request.accepted precedes example.picked and response.sent, and the stored history seq equals the accepted event seq while remaining sparse

Related spec scenarios: RS.AMG.38, RS.AMG.39, RS.MAPI.106
*/
func TestLiveEvents_AsyncHTTPLifecycleAndHistorySeq(t *testing.T) {
	t.Parallel()

	srv := newAsyncHTTPServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck
	stream := connectStreamAck(t, ts.URL, "")
	envs := streamEnvelopeCollector(stream)

	resp, err := http.Get(ts.URL + "/employees")
	require.NoError(t, err)
	_ = resp.Body.Close()

	accepted := waitStreamEnvelope(t, envs, 2*time.Second, "request.accepted", func(env manageEnvelope) bool {
		return env.Type == "request" && env.Request != nil && env.Request.Protocol == "http"
	})
	assert.NotEmpty(t, accepted.Request.RequestID)
	assert.Equal(t, "/employees", accepted.Request.ResolvedPath)

	picked := waitStreamEnvelope(t, envs, 2*time.Second, "example.picked", func(env manageEnvelope) bool {
		return env.Type == "example" && env.Example != nil && env.Example.RequestID == accepted.Request.RequestID
	})
	assert.Equal(t, "http", picked.Example.Protocol)
	assert.Equal(t, "/employees", picked.Example.Channel)

	sent := waitStreamEnvelope(t, envs, 2*time.Second, "response.sent", func(env manageEnvelope) bool {
		return env.Type == "response" && env.Response != nil && env.Response.RequestID == accepted.Request.RequestID
	})
	assert.Greater(t, sent.Seq, picked.Seq)
	assert.Greater(t, picked.Seq, accepted.Seq)

	require.Len(t, srv.historyStore.GetAll(), 1)
	record := srv.historyStore.GetAll()[0]
	assert.Equal(t, accepted.Seq, record.Seq, "history seq must equal accepted event seq")
	assert.Equal(t, accepted.Request.RequestID, record.ID)
	assert.Greater(t, sent.Seq, record.Seq, "history seq may be sparse relative to completion events")
}

/*
Scenario: Raw websocket and SignalR exchanges emit accepted and sent at write completion
Given a raw ws channel and a SignalR hub with stream subscribers
When an inbound ws frame and a SignalR invocation are handled
Then each emits request.accepted with its protocol/connectionId and response.sent after the reply write

Related spec scenarios: RS.AMG.38, RS.AMG.40, RS.AMG.42
*/
//nolint:gocyclo // protocol-path assertion matrix across ws and SignalR hooks
func TestLiveEvents_WebSocketAndSignalRExchangeHooks(t *testing.T) {
	t.Parallel()

	t.Run("raw ws frame", func(t *testing.T) {
		srv := newPushServer(t)
		ts := httptest.NewServer(srv.router)
		defer ts.Close() //nolint:errcheck
		stream := connectStreamAck(t, ts.URL, "")
		envs := streamEnvelopeCollector(stream)

		wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/alerts"
		conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
		require.NoError(t, err)
		defer conn.Close() //nolint:errcheck
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, _, err = conn.ReadMessage() // connect snapshot
		require.NoError(t, err)
		snapshotPick := waitStreamEnvelope(t, envs, 2*time.Second, "connect snapshot example.picked", func(env manageEnvelope) bool {
			return env.Type == "example" && env.Example != nil && env.Example.RequestID == "" && env.Example.ConnectionID != ""
		})
		assert.Equal(t, "ws", snapshotPick.Example.Protocol)
		assert.Equal(t, "/alerts", snapshotPick.Example.Channel)
		assert.False(t, snapshotPick.Example.Once)
		assert.False(t, snapshotPick.Example.Consumed)
		require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"hello":"world"}`)))
		_, _, err = conn.ReadMessage()
		require.NoError(t, err)

		accepted := waitStreamEnvelope(t, envs, 2*time.Second, "ws request.accepted", func(env manageEnvelope) bool {
			return env.Type == "request" && env.Request != nil && env.Request.Protocol == "ws"
		})
		require.NotEmpty(t, accepted.Request.ConnectionID)
		assert.Equal(t, "/alerts", accepted.Request.ResolvedPath)

		sent := waitStreamEnvelope(t, envs, 2*time.Second, "ws response.sent", func(env manageEnvelope) bool {
			return env.Type == "response" && env.Response != nil && env.Response.RequestID == accepted.Request.RequestID
		})
		assert.Equal(t, `{"level":"info","msg":"default"}`, sent.Response.RawBody)
		assert.Greater(t, sent.Seq, accepted.Seq)
	})

	t.Run("signalr invocation", func(t *testing.T) {
		doc, err := asyncapi.Parse([]byte(signalRIntegrationDoc))
		require.NoError(t, err)
		srv, err := New(Config{HistorySize: DefaultHistorySize, EnableControlAPI: true}, []loader.SchemaInfo{{Kind: loader.KindAsyncAPI, Async: doc, Prefix: ""}})
		require.NoError(t, err)
		t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
		ts := httptest.NewServer(srv.router)
		defer ts.Close() //nolint:errcheck
		stream := connectStreamAck(t, ts.URL, "")
		envs := streamEnvelopeCollector(stream)

		conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/hub", nil)
		require.NoError(t, err)
		defer conn.Close() //nolint:errcheck
		require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"protocol":"json","version":1}`)))
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, _, err = conn.ReadMessage()
		require.NoError(t, err)
		require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"type":1,"invocationId":"1","target":"getStatus","arguments":[{"a":1}]}`+"\x1e")))
		_, _, err = conn.ReadMessage()
		require.NoError(t, err)

		accepted := waitStreamEnvelope(t, envs, 2*time.Second, "signalr request.accepted", func(env manageEnvelope) bool {
			return env.Type == "request" && env.Request != nil && env.Request.Protocol == "signalr"
		})
		assert.NotEmpty(t, accepted.Request.ConnectionID)
		sent := waitStreamEnvelope(t, envs, 2*time.Second, "signalr response.sent", func(env manageEnvelope) bool {
			return env.Type == "response" && env.Response != nil && env.Response.RequestID == accepted.Request.RequestID
		})
		assert.NotEmpty(t, sent.Response.RawBody)
		assert.Greater(t, sent.Seq, accepted.Seq)
	})
}

/*
Scenario: Static and dynamic examples emit example.picked with public metadata
Given static and dynamic examples on OpenAPI and AsyncAPI routes
When each is selected
Then example.picked reports exampleId, route/channel, protocol, once/consumed flags, and correlation

Related spec scenarios: RS.AMG.42, RS.AMG.51
*/
func TestLiveEvents_ExamplePickedStaticAndDynamic(t *testing.T) {
	t.Parallel()

	t.Run("openapi static", func(t *testing.T) {
		srv := newFaultServer(t, 0)
		ts := httptest.NewServer(srv.router)
		defer ts.Close() //nolint:errcheck
		stream := connectStreamAck(t, ts.URL, "types=example.picked")
		envs := streamEnvelopeCollector(stream)

		resp, err := http.Get(ts.URL + "/global")
		require.NoError(t, err)
		_ = resp.Body.Close()

		picked := waitStreamEnvelope(t, envs, 2*time.Second, "openapi example.picked", func(env manageEnvelope) bool {
			return env.Type == "example" && env.Example != nil
		})
		assert.NotEmpty(t, picked.Example.ExampleID)
		assert.Equal(t, "/global", picked.Example.Route)
		assert.Equal(t, "http", picked.Example.Protocol)
		assert.NotEmpty(t, picked.Example.RequestID)
	})

	t.Run("asyncapi static and dynamic", func(t *testing.T) {
		srv := newDynamicReplyServer(t)
		ts := httptest.NewServer(srv.router)
		defer ts.Close() //nolint:errcheck
		stream := connectStreamAck(t, ts.URL, "types=example.picked&channels=/employees")
		envs := streamEnvelopeCollector(stream)

		resp := postJSON(t, ts.URL+"/employees", `{"kind":"xhdr"}`)
		_ = resp.Body.Close()
		staticPick := waitStreamEnvelope(t, envs, 2*time.Second, "async static example.picked", func(env manageEnvelope) bool {
			return env.Type == "example" && env.Example != nil && env.Example.ExampleID != ""
		})
		assert.Equal(t, "/employees", staticPick.Example.Channel)
		assert.Equal(t, "http", staticPick.Example.Protocol)
		assert.False(t, staticPick.Example.Once)
		assert.False(t, staticPick.Example.Consumed)
		assert.NotEmpty(t, staticPick.Example.RequestID)

		addResp := postJSON(t, ts.URL+"/_mock/examples", `{"protocol":"http","channel":"/employees","response":{"code":200,"body":{"source":"dynamic"}}}`)
		var addBody map[string]any
		require.NoError(t, json.NewDecoder(addResp.Body).Decode(&addBody))
		_ = addResp.Body.Close()
		dynamicID, _ := addBody["id"].(string)
		require.NotEmpty(t, dynamicID)

		resp = postJSON(t, ts.URL+"/employees", `{"kind":"xhdr"}`)
		_ = resp.Body.Close()
		dynamicPick := waitStreamEnvelope(t, envs, 2*time.Second, "async dynamic example.picked", func(env manageEnvelope) bool {
			return env.Type == "example" && env.Example != nil && env.Example.ExampleID == dynamicID
		})
		assert.Equal(t, "/employees", dynamicPick.Example.Channel)
		assert.Equal(t, "http", dynamicPick.Example.Protocol)
		assert.False(t, dynamicPick.Example.Once)
		assert.False(t, dynamicPick.Example.Consumed)
	})
}

/*
Scenario: Concurrent one-shot selection reports only the consuming winner
Given a one-shot example and concurrent exchanges competing for it
When all exchanges select concurrently
Then exactly one example.picked reports once+consumed for that example and other exchanges fall through

Related spec scenarios: RS.AMG.43, RS.AMG.42
*/
//nolint:gocyclo // concurrent winners and fallthrough assertion branches
func TestLiveEvents_ExamplePickedOneShotConcurrentWinner(t *testing.T) {
	t.Parallel()

	srv := newFaultServer(t, 0)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck
	stream := connectStreamAck(t, ts.URL, "types=example.picked")
	envs := streamEnvelopeCollector(stream)

	addResp := postJSON(t, ts.URL+"/_mock/examples", `{"path":"/global","method":"GET","once":true,"response":{"code":200,"body":{"source":"once"}}}`)
	require.Equal(t, http.StatusOK, addResp.StatusCode)
	var addBody map[string]any
	require.NoError(t, json.NewDecoder(addResp.Body).Decode(&addBody))
	_ = addResp.Body.Close()
	onceID, _ := addBody["id"].(string)
	require.NotEmpty(t, onceID)

	const n = 12
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := http.Get(ts.URL + "/global")
			if err == nil {
				_ = resp.Body.Close()
			}
		}()
	}
	wg.Wait()

	var consumed int
	var total int
	deadline := time.After(2 * time.Second)
	for total < n {
		select {
		case env := <-envs:
			if env.Type != "example" || env.Example == nil {
				continue
			}
			total++
			if env.Example.ExampleID == onceID && env.Example.Once && env.Example.Consumed {
				consumed++
			}
		case <-deadline:
			t.Fatalf("timed out after %d/%d picked events", total, n)
		}
	}
	assert.Equal(t, 1, consumed, "exactly one selection may consume the one-shot example")
}

/*
Scenario: History order follows acceptance order and seq equals accepted events across sparse stream events
Given a delayed request accepted before a fast request with another live event in between
When both complete and history is read ascending
Then the delayed record sorts first with its accepted seq, matching the accepted envelopes

Related spec scenarios: RS.MAPI.106, RS.MAPI.107, RS.MAPI.108
*/
func TestLiveEvents_HistorySeqAnchoredToAcceptance(t *testing.T) {
	t.Parallel()

	srv := newFaultServer(t, 0)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck
	stream := connectStreamAck(t, ts.URL, "types=request.accepted")
	envs := streamEnvelopeCollector(stream)

	delayedDone := make(chan struct{})
	go func() {
		defer close(delayedDone)
		resp, err := http.Get(ts.URL + "/static-delay")
		if err == nil {
			_ = resp.Body.Close()
		}
	}()
	delayedAccepted := waitStreamEnvelope(t, envs, 2*time.Second, "delayed accepted", func(env manageEnvelope) bool {
		return env.Type == "request" && env.Request != nil && env.Request.Path == "/static-delay"
	})

	// Consume a global sequence between the two acceptances.
	resp := postJSON(t, ts.URL+"/_mock/events", `{"name":"between","payload":{}}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	_ = resp.Body.Close()

	fastResp, err := http.Get(ts.URL + "/global")
	require.NoError(t, err)
	_ = fastResp.Body.Close()
	fastAccepted := waitStreamEnvelope(t, envs, 2*time.Second, "fast accepted", func(env manageEnvelope) bool {
		return env.Type == "request" && env.Request != nil && env.Request.Path == "/global"
	})
	assert.Less(t, delayedAccepted.Seq, fastAccepted.Seq)
	assert.Greater(t, fastAccepted.Seq, delayedAccepted.Seq+1, "an intermediate event makes history seq sparse")
	<-delayedDone
	// Let the delayed handler commit its history record after completion.
	require.Eventually(t, func() bool { return srv.historyStore.Count() == 2 }, 2*time.Second, 10*time.Millisecond)

	histResp, err := http.Get(ts.URL + "/_mock/requests?order=asc")
	require.NoError(t, err)
	var history struct {
		Data []struct {
			Seq uint64 `json:"seq"`
			URL string `json:"url"`
		} `json:"data"`
	}
	require.NoError(t, json.NewDecoder(histResp.Body).Decode(&history))
	_ = histResp.Body.Close()
	require.Len(t, history.Data, 2)
	assert.Contains(t, history.Data[0].URL, "/static-delay", "earlier accepted delayed request sorts first")
	assert.Contains(t, history.Data[1].URL, "/global")
	assert.Equal(t, delayedAccepted.Seq, history.Data[0].Seq)
	assert.Equal(t, fastAccepted.Seq, history.Data[1].Seq)
}

/*
Scenario: Outbound push history records allocate from the global hub counter
Given a server with a real history store
When outbound push records and a live event are recorded
Then their sequences share the global counter and remain unique and increasing

Related spec scenarios: RS.MAPI.106, RS.AMG.53
*/
func TestLiveEvents_OutboundRecordUsesGlobalSequence(t *testing.T) {
	t.Parallel()

	srv := newPushServer(t)
	srv.engine.recordOutbound(asyncapi.ProtocolWS, "/alerts", []byte(`{"n":1}`), 0)
	eventSeq := srv.manageStream.publish(manageEnvelope{Type: "event", Event: &manageEventEnvelope{Name: "x"}})
	srv.engine.recordOutbound(asyncapi.ProtocolWS, "/alerts", []byte(`{"n":2}`), 0)

	records := srv.historyStore.GetAll()
	require.Len(t, records, 2)
	assert.Equal(t, uint64(1), records[0].Seq)
	assert.Equal(t, uint64(2), eventSeq)
	assert.Equal(t, uint64(3), records[1].Seq)
	assert.Equal(t, "out", records[0].Direction)
}

/*
Scenario: Consumer lifecycle envelopes carry full metadata, close details, and form reconnect pairs
Given raw ws and SignalR consumers subscribed to a management stream
When they connect, disconnect through management close controls, and reconnect
Then connected/disconnected envelopes carry full metadata and actual protocol, close details when known, and reconnect is a disconnect/connect pair with no synthesized event

Related spec scenarios: RS.AMG.44, RS.AMG.45, RS.AMG.46
*/
//nolint:gocyclo // ws and SignalR connect/disconnect/reconnect assertion matrix
func TestLiveEvents_ConsumerLifecycleMetadataAndReconnect(t *testing.T) {
	t.Parallel()

	t.Run("raw ws", func(t *testing.T) {
		srv := newPushServer(t)
		ts := httptest.NewServer(srv.router)
		defer ts.Close() //nolint:errcheck
		stream := connectStreamAck(t, ts.URL, "")
		envs := streamEnvelopeCollector(stream)

		wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/alerts?client=1"
		header := http.Header{"X-Test": []string{"yes"}}
		conn, _, err := websocket.DefaultDialer.Dial(wsURL, header)
		require.NoError(t, err)
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, _, _ = conn.ReadMessage()

		connected := waitStreamEnvelope(t, envs, 2*time.Second, "consumer.connected", func(env manageEnvelope) bool {
			return env.Type == "consumer" && env.Consumer != nil && env.Consumer.Action == "connected"
		})
		info := connected.Consumer
		assert.NotEmpty(t, info.ConnectionID)
		assert.Equal(t, "/alerts", info.Channel)
		assert.Equal(t, "ws", info.Protocol)
		assert.Equal(t, "/alerts", info.Path)
		assert.Contains(t, info.Query["client"], "1")
		assert.Contains(t, info.Headers["x-test"], "yes")

		delURL := ts.URL + "/_mock/async/consumers/" + info.ConnectionID + "?code=4001&reason=bye"
		req, err := http.NewRequest(http.MethodDelete, delURL, nil)
		require.NoError(t, err)
		delResp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		_ = delResp.Body.Close()
		require.Equal(t, http.StatusOK, delResp.StatusCode)

		disconnected := waitStreamEnvelope(t, envs, 2*time.Second, "consumer.disconnected", func(env manageEnvelope) bool {
			return env.Type == "consumer" && env.Consumer != nil && env.Consumer.Action == "disconnected"
		})
		assert.Equal(t, info.ConnectionID, disconnected.Consumer.ConnectionID)
		assert.Equal(t, "ws", disconnected.Consumer.Protocol)
		assert.Equal(t, "/alerts", disconnected.Consumer.Path)
		assert.Equal(t, 4001, disconnected.Consumer.CloseCode)
		assert.Equal(t, "bye", disconnected.Consumer.CloseReason)
		assert.Greater(t, disconnected.Seq, connected.Seq)

		conn2, _, err := websocket.DefaultDialer.Dial(wsURL, header)
		require.NoError(t, err)
		defer conn2.Close() //nolint:errcheck
		_ = conn2.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, _, _ = conn2.ReadMessage()
		reconnected := waitStreamEnvelope(t, envs, 2*time.Second, "second consumer.connected", func(env manageEnvelope) bool {
			return env.Type == "consumer" && env.Consumer != nil && env.Consumer.Action == "connected"
		})
		assert.NotEqual(t, info.ConnectionID, reconnected.Consumer.ConnectionID)
		assert.Equal(t, "/alerts", reconnected.Consumer.Channel)
		expectNoStreamEnvelope(t, envs, 150*time.Millisecond, "synthesized reconnect event", func(env manageEnvelope) bool {
			return env.Type == "reconnect"
		})
	})

	t.Run("signalr", func(t *testing.T) {
		doc, err := asyncapi.Parse([]byte(signalRIntegrationDoc))
		require.NoError(t, err)
		srv, err := New(Config{HistorySize: DefaultHistorySize, EnableControlAPI: true}, []loader.SchemaInfo{{Kind: loader.KindAsyncAPI, Async: doc, Prefix: ""}})
		require.NoError(t, err)
		t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
		ts := httptest.NewServer(srv.router)
		defer ts.Close() //nolint:errcheck
		stream := connectStreamAck(t, ts.URL, "")
		envs := streamEnvelopeCollector(stream)

		conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/hub?hub=1", http.Header{"X-Test": []string{"sr"}})
		require.NoError(t, err)
		defer conn.Close() //nolint:errcheck

		connected := waitStreamEnvelope(t, envs, 2*time.Second, "signalr consumer.connected", func(env manageEnvelope) bool {
			return env.Type == "consumer" && env.Consumer != nil && env.Consumer.Action == "connected" && env.Consumer.Protocol == "signalr"
		})
		info := connected.Consumer
		assert.NotEmpty(t, info.ConnectionID)
		assert.Equal(t, "/hub", info.Path)
		assert.Contains(t, info.Query["hub"], "1")
		assert.Contains(t, info.Headers["x-test"], "sr")

		delURL := ts.URL + "/_mock/async/consumers/" + info.ConnectionID + "?code=4002&reason=sr-bye"
		req, err := http.NewRequest(http.MethodDelete, delURL, nil)
		require.NoError(t, err)
		delResp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		_ = delResp.Body.Close()
		require.Equal(t, http.StatusOK, delResp.StatusCode)

		disconnected := waitStreamEnvelope(t, envs, 2*time.Second, "signalr consumer.disconnected", func(env manageEnvelope) bool {
			return env.Type == "consumer" && env.Consumer != nil && env.Consumer.Action == "disconnected" && env.Consumer.ConnectionID == info.ConnectionID
		})
		assert.Equal(t, "signalr", disconnected.Consumer.Protocol)
		assert.Equal(t, "/hub", disconnected.Consumer.Path)
		assert.Contains(t, disconnected.Consumer.Query["hub"], "1")
		assert.Equal(t, 4002, disconnected.Consumer.CloseCode)
		assert.Equal(t, "sr-bye", disconnected.Consumer.CloseReason)
	})
}

/*
Scenario: History remains available while a slow stream subscriber overflows
Given a server with a blocked slow subscriber and a tiny subscriber queue
When a mock request is processed and GET /_mock/requests is queried
Then request processing does not block, the slow subscriber overflows, and the history record remains available with its accepted sequence

Related spec scenarios: RS.MAPI.108, RS.AMG.47
*/
func TestLiveEvents_HistoryIndependentOfSlowSubscriberOverflow(t *testing.T) {
	t.Parallel()

	srv := newFaultServer(t, 0)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	started := make(chan struct{})
	release := make(chan struct{})
	slowWriter := &wsWriter{writeHook: func(messageType int, data []byte) {
		if messageType != websocket.TextMessage {
			return
		}
		select {
		case <-started:
		default:
			close(started)
		}
		<-release
	}}
	srv.manageStream.mu.Lock()
	srv.manageStream.queueCap = 1
	srv.manageStream.mu.Unlock()
	sub := srv.manageStream.add(slowWriter, streamFilter{})
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("slow subscriber did not start writing")
	}

	start := time.Now()
	resp, err := http.Get(ts.URL + "/global")
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Less(t, time.Since(start), 500*time.Millisecond, "request processing must not block on slow subscriber")

	// The slow subscriber must have been removed from the registry on overflow.
	srv.manageStream.mu.RLock()
	_, stillPresent := srv.manageStream.subs[slowWriter]
	srv.manageStream.mu.RUnlock()
	assert.False(t, stillPresent, "overflowed subscriber must be removed")
	close(release)
	sub.stop()

	histResp, err := http.Get(ts.URL + "/_mock/requests")
	require.NoError(t, err)
	var history struct {
		Data []struct {
			Seq uint64 `json:"seq"`
			URL string `json:"url"`
		} `json:"data"`
	}
	require.NoError(t, json.NewDecoder(histResp.Body).Decode(&history))
	_ = histResp.Body.Close()
	require.Len(t, history.Data, 1)
	assert.Contains(t, history.Data[0].URL, "/global")
	assert.Greater(t, history.Data[0].Seq, uint64(0))
}

/*
Scenario: Async delayed reply emits response.sent at actual write completion
Given an AsyncAPI HTTP channel with a delayed dynamic reply
When a request is handled
Then request.accepted arrives immediately and response.sent arrives only after the reply delay at write completion

Related spec scenarios: RS.AMG.40
*/
func TestLiveEvents_AsyncHTTPDelayedResponseSentTiming(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck
	stream := connectStreamAck(t, ts.URL, "types=request.accepted,response.sent")
	envs := streamEnvelopeCollector(stream)

	addResp := postJSON(t, ts.URL+"/_mock/examples", `{"protocol":"http","channel":"/employees","delay":"150ms","response":{"code":200,"body":{"source":"delayed-dynamic"}}}`)
	require.Equal(t, http.StatusOK, addResp.StatusCode)
	_ = addResp.Body.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		resp := postJSON(t, ts.URL+"/employees", `{"kind":"anything"}`)
		_ = resp.Body.Close()
	}()
	accepted := waitStreamEnvelope(t, envs, 2*time.Second, "delayed async accepted", func(env manageEnvelope) bool {
		return env.Type == "request" && env.Request != nil && env.Request.Protocol == "http"
	})
	acceptedAt := time.Now()
	sent := waitStreamEnvelope(t, envs, 2*time.Second, "delayed async response.sent", func(env manageEnvelope) bool {
		return env.Type == "response" && env.Response != nil && env.Response.RequestID == accepted.Request.RequestID
	})
	assert.GreaterOrEqual(t, time.Since(acceptedAt), 100*time.Millisecond, "response.sent must wait for the actual delayed write")
	assert.Equal(t, 150, sent.Response.DelayMs)
	assert.Equal(t, `{"source":"delayed-dynamic"}`, sent.Response.RawBody)
	<-done
}

/*
Scenario: Raw ws ack and SignalR error completions emit response.sent after their writes
Given a ws send channel with no reply message and a SignalR operation with no message examples
When an inbound ws frame and a SignalR invocation are handled
Then both write an ack/error completion and emit response.sent after that write completes

Related spec scenarios: RS.AMG.40
*/
func TestLiveEvents_AckAndErrorResponseSent(t *testing.T) {
	t.Parallel()

	const wsAckDoc = `asyncapi: 3.0.0
info:
  title: Ack
  version: 1.0.0
channels:
  echo:
    address: /echo
    bindings:
      ws:
        method: GET
operations:
  sendEcho:
    action: send
    channel:
      $ref: '#/channels/echo'
`
	t.Run("ws ack", func(t *testing.T) {
		doc, err := asyncapi.Parse([]byte(wsAckDoc))
		require.NoError(t, err)
		srv, err := New(Config{HistorySize: DefaultHistorySize, EnableControlAPI: true}, []loader.SchemaInfo{{Kind: loader.KindAsyncAPI, Async: doc, Prefix: ""}})
		require.NoError(t, err)
		t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
		ts := httptest.NewServer(srv.router)
		defer ts.Close() //nolint:errcheck
		stream := connectStreamAck(t, ts.URL, "")
		envs := streamEnvelopeCollector(stream)

		conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/echo", nil)
		require.NoError(t, err)
		defer conn.Close() //nolint:errcheck
		require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"hello":"world"}`)))
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, frame, err := conn.ReadMessage()
		require.NoError(t, err)
		assert.Equal(t, `{}`, string(frame))

		accepted := waitStreamEnvelope(t, envs, 2*time.Second, "ws ack accepted", func(env manageEnvelope) bool {
			return env.Type == "request" && env.Request != nil && env.Request.Protocol == "ws"
		})
		sent := waitStreamEnvelope(t, envs, 2*time.Second, "ws ack response.sent", func(env manageEnvelope) bool {
			return env.Type == "response" && env.Response != nil && env.Response.RequestID == accepted.Request.RequestID
		})
		assert.Equal(t, `{}`, sent.Response.RawBody)
	})

	const signalREmptyDoc = `asyncapi: 3.0.0
info:
  title: Empty Hub
  version: 1.0.0
x-signalr:
  path: /hub
channels:
  feed:
    address: feed
    bindings:
      ws:
        method: GET
operations:
  emptyOp:
    action: send
    channel:
      $ref: '#/channels/feed'
`
	t.Run("signalr error completion", func(t *testing.T) {
		doc, err := asyncapi.Parse([]byte(signalREmptyDoc))
		require.NoError(t, err)
		srv, err := New(Config{HistorySize: DefaultHistorySize, EnableControlAPI: true}, []loader.SchemaInfo{{Kind: loader.KindAsyncAPI, Async: doc, Prefix: ""}})
		require.NoError(t, err)
		t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
		ts := httptest.NewServer(srv.router)
		defer ts.Close() //nolint:errcheck
		stream := connectStreamAck(t, ts.URL, "")
		envs := streamEnvelopeCollector(stream)

		conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/hub", nil)
		require.NoError(t, err)
		defer conn.Close() //nolint:errcheck
		require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"protocol":"json","version":1}`)))
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, _, err = conn.ReadMessage()
		require.NoError(t, err)
		require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"type":1,"invocationId":"1","target":"emptyOp","arguments":[{}]}`+"\x1e")))
		_, _, err = conn.ReadMessage()
		require.NoError(t, err)

		accepted := waitStreamEnvelope(t, envs, 2*time.Second, "signalr error accepted", func(env manageEnvelope) bool {
			return env.Type == "request" && env.Request != nil && env.Request.Protocol == "signalr"
		})
		sent := waitStreamEnvelope(t, envs, 2*time.Second, "signalr error response.sent", func(env manageEnvelope) bool {
			return env.Type == "response" && env.Response != nil && env.Response.RequestID == accepted.Request.RequestID
		})
		assert.Contains(t, sent.Response.RawBody, "operation has no message examples")
	})
}

/*
Scenario: JSON-RPC exchanges emit accepted and sent with history anchored to accepted seq
Given a configured JSON-RPC gateway and a stream subscriber
When a delayed procedure is invoked
Then request.accepted precedes the delayed response.sent and the history record carries the accepted requestId and seq

Related spec scenarios: RS.AMG.37, RS.AMG.38, RS.MAPI.106
*/
func TestLiveEvents_RPCAcceptedAndResponse(t *testing.T) {
	t.Parallel()

	spec := mustOpenAPISpec(t, rpcDelayDropSpec)
	srv, err := New(Config{HistorySize: DefaultHistorySize, EnableControlAPI: true}, []loader.SchemaInfo{{Kind: loader.KindOpenAPI, Spec: spec, Prefix: ""}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck
	stream := connectStreamAck(t, ts.URL, "")
	envs := streamEnvelopeCollector(stream)

	done := make(chan struct{})
	go func() {
		defer close(done)
		resp := postJSON(t, ts.URL+"/rpc", `{"jsonrpc":"2.0","id":1,"method":"slow","params":{}}`)
		_ = resp.Body.Close()
	}()
	accepted := waitStreamEnvelope(t, envs, 2*time.Second, "rpc request.accepted", func(env manageEnvelope) bool {
		return env.Type == "request" && env.Request != nil && env.Request.Action == "accepted"
	})
	assert.Equal(t, "POST", accepted.Request.Method)
	assert.NotEmpty(t, accepted.Request.RequestID)
	select {
	case <-done:
		t.Fatal("RPC completed before request.accepted was delivered")
	default:
	}
	sent := waitStreamEnvelope(t, envs, 2*time.Second, "rpc response.sent", func(env manageEnvelope) bool {
		return env.Type == "response" && env.Response != nil && env.Response.RequestID == accepted.Request.RequestID
	})
	assert.Equal(t, 200, sent.Response.StatusCode)
	<-done

	records := srv.historyStore.GetAll()
	require.Len(t, records, 1)
	assert.Equal(t, accepted.Seq, records[0].Seq)
	assert.Equal(t, accepted.Request.RequestID, records[0].ID)
}

/*
Scenario: response.sent is suppressed when the transport write fails
Given a writer whose connection cannot write and a SignalR hub with a response hook
When a completion write fails and then succeeds via a write hook
Then no response.sent is emitted for the failed write and one is emitted for the success

Related spec scenarios: RS.AMG.40, RS.AMG.41
*/
func TestLiveEvents_ResponseSentSuppressedOnWriteFailure(t *testing.T) {
	t.Parallel()

	var emitted []responseObservation
	hub := &signalRHub{hooks: builtInHooks{
		OnResponse: func(_ *exchangeContext, obs responseObservation) {
			emitted = append(emitted, obs)
		},
	}}
	ex := &exchangeContext{RequestID: "req-1"}
	sc := &signalRConnection{id: "conn-1", writer: &wsWriter{}, path: "/hub"}
	hub.writeCompletionWithExchange(sc, "1", "boom", ex)
	assert.Empty(t, emitted, "a failed transport write must not emit response.sent")

	sc.writer = &wsWriter{writeHook: func(int, []byte) {}}
	hub.writeCompletionWithExchange(sc, "2", "boom", ex)
	require.Len(t, emitted, 1)

	assert.False(t, (&wsWriter{}).write([]byte("x")))
	assert.True(t, (&wsWriter{writeHook: func(int, []byte) {}}).write([]byte("x")))
}
