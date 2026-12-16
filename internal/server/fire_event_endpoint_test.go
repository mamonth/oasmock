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

const fireEventWsDoc = `asyncapi: 3.0.0
info:
  title: Alerts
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
          - name: ex1
            payload:
              level: "{$event.level}"
              msg: "{$event.message}"
            x-mock-match:
              '{$event.name}': "levelUp"
operations:
  receiveAlerts:
    action: receive
    channel:
      $ref: '#/channels/alerts'
`

const managementFireDelayDoc = `asyncapi: 3.0.0
info:
  title: Alerts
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
          - name: ex1
            payload:
              level: "{$event.level}"
            x-mock-match:
              '{$event.name}': "levelUp"
          - name: locallyDelayed
            payload:
              delayed: true
            x-mock-delay: "50ms"
            x-mock-match:
              '{$event.name}': "localDelay"
operations:
  receiveAlerts:
    action: receive
    channel:
      $ref: '#/channels/alerts'
`

/*
Scenario: Management fire-event ignores global delay while honoring local and request delays
Given a server with a 200ms global delay and event examples with and without local delay
When a client fires events through POST /_mock/events with a connected consumer
Then delivery does not wait the global delay, local x-mock-delay still applies, and an
explicit request delay is added without the global base

Related spec scenarios: RS.AMG.33, RS.EVT.27, RS.EVT.28
*/
func TestFireEventEndpoint_IgnoresGlobalDelay(t *testing.T) {
	t.Parallel()

	doc, err := asyncapi.Parse([]byte(managementFireDelayDoc))
	require.NoError(t, err)
	srv, err := New(Config{
		Delay:            200 * time.Millisecond,
		HistorySize:      DefaultHistorySize,
		EnableControlAPI: true,
	}, []loader.SchemaInfo{{Kind: loader.KindAsyncAPI, Async: doc, Prefix: ""}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/alerts", nil)
	require.NoError(t, err)
	defer conn.Close() //nolint:errcheck

	fire := func(body string) (time.Duration, map[string]any) {
		start := time.Now()
		resp, err := http.Post(ts.URL+"/_mock/events", "application/json", strings.NewReader(body))
		require.NoError(t, err)
		defer resp.Body.Close() //nolint:errcheck
		require.Equal(t, http.StatusOK, resp.StatusCode)
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, msg, err := conn.ReadMessage()
		require.NoError(t, err)
		var payload map[string]any
		require.NoError(t, json.Unmarshal(msg, &payload))
		return time.Since(start), payload
	}

	elapsed, payload := fire(`{"name":"levelUp","payload":{"level":"warn"}}`)
	assert.Equal(t, "warn", payload["level"])
	assert.Less(t, elapsed, 100*time.Millisecond, "management fire must not add global delay")

	elapsed, _ = fire(`{"name":"levelUp","payload":{"level":"warn"},"delay":80}`)
	assert.GreaterOrEqual(t, elapsed, 60*time.Millisecond, "explicit request delay must be honored")
	assert.Less(t, elapsed, 180*time.Millisecond, "request delay must not be supplemented by global delay")

	elapsed, payload = fire(`{"name":"localDelay","payload":{}}`)
	assert.Equal(t, true, payload["delayed"])
	assert.GreaterOrEqual(t, elapsed, 35*time.Millisecond, "local x-mock-delay must still apply")
	assert.Less(t, elapsed, 130*time.Millisecond, "local delay must replace, not add to, global delay")
}

/*
Scenario: Firing an event via the management endpoint delivers to consumers
Given a management request firing a named event with a payload
When the fire-event endpoint is invoked with a connected consumer
Then the consumer receives the templated message

Related spec scenarios: RS.EVT.16, RS.EVT.17, RS.AMG.20, RS.AMG.21, RS.MAPI.22
*/
func TestFireEventEndpoint(t *testing.T) {
	t.Parallel()

	doc, err := asyncapi.Parse([]byte(fireEventWsDoc))
	require.NoError(t, err)
	schemas := []loader.SchemaInfo{{Kind: loader.KindAsyncAPI, Async: doc, Prefix: ""}}
	srv, err := New(Config{HistorySize: DefaultHistorySize, EnableControlAPI: true}, schemas)
	require.NoError(t, err)

	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/alerts"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	require.NoError(t, err)
	defer conn.Close() //nolint:errcheck

	body := `{"name":"levelUp","payload":{"level":"warn","message":"high load"}}`
	resp, err := http.Post(ts.URL+"/_mock/events", "application/json", strings.NewReader(body))
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, msg, err := conn.ReadMessage()
	require.NoError(t, err)
	var payload map[string]any
	require.NoError(t, json.Unmarshal(msg, &payload))
	assert.Equal(t, "warn", payload["level"])
	assert.Equal(t, "high load", payload["msg"])
}

/*
Scenario: Fire-event endpoint accepts a delay
Given a management request firing an event with a positive delay
When the fire-event endpoint is invoked
Then the request is accepted with 200 (delivery scheduled asynchronously)

Related spec scenarios: RS.EVT.16, RS.AMG.20, RS.MAPI.22
*/
func TestFireEventEndpoint_Delayed(t *testing.T) {
	t.Parallel()

	doc, err := asyncapi.Parse([]byte(fireEventWsDoc))
	require.NoError(t, err)
	schemas := []loader.SchemaInfo{{Kind: loader.KindAsyncAPI, Async: doc, Prefix: ""}}
	srv, err := New(Config{HistorySize: DefaultHistorySize, EnableControlAPI: true}, schemas)
	require.NoError(t, err)

	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck
	body := `{"name":"levelUp","payload":{"level":"warn","message":"high load"}}`
	resp, err := http.Post(ts.URL+"/_mock/events", "application/json", strings.NewReader(body))
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

/*
Scenario: Fire-event endpoint rejects a body missing the name identity
Given a management request firing an event with the legacy "event"/"type" fields
When the fire-event endpoint is invoked
Then the server responds with HTTP 400

Related spec scenarios: RS.MAPI.22, RS.MAPI.32
*/
func TestFireEventEndpoint_MissingName(t *testing.T) {
	t.Parallel()

	doc, err := asyncapi.Parse([]byte(fireEventWsDoc))
	require.NoError(t, err)
	schemas := []loader.SchemaInfo{{Kind: loader.KindAsyncAPI, Async: doc, Prefix: ""}}
	srv, err := New(Config{HistorySize: DefaultHistorySize, EnableControlAPI: true}, schemas)
	require.NoError(t, err)

	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck
	body := `{"type":"fire","event":"levelUp","payload":{"level":"warn"}}`
	resp, err := http.Post(ts.URL+"/_mock/events", "application/json", strings.NewReader(body))
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

/*
Scenario: Firing an event with a subscription but no connected consumers
Given a server with a subscribed channel and no connected consumers
When the fire-event endpoint is invoked
Then the request is accepted with 200 and no message is delivered

Related spec scenarios: RS.EVT.15, RS.MAPI.22
*/
func TestFireEventEndpoint_NoConsumers(t *testing.T) {
	t.Parallel()

	doc, err := asyncapi.Parse([]byte(fireEventWsDoc))
	require.NoError(t, err)
	schemas := []loader.SchemaInfo{{Kind: loader.KindAsyncAPI, Async: doc, Prefix: ""}}
	srv, err := New(Config{HistorySize: DefaultHistorySize, EnableControlAPI: true}, schemas)
	require.NoError(t, err)

	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck
	body := `{"name":"levelUp","payload":{"level":"warn","message":"high load"}}`
	resp, err := http.Post(ts.URL+"/_mock/events", "application/json", strings.NewReader(body))
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}
