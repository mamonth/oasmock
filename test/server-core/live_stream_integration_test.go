package servercore_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mamonth/oasmock/test/_shared/clihelper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const liveStreamOpenAPIDoc = `openapi: 3.0.3
info:
  title: Live Stream API
  version: 1.0.0
paths:
  /orders:
    get:
      responses:
        '200':
          description: OK
          content:
            application/json:
              examples:
                default:
                  value:
                    ok: true
    post:
      responses:
        '200':
          description: OK
          content:
            application/json:
              examples:
                default:
                  value:
                    created: true
  /users:
    get:
      responses:
        '200':
          description: OK
          content:
            application/json:
              examples:
                default:
                  value:
                    users: []
`

const liveStreamAsyncAPIDoc = `asyncapi: 3.0.0
info:
  title: Live Alerts
  version: 1.0.0
channels:
  alerts:
    address: /alerts
    bindings:
      ws:
        method: GET
    messages:
      alertMsg:
        examples:
          - name: default
            payload:
              level: info
              msg: default
          - name: levelUp
            payload:
              level: "{$event.level}"
              msg: "{$event.msg}"
            x-mock-match:
              '{$event.name}': "levelUp"
operations:
  receiveAlerts:
    action: receive
    channel:
      $ref: '#/channels/alerts'
`

type liveEnvelope struct {
	Type     string         `json:"type"`
	TS       int64          `json:"ts"`
	Seq      uint64         `json:"seq"`
	Event    map[string]any `json:"event"`
	Push     map[string]any `json:"push"`
	Consumer map[string]any `json:"consumer"`
	Request  map[string]any `json:"request"`
	Response map[string]any `json:"response"`
	Example  map[string]any `json:"example"`
}

func startLiveStreamServer(t *testing.T) int {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	dir := t.TempDir()
	openapiPath := filepath.Join(dir, "live-openapi.yaml")
	require.NoError(t, os.WriteFile(openapiPath, []byte(liveStreamOpenAPIDoc), 0o644))
	asyncPath := filepath.Join(dir, "live-asyncapi.yaml")
	require.NoError(t, os.WriteFile(asyncPath, []byte(liveStreamAsyncAPIDoc), 0o644))

	cmd, _, port := clihelper.Cmd(t).
		SetSchema(openapiPath, "").
		SetSchema(asyncPath, "").
		Run()
	t.Cleanup(func() { clihelper.StopServer(t, cmd) })
	if !clihelper.WaitForServer(t, port, 3*time.Second) {
		t.Fatal("server did not start within timeout")
	}
	return port
}

func liveDialStream(t *testing.T, port int, query string) *websocket.Conn {
	t.Helper()
	endpoint := fmt.Sprintf("ws://localhost:%d/_mock/stream", port)
	if query != "" {
		endpoint += "?" + query
	}
	conn, _, err := websocket.DefaultDialer.Dial(endpoint, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, raw, err := conn.ReadMessage()
	require.NoError(t, err)
	var env liveEnvelope
	require.NoError(t, json.Unmarshal(raw, &env))
	require.Equal(t, "subscribed", env.Type)
	require.Zero(t, env.Seq)
	require.NotContains(t, string(raw), `"seq"`)
	return conn
}

func liveCollect(conn *websocket.Conn) <-chan liveEnvelope {
	ch := make(chan liveEnvelope, 256)
	go func() {
		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var env liveEnvelope
			if json.Unmarshal(raw, &env) == nil {
				ch <- env
			}
		}
	}()
	return ch
}

func liveWait(t *testing.T, ch <-chan liveEnvelope, timeout time.Duration, what string, match func(liveEnvelope) bool) liveEnvelope {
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

func liveDo(t *testing.T, method, url, body string) *http.Response {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, url, reader)
	require.NoError(t, err)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	return resp
}

/*
Scenario: Live stream end-to-end request lifecycle, plural filters, one-shot selection, and no replay
Given a CLI server with OpenAPI and AsyncAPI schemas and a live stream subscriber
When a once example is selected, filtered requests occur, and events fire
Then subscribed is first, no earlier events replay, accepted/example/sent envelopes share increasing seq, filters combine correctly, and only the one-shot winner reports consumed

Related spec scenarios: RS.AMG.35, RS.AMG.36, RS.AMG.37, RS.AMG.39, RS.AMG.42, RS.AMG.43, RS.AMG.48, RS.AMG.49, RS.AMG.51, RS.AMG.52, RS.AMG.53
*/
//nolint:gocyclo // end-to-end live stream assertion branches
func TestIntegration_LiveStreamRequestLifecycleFiltersAndOneShot(t *testing.T) {
	t.Parallel()

	port := startLiveStreamServer(t)
	base := fmt.Sprintf("http://localhost:%d", port)

	// Fire an event before any stream subscriber exists (no replay).
	resp := liveDo(t, http.MethodPost, base+"/_mock/events", `{"name":"before","payload":{"msg":"old"}}`)
	_ = resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	conn := liveDialStream(t, port, "types=request.*,response.*,example.*&methods=GET&paths=/orders&protocols=http")
	envs := liveCollect(conn)

	// Register a one-shot dynamic example on /orders.
	resp = liveDo(t, http.MethodPost, base+"/_mock/examples", `{"path":"/orders","method":"GET","once":true,"response":{"code":200,"body":{"who":"once"}}}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var add map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&add))
	_ = resp.Body.Close()
	onceID, _ := add["id"].(string)
	require.NotEmpty(t, onceID)

	resp = liveDo(t, http.MethodGet, base+"/orders", "")
	_ = resp.Body.Close()
	accepted := liveWait(t, envs, 3*time.Second, "request.accepted", func(env liveEnvelope) bool {
		return env.Type == "request" && env.Request["action"] == "accepted"
	})
	assert.Equal(t, "GET", accepted.Request["method"])
	assert.Equal(t, "/orders", accepted.Request["resolvedPath"])
	reqID, _ := accepted.Request["requestId"].(string)
	require.NotEmpty(t, reqID)

	picked := liveWait(t, envs, 3*time.Second, "example.picked winner", func(env liveEnvelope) bool {
		return env.Type == "example" && env.Example["requestId"] == reqID
	})
	assert.Equal(t, onceID, picked.Example["exampleId"])
	assert.Equal(t, true, picked.Example["once"])
	assert.Equal(t, true, picked.Example["consumed"])
	assert.Equal(t, "/orders", picked.Example["route"])
	assert.Equal(t, "http", picked.Example["protocol"])

	sent := liveWait(t, envs, 3*time.Second, "response.sent", func(env liveEnvelope) bool {
		return env.Type == "response" && env.Response["requestId"] == reqID
	})
	assert.Equal(t, float64(200), sent.Response["statusCode"])
	assert.Equal(t, `{"who":"once"}`, sent.Response["rawBody"])
	assert.Greater(t, sent.Seq, picked.Seq)
	assert.Greater(t, picked.Seq, accepted.Seq)

	// Second GET /orders falls through to the static example (not consumed).
	resp = liveDo(t, http.MethodGet, base+"/orders", "")
	_ = resp.Body.Close()
	secondAccepted := liveWait(t, envs, 3*time.Second, "second accepted", func(env liveEnvelope) bool {
		return env.Type == "request" && env.Request["requestId"] != reqID
	})
	secondReqID, _ := secondAccepted.Request["requestId"].(string)
	secondPick := liveWait(t, envs, 3*time.Second, "fallback example.picked", func(env liveEnvelope) bool {
		return env.Type == "example" && env.Example["requestId"] == secondReqID
	})
	assert.NotEqual(t, onceID, secondPick.Example["exampleId"])
	assert.Equal(t, false, secondPick.Example["once"])
	assert.Equal(t, false, secondPick.Example["consumed"])

	// A POST /orders violates methods=GET and a GET /users violates paths=/orders,
	// so neither lifecycle event may reach this filtered subscriber.
	resp = liveDo(t, http.MethodPost, base+"/orders", `{"x":1}`)
	_ = resp.Body.Close()
	resp = liveDo(t, http.MethodGet, base+"/users", "")
	_ = resp.Body.Close()
	quietEnd := time.After(300 * time.Millisecond)
	for {
		select {
		case env := <-envs:
			if env.Type == "request" && env.Request["method"] == "POST" {
				t.Fatalf("method filter leaked POST envelope: %+v", env)
			}
			if env.Type == "request" && env.Request["resolvedPath"] == "/users" {
				t.Fatalf("path filter leaked /users envelope: %+v", env)
			}
		case <-quietEnd:
			goto afterQuiet
		}
	}
afterQuiet:
}

/*
Scenario: Live stream consumer lifecycle reports full metadata, close details, and reconnect pairs
Given a CLI server and an unfiltered live stream subscriber
When a raw ws consumer connects, is force-disconnected with code/reason, and reconnects
Then connected/disconnected envelopes carry full metadata and actual protocol, and reconnect is a disconnected/connected pair with increasing global seq and no synthesized event

Related spec scenarios: RS.AMG.44, RS.AMG.45, RS.AMG.46, RS.AMG.53, RS.AMG.38
*/
func TestIntegration_LiveStreamConsumerLifecycleAndReconnect(t *testing.T) {
	t.Parallel()

	port := startLiveStreamServer(t)
	base := fmt.Sprintf("http://localhost:%d", port)
	conn := liveDialStream(t, port, "")
	envs := liveCollect(conn)

	header := http.Header{"X-Test": []string{"yes"}}
	wsConn, _, err := websocket.DefaultDialer.Dial(fmt.Sprintf("ws://localhost:%d/alerts?client=1", port), header)
	require.NoError(t, err)
	defer wsConn.Close() //nolint:errcheck
	_ = wsConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, _, _ = wsConn.ReadMessage()

	connected := liveWait(t, envs, 3*time.Second, "consumer.connected", func(env liveEnvelope) bool {
		return env.Type == "consumer" && env.Consumer["action"] == "connected"
	})
	info := connected.Consumer
	connID, _ := info["connectionId"].(string)
	require.NotEmpty(t, connID)
	assert.Equal(t, "/alerts", info["channel"])
	assert.Equal(t, "ws", info["protocol"])
	assert.Equal(t, "/alerts", info["path"])
	assert.Contains(t, info["query"].(map[string]any)["client"], "1")
	assert.Contains(t, info["headers"].(map[string]any)["x-test"], "yes")

	resp := liveDo(t, http.MethodDelete, base+"/_mock/async/consumers/"+connID+"?code=4001&reason=bye", "")
	_ = resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	disconnected := liveWait(t, envs, 3*time.Second, "consumer.disconnected", func(env liveEnvelope) bool {
		return env.Type == "consumer" && env.Consumer["action"] == "disconnected"
	})
	assert.Equal(t, connID, disconnected.Consumer["connectionId"])
	assert.Equal(t, "ws", disconnected.Consumer["protocol"])
	assert.Equal(t, float64(4001), disconnected.Consumer["closeCode"])
	assert.Equal(t, "bye", disconnected.Consumer["closeReason"])
	assert.Greater(t, disconnected.Seq, connected.Seq)

	// Reconnect: expected pair is disconnected then connected for the new id,
	// with no synthesized reconnect envelope.
	wsConn2, _, err := websocket.DefaultDialer.Dial(fmt.Sprintf("ws://localhost:%d/alerts?client=2", port), header)
	require.NoError(t, err)
	defer wsConn2.Close() //nolint:errcheck
	_ = wsConn2.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, _, _ = wsConn2.ReadMessage()
	reconnected := liveWait(t, envs, 3*time.Second, "reconnected", func(env liveEnvelope) bool {
		return env.Type == "consumer" && env.Consumer["action"] == "connected"
	})
	assert.NotEqual(t, connID, reconnected.Consumer["connectionId"])
	assert.Greater(t, reconnected.Seq, disconnected.Seq)

	quiet := time.After(150 * time.Millisecond)
	for {
		select {
		case env := <-envs:
			assert.NotEqual(t, "reconnect", env.Type)
		case <-quiet:
			return
		}
	}
}

/*
Scenario: History snapshots stay available without subscribers and despite a slow overflowing subscriber
Given a CLI server with no stream subscriber and then a slow subscriber that stops reading
When mock requests run and many live events overflow the slow subscriber queue
Then GET /_mock/requests remains available with sparse records matching the accepted live sequences and the slow subscriber is closed with code 1013

Related spec scenarios: RS.MAPI.106, RS.MAPI.107, RS.MAPI.108, RS.AMG.47
*/
func TestIntegration_HistoryWithNoSubscriberAndSlowSubscriberOverflow(t *testing.T) {
	t.Parallel()

	port := startLiveStreamServer(t)
	base := fmt.Sprintf("http://localhost:%d", port)

	// No stream subscriber: history still records and carries the global seq.
	resp := liveDo(t, http.MethodGet, base+"/orders", "")
	_ = resp.Body.Close()
	history := fetchLiveHistory(t, base)
	require.Len(t, history, 1)
	noSubSeq := history[0].Seq
	assert.Greater(t, noSubSeq, uint64(0))
	assert.Contains(t, history[0].URL, "/orders")

	// Open a slow subscriber, consume subscribed, then stop reading.
	slow, _, err := websocket.DefaultDialer.Dial(fmt.Sprintf("ws://localhost:%d/_mock/stream?types=event", port), nil)
	require.NoError(t, err)
	defer slow.Close() //nolint:errcheck
	_, _, err = slow.ReadMessage()
	require.NoError(t, err)

	// Publish large event envelopes without reading the slow socket. The
	// bounded subscriber queue overflows and the publisher must keep working.
	payload := strings.Repeat("x", 200_000)
	body := fmt.Sprintf(`{"name":"big","payload":{"data":%q}}`, payload)
	for i := 0; i < 100; i++ {
		resp = liveDo(t, http.MethodPost, base+"/_mock/events", body)
		_ = resp.Body.Close()
		require.Equal(t, http.StatusOK, resp.StatusCode)
	}

	// A mock request still completes and history records it with a sparse seq.
	resp = liveDo(t, http.MethodGet, base+"/orders", "")
	_ = resp.Body.Close()
	resp = liveDo(t, http.MethodGet, base+"/users", "")
	_ = resp.Body.Close()
	history = fetchLiveHistory(t, base)
	require.Len(t, history, 3)
	assert.Greater(t, history[1].Seq, noSubSeq, "history seq stays aligned with global live sequence")
	assert.Greater(t, history[2].Seq, history[1].Seq)

	// Drain the slow subscriber until the server closes it; the close code
	// makes the incomplete stream observable.
	_ = slow.SetReadDeadline(time.Now().Add(5 * time.Second))
	var closeErr *websocket.CloseError
	for {
		_, _, readErr := slow.ReadMessage()
		if readErr == nil {
			continue
		}
		if errors.As(readErr, &closeErr) {
			break
		}
		t.Fatalf("slow subscriber closed without a 1013 close frame: %v", readErr)
	}
	assert.Equal(t, websocket.CloseTryAgainLater, closeErr.Code)
}

type liveHistoryItem struct {
	Seq uint64 `json:"seq"`
	URL string `json:"url"`
}

func fetchLiveHistory(t *testing.T, base string) []liveHistoryItem {
	t.Helper()
	resp, err := http.Get(base + "/_mock/requests?order=asc")
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var payload struct {
		Data []liveHistoryItem `json:"data"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&payload))
	return payload.Data
}
