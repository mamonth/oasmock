package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mamonth/oasmock/internal/asyncapi"
	"github.com/mamonth/oasmock/internal/loader"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// asyncHTTPDoc is a minimal AsyncAPI document with one HTTP channel served by
// the http protocol adapter.
const asyncHTTPDoc = `asyncapi: 3.0.0
info:
  title: HTTP Events
  version: 1.0.0
channels:
  employees:
    address: /employees
    messages:
      emplMsg:
        examples:
          - payload:
              id: 1
operations:
  getEmployees:
    action: send
    channel:
      $ref: '#/channels/employees'
    bindings:
      http:
        method: GET
`

// newAsyncHTTPServer builds a server with a real history store and one AsyncAPI
// HTTP channel.
func newAsyncHTTPServer(t *testing.T) *Server {
	t.Helper()
	doc, err := asyncapi.Parse([]byte(asyncHTTPDoc))
	require.NoError(t, err)
	srv, err := New(Config{HistorySize: DefaultHistorySize, EnableControlAPI: true}, []loader.SchemaInfo{{
		Kind:  loader.KindAsyncAPI,
		Async: doc,
	}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	return srv
}

/*
Scenario: An AsyncAPI HTTP exchange is recorded exactly once
Given a server serving an AsyncAPI HTTP channel
When the channel is invoked through the router
Then exactly one history record is produced (no middleware duplicate) with
protocol=http, direction=in, and the concrete resolved path

Related spec scenarios: RS.ATM.15, RS.ATM.19, RS.ATM.21
*/
func TestServer_AsyncHTTPRecordedOnce(t *testing.T) {
	t.Parallel()

	srv := newAsyncHTTPServer(t)

	rec := httptest.NewRecorder()
	srv.router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/employees", nil))
	require.Equal(t, http.StatusOK, rec.Code)

	records := srv.historyStore.GetAll()
	require.Len(t, records, 1, "async HTTP exchange must be recorded exactly once")
	assert.Equal(t, "async", records[0].Method)
	assert.Equal(t, asyncapi.ProtocolHTTP, records[0].Protocol)
	assert.Equal(t, "in", records[0].Direction)
	assert.Equal(t, "/employees", records[0].ResolvedPath)
}

/*
Scenario: Management requests are excluded from request history
Given a server with the control API enabled
When a management endpoint is called
Then the call does not appear in history

Related spec scenarios: RS.MAPI.50
*/
func TestServer_ManagementTrafficExcludedFromHistory(t *testing.T) {
	t.Parallel()

	srv := newAsyncHTTPServer(t)

	rec := httptest.NewRecorder()
	srv.router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/_mock/requests", nil))
	require.Equal(t, http.StatusOK, rec.Code)

	assert.Zero(t, srv.historyStore.Count(), "management traffic must not be recorded")
}

/*
Scenario: A SignalR invocation is recorded with the signalr protocol
Given a SignalR hub with an exchange recorder installed
When an invocation renders a message
Then the recorder observes protocol=signalr and the concrete connection path

Related spec scenarios: RS.ATM.19, RS.ATM.22
*/
func TestSignalRHub_RecordsInvocation(t *testing.T) {
	t.Parallel()

	renderer := &signalRTestRenderer{}
	hub := newSignalRHub(renderer, nil, "")
	hub.path = "/hub"
	hub.ops["echo"] = &asyncapi.Operation{
		ID:      "echo",
		Channel: &asyncapi.Channel{Address: "/alerts"},
		Messages: []*asyncapi.Message{{
			Examples: []*asyncapi.Example{{Payload: map[string]any{"ok": true}}},
		}},
	}

	var got InboundMessage
	var gotAddress string
	hub.setExchangeRecorder(func(in InboundMessage, address string, status int, responseBody []byte, meta exchangeMeta) {
		got = in
		gotAddress = address
	})

	sc := &signalRConnection{id: "conn-1", writer: &wsWriter{}, path: "/hub"}
	hub.handleInvocation(sc, signalREnvelope{
		InvocationID: "1",
		Target:       "echo",
		Arguments:    []any{map[string]any{"x": 1}},
	})

	assert.Equal(t, asyncapi.ProtocolSignalR, got.Protocol)
	assert.Equal(t, "/hub", got.ResolvedPath)
	assert.Equal(t, "conn-1", got.ConnectionID)
	assert.Equal(t, "/alerts", gotAddress)
}

// signalRTestRenderer renders one message for every RenderMessageSpecs call.
type signalRTestRenderer struct {
	stubMessageRenderer
}

func (r *signalRTestRenderer) RenderMessageSpecs([]*loader.MessageSpec, string, string, InboundMessage) (int, []byte, error) {
	return 1, []byte(`{"ok":true}`), nil
}

/*
Scenario: Outbound pushes are recorded with the consumer protocol
Given a delivery engine with an outbound recorder and ws/signalr consumers
When a periodic message is delivered
Then one outbound record is produced per consumer protocol

Related spec scenarios: RS.ATM.20
*/
func TestMessageDelivery_RecordsOutboundPushes(t *testing.T) {
	t.Parallel()

	bus := &stubConsumerBus{candidates: []ConsumerInfo{
		{ConnectionID: "ws-1", Protocol: asyncapi.ProtocolWS},
		{ConnectionID: "sr-1", Protocol: asyncapi.ProtocolSignalR},
	}}
	delivery := newMessageDelivery(&stubMessageRenderer{}, bus, false)

	var recorded []string
	delivery.setOutboundRecorder(func(protocol, address string, payload []byte, delayMs ...int) {
		recorded = append(recorded, protocol+"@"+address)
	})

	delivery.deliverPeriodic("/alerts", "", &loader.MessageExampleSpec{
		Payload: map[string]any{"level": "info"},
	}, "event:interval:/alerts", 0, false)

	assert.ElementsMatch(t, []string{"ws@/alerts", "signalr@/alerts"}, recorded)
}
