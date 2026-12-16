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

const dynamicReplyDoc = `asyncapi: 3.0.0
info:
  title: Dynamic Reply Mock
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
  empty:
    address: /empty
    bindings:
      ws:
        method: GET
    messages:
      emptyMsg:
        payload:
          placeholder: true
  employees:
    address: /employees
    messages:
      empMsg:
        examples:
          - name: correlate
            payload:
              kind: '{$message.payload.kind}'
              id: '{$message.payload.id}'
              amount: 42
            x-mock-match:
              '{$message.payload.method}': subscribe
          - name: delayed-static
            headers:
              X-Static: '{$state.mark}'
            payload:
              source: static-delayed
            x-mock-match:
              '{$message.payload.kind}': delayed
            x-mock-delay: 150
          - name: once-static
            payload:
              source: static-once
            x-mock-once: true
            x-mock-match:
              '{$message.payload.kind}': once
          - name: ext-header
            x-mock-headers:
              X-Mock: '{$message.payload.kind}'
            payload:
              source: static-xheader
            x-mock-match:
              '{$message.payload.kind}': xhdr
          - name: fallback
            payload:
              source: static-fallback
  tenant:
    address: /tenant/{tenantId}
    parameters:
      tenantId:
        description: tenant identifier
    messages:
      tenantMsg:
        examples:
          - name: default
            payload:
              source: static-tenant
operations:
  receiveAlerts:
    action: receive
    channel:
      $ref: '#/channels/alerts'
  sendEmpty:
    action: send
    channel:
      $ref: '#/channels/empty'
  sendEmployees:
    action: send
    channel:
      $ref: '#/channels/employees'
    bindings:
      http:
        method: POST
  sendTenant:
    action: send
    channel:
      $ref: '#/channels/tenant'
    bindings:
      http:
        method: POST
`

func newDynamicReplyServer(t *testing.T) *Server {
	t.Helper()
	doc, err := asyncapi.Parse([]byte(dynamicReplyDoc))
	require.NoError(t, err)
	srv, err := New(Config{HistorySize: DefaultHistorySize, EnableControlAPI: true}, []loader.SchemaInfo{{
		Kind:  loader.KindAsyncAPI,
		Async: doc,
	}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	return srv
}

func postReplyExample(t *testing.T, baseURL, body string) *http.Response {
	t.Helper()
	resp, err := http.Post(baseURL+"/_mock/examples", "application/json", strings.NewReader(body))
	require.NoError(t, err)
	return resp
}

func registerReplyExample(t *testing.T, baseURL, body string) string {
	t.Helper()
	resp := postReplyExample(t, baseURL, body)
	defer resp.Body.Close() //nolint:errcheck
	raw, _ := json.Marshal(body)
	require.Equal(t, http.StatusOK, resp.StatusCode, "register body: %s", raw)
	var payload map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&payload))
	id, _ := payload["id"].(string)
	require.NotEmpty(t, id)
	return id
}

func dialWS(t *testing.T, baseURL, path string) *websocket.Conn {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(baseURL, "http") + path
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

type writeTrackingRecorder struct {
	*httptest.ResponseRecorder
	wrote bool
}

func (r *writeTrackingRecorder) WriteHeader(code int) {
	r.wrote = true
	r.ResponseRecorder.WriteHeader(code)
}

func (r *writeTrackingRecorder) Write(b []byte) (int, error) {
	r.wrote = true
	return r.ResponseRecorder.Write(b)
}

func readWSFrame(t *testing.T, conn *websocket.Conn, timeout time.Duration) string {
	t.Helper()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(timeout)))
	_, msg, err := conn.ReadMessage()
	require.NoError(t, err)
	return string(msg)
}

/*
Scenario: AsyncAPI condition classification and strict validation reject invalid requests
Given an AsyncAPI server and invalid add-example requests for mixed contexts,
interval with conditions, HTTP connection contexts, invalid response codes,
and out-of-range delays
When POST /_mock/examples is called
Then each request returns HTTP 400 and registers nothing

Related spec scenarios: RS.MAPI.27, RS.MAPI.28, RS.MAPI.29, RS.MAPI.35, RS.MAPI.37, RS.MAPI.63, RS.MAPI.64, RS.MAPI.76, RS.MAPI.77, RS.MAPI.82, RS.MAPI.84, RS.MAPI.85
*/
func TestDynamicReply_StrictValidation(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	cases := []struct {
		name string
		body string
	}{
		{name: "mixed event and reply contexts", body: `{"channel":"/alerts","conditions":{"{$event.name}":"x","{$message.payload.kind}":"subscribe"},"response":{"code":200,"body":{"a":1}}}`},
		{name: "interval with reply conditions", body: `{"channel":"/alerts","interval":100,"conditions":{"{$message.payload.kind}":"subscribe"},"response":{"code":200,"body":{"a":1}}}`},
		{name: "http connection alone", body: `{"protocol":"http","channel":"/employees","conditions":{"{$connection.id}":"c1"},"response":{"code":200,"body":{"a":1}}}`},
		{name: "http connection with event", body: `{"protocol":"http","channel":"/employees","conditions":{"{$event.name}":"x","{$connection.id}":"c1"},"response":{"code":200,"body":{"a":1}}}`},
		{name: "http connection with reply", body: `{"protocol":"http","channel":"/employees","conditions":{"{$message.payload.kind}":"x","{$connection.id}":"c1"},"response":{"code":200,"body":{"a":1}}}`},
		{name: "code negative", body: `{"channel":"/alerts","response":{"code":-1,"body":{"a":1}}}`},
		{name: "code 99", body: `{"channel":"/alerts","response":{"code":99,"body":{"a":1}}}`},
		{name: "code 600", body: `{"channel":"/alerts","response":{"code":600,"body":{"a":1}}}`},
		{name: "code 1000", body: `{"channel":"/alerts","response":{"code":1000,"body":{"a":1}}}`},
		{name: "delay over bound", body: `{"channel":"/alerts","delay":86400001,"response":{"code":200,"body":{"a":1}}}`},
		{name: "delay negative", body: `{"channel":"/alerts","delay":-1,"response":{"code":200,"body":{"a":1}}}`},
		{name: "delay fractional", body: `{"channel":"/alerts","delay":1.5,"response":{"code":200,"body":{"a":1}}}`},
		{name: "connection only ws", body: `{"channel":"/alerts","conditions":{"{$connection.id}":"c1"},"response":{"code":200,"body":{"a":1}}}`},
		{name: "literal only", body: `{"channel":"/alerts","conditions":{"kind":"tick"},"response":{"code":200,"body":{"a":1}}}`},
		{name: "literal only with unclosed template text", body: `{"channel":"/alerts","conditions":{"kind":"echo {$message.payload.kind"},"response":{"code":200,"body":{"a":1}}}`},
		{name: "templated event identity", body: `{"channel":"/alerts","conditions":{"{$event.name}":"order-{$state.tenant}"},"response":{"code":200,"body":{"a":1}}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := postReplyExample(t, ts.URL, tc.body)
			defer resp.Body.Close() //nolint:errcheck
			assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "body=%s", tc.body)
		})
	}
	assert.Empty(t, srv.runtimeExamples.byID)
	srv.registry.dyMu.RLock()
	defer srv.registry.dyMu.RUnlock()
	assert.Empty(t, srv.registry.dynamicExamples)
}

/*
Scenario: A no-condition async example registers as an unconditional dynamic reply
Given an AsyncAPI target and a request with no conditions and no interval
When POST /_mock/examples succeeds
Then the example is stored in the dynamic example registry, not runtimeExamples

Related spec scenarios: RS.MAPI.36
*/
func TestDynamicReply_UnconditionalRegistrationInDynamicRegistry(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	id := registerReplyExample(t, ts.URL, `{"channel":"/alerts","response":{"code":200,"body":{"msg":"dynamic"}}}`)
	assert.Empty(t, srv.runtimeExamples.byID)
	srv.registry.dyMu.RLock()
	stored := len(srv.registry.dynamicExamples[dynamicExampleKey(&RouteMapping{Protocol: asyncapi.ProtocolWS, Method: http.MethodGet, ChiPattern: "/alerts"})])
	srv.registry.dyMu.RUnlock()
	assert.Equal(t, 1, stored)

	req, err := http.NewRequest(http.MethodDelete, ts.URL+"/_mock/examples/"+id, nil)
	require.NoError(t, err)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	resp.Body.Close() //nolint:errcheck
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

/*
Scenario: HTTP dynamic reply honors status, rendered headers, and Content-Type override
Given an HTTP AsyncAPI channel with a dynamic reply declaring code, templated
headers, and a Content-Type header
When an inbound request carries query, cookies, headers, and a JSON body
Then the response uses the declared status, fresh rendered headers, the user
Content-Type verbatim, and the rendered body

Related spec scenarios: RS.MAPI.70, RS.MAPI.81, RS.ASP.17, RS.ATM.30
*/
func TestDynamicReply_HTTPStatusHeadersContentType(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	registerReplyExample(t, ts.URL, `{
		"channel":"/employees",
		"conditions":{
			"{$request.query.tenant}":"acme",
			"{$request.header.x-tenant}":"acme",
			"{$request.cookie.session}":"s1",
			"{$request.body.kind}":"subscribe",
			"{$message.payload.kind}":"subscribe",
			"{$message.headers.x-tenant}":"acme"
		},
		"response":{
			"code":201,
			"headers":{"X-Trace":"{$request.query.tenant}","Content-Type":"application/vnd.test+json"},
			"body":{"kind":"{$message.payload.kind}","tenant":"{$request.query.tenant}"}
		}
	}`)

	req, err := http.NewRequest(http.MethodPost, ts.URL+"/employees?tenant=acme", strings.NewReader(`{"kind":"subscribe"}`))
	require.NoError(t, err)
	req.Header.Set("X-Tenant", "acme")
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "session", Value: "s1"})
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck

	assert.Equal(t, http.StatusCreated, resp.StatusCode)
	assert.Equal(t, "acme", resp.Header.Get("X-Trace"))
	assert.Equal(t, "application/vnd.test+json", resp.Header.Get("Content-Type"))
	var body map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	assert.Equal(t, "subscribe", body["kind"])
	assert.Equal(t, "acme", body["tenant"])
}

/*
Scenario: HTTP dynamic headers render fresh per request
Given a dynamic HTTP reply with a templated header
When two requests carry different payload values
Then each response renders its own value and the stored example is not mutated

Related spec scenarios: RS.MAPI.81, RS.ASP.15
*/
func TestDynamicReply_HTTPHeadersFreshPerRequest(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	registerReplyExample(t, ts.URL, `{
		"channel":"/employees",
		"conditions":{"{$message.payload.kind}":"hdr"},
		"response":{"code":200,"headers":{"X-Trace":"{$message.payload.trace}"},"body":{"ok":true}}
	}`)

	for _, trace := range []string{"one", "two"} {
		resp, err := http.Post(ts.URL+"/employees", "application/json", strings.NewReader(`{"kind":"hdr","trace":"`+trace+`"}`))
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, trace, resp.Header.Get("X-Trace"))
		resp.Body.Close() //nolint:errcheck
	}
}

/*
Scenario: HTTP dynamic reply payload and headers render at match time
Given a delayed dynamic HTTP reply whose body references state
When state changes during the delay
Then the response reflects the match-time state and waits for the delay

Related spec scenarios: RS.ASP.15, RS.EXT.48
*/
func TestDynamicReply_HTTPMatchTimeRenderAndDelay(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck
	srv.stateStore.Set("", "mark", "before")

	registerReplyExample(t, ts.URL, `{
		"channel":"/employees",
		"conditions":{"{$message.payload.kind}":"delayed-dyn"},
		"delay":200,
		"response":{"code":200,"headers":{"X-Mark":"{$state.mark}"},"body":{"mark":"{$state.mark}"}}
	}`)

	type result struct {
		resp    *http.Response
		elapsed time.Duration
	}
	done := make(chan result, 1)
	start := time.Now()
	go func() {
		resp, err := http.Post(ts.URL+"/employees", "application/json", strings.NewReader(`{"kind":"delayed-dyn"}`))
		if err != nil {
			done <- result{}
			return
		}
		done <- result{resp: resp, elapsed: time.Since(start)}
	}()
	time.Sleep(50 * time.Millisecond)
	srv.stateStore.Set("", "mark", "after")
	res := <-done
	require.NotNil(t, res.resp)
	defer res.resp.Body.Close() //nolint:errcheck
	assert.GreaterOrEqual(t, res.elapsed, 150*time.Millisecond)
	assert.Equal(t, "before", res.resp.Header.Get("X-Mark"))
	var body map[string]any
	require.NoError(t, json.NewDecoder(res.resp.Body).Decode(&body))
	assert.Equal(t, "before", body["mark"])
}

/*
Scenario: HTTP dynamic reply ignores request context mismatches
Given a dynamic HTTP reply with request-context conditions
When an inbound request does not satisfy them
Then the dynamic example is not selected and the static fallback is used

Related spec scenarios: RS.ATM.25, RS.MAPI.65
*/
func TestDynamicReply_HTTPContextConditions(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	registerReplyExample(t, ts.URL, `{
		"protocol":"http",
		"channel":"/tenant/{tenantId}",
		"conditions":{"{$channel.tenantId}":"acme","{$request.query.tenant}":"acme","{$request.cookie.session}":"s1","{$request.header.x-tenant}":"acme","{$message.headers.x-tenant}":"acme"},
		"response":{"code":200,"body":{"source":"dynamic"}}
	}`)

	req, err := http.NewRequest(http.MethodPost, ts.URL+"/tenant/acme?tenant=acme", strings.NewReader(`{"kind":"x"}`))
	require.NoError(t, err)
	req.Header.Set("X-Tenant", "acme")
	req.AddCookie(&http.Cookie{Name: "session", Value: "s1"})
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck
	var body map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	assert.Equal(t, "dynamic", body["source"])

	req2, err := http.NewRequest(http.MethodPost, ts.URL+"/tenant/other?tenant=other", strings.NewReader(`{"kind":"x"}`))
	require.NoError(t, err)
	resp2, err := http.DefaultClient.Do(req2)
	require.NoError(t, err)
	defer resp2.Body.Close() //nolint:errcheck
	var body2 map[string]any
	require.NoError(t, json.NewDecoder(resp2.Body).Decode(&body2))
	assert.Equal(t, "static-tenant", body2["source"])
}

/*
Scenario: Static spec reply correlates with the request and preserves numeric scalars
Given a send-operation message example matched on the request method whose
payload templates id from the request
When a matching inbound message arrives
Then the server replies with the correlated payload and numeric scalar intact

Related spec scenarios: RS.ASP.12
*/
func TestDynamicReply_StaticCorrelation(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	resp, err := http.Post(ts.URL+"/employees", "application/json", strings.NewReader(`{"method":"subscribe","id":77,"kind":"subscribe"}`))
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck
	var body map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	assert.Equal(t, "subscribe", body["kind"])
	assert.Equal(t, float64(77), body["id"])
	assert.Equal(t, float64(42), body["amount"])
}

/*
Scenario: Dynamic reply precedes static replies and first registered wins
Given two matching dynamic replies and a matching static reply
When an inbound message arrives
Then the first registered dynamic reply is selected and static is not

Related spec scenarios: RS.MAPI.66, RS.MAPI.67, RS.ASP.13
*/
func TestDynamicReply_PrecedenceAndFallback(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	registerReplyExample(t, ts.URL, `{"channel":"/employees","conditions":{"{$message.payload.kind}":"prec"},"once":true,"response":{"code":200,"body":{"winner":1}}}`)
	registerReplyExample(t, ts.URL, `{"channel":"/employees","conditions":{"{$message.payload.kind}":"prec"},"response":{"code":200,"body":{"winner":2}}}`)

	post := func() map[string]any {
		resp, err := http.Post(ts.URL+"/employees", "application/json", strings.NewReader(`{"kind":"prec"}`))
		require.NoError(t, err)
		defer resp.Body.Close() //nolint:errcheck
		var body map[string]any
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
		return body
	}
	assert.Equal(t, float64(1), post()["winner"], "first registered matching example wins")
	assert.Equal(t, float64(2), post()["winner"], "once example falls through to next dynamic")
}

/*
Scenario: Dynamic override falls back to static on non-match or consumption
Given a once dynamic reply and a static spec fallback
When the first request matches and a second request arrives
Then the first response is dynamic and the second falls back to static

Related spec scenarios: RS.ASP.13, RS.MAPI.67
*/
func TestDynamicReply_FallsBackToStaticAfterConsumption(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	registerReplyExample(t, ts.URL, `{"channel":"/employees","conditions":{"{$message.payload.kind}":"fall"},"once":true,"response":{"code":200,"body":{"source":"dynamic"}}}`)
	resp1, err := http.Post(ts.URL+"/employees", "application/json", strings.NewReader(`{"kind":"fall"}`))
	require.NoError(t, err)
	defer resp1.Body.Close() //nolint:errcheck
	var b1 map[string]any
	require.NoError(t, json.NewDecoder(resp1.Body).Decode(&b1))
	assert.Equal(t, "dynamic", b1["source"])

	resp2, err := http.Post(ts.URL+"/employees", "application/json", strings.NewReader(`{"kind":"fall"}`))
	require.NoError(t, err)
	defer resp2.Body.Close() //nolint:errcheck
	var b2 map[string]any
	require.NoError(t, json.NewDecoder(resp2.Body).Decode(&b2))
	assert.Equal(t, "static-fallback", b2["source"])
}

/*
Scenario: Reply condition value expressions are evaluated before comparison
Given a reply condition whose value is a full runtime expression
When the inbound message resolves both key and value to the same value
Then the condition matches instead of comparing the literal expression text

Related spec scenarios: RS.EXT.30, RS.ATM.28, RS.MAPI.75
*/
func TestDynamicReply_ConditionValueExpressions(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	registerReplyExample(t, ts.URL, `{"channel":"/employees","conditions":{"{$message.payload.kind}":"{$request.body.type}"},"response":{"code":200,"body":{"source":"expression"}}}`)
	resp, err := http.Post(ts.URL+"/employees", "application/json", strings.NewReader(`{"kind":"subscribe","type":"subscribe"}`))
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck
	var body map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	assert.Equal(t, "expression", body["source"])

	registerReplyExample(t, ts.URL, `{"channel":"/employees","conditions":{"type":"{$message.payload.expect}"},"response":{"code":200,"body":{"source":"literal-key"}}}`)
	resp2, err := http.Post(ts.URL+"/employees", "application/json", strings.NewReader(`{"kind":"literal","expect":"type"}`))
	require.NoError(t, err)
	defer resp2.Body.Close() //nolint:errcheck
	var body2 map[string]any
	require.NoError(t, json.NewDecoder(resp2.Body).Decode(&body2))
	assert.Equal(t, "literal-key", body2["source"])
}

/*
Scenario: Embedded template reply conditions register and match
Given a dynamic reply condition using embedded template text on the key and
value sides
When a matching inbound HTTP message arrives
Then the example registers as a reply and matches on the rendered strings

Related spec scenarios: RS.MAPI.83, RS.EXT.50, RS.ATM.31
*/
func TestDynamicReply_EmbeddedTemplateConditions(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	registerReplyExample(t, ts.URL, `{"channel":"/employees","conditions":{"pre-{$message.payload.kind}":"pre-{$request.body.type}"},"response":{"code":200,"body":{"source":"embedded"}}}`)
	resp, err := http.Post(ts.URL+"/employees", "application/json", strings.NewReader(`{"kind":"subscribe","type":"subscribe"}`))
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck
	var body map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	assert.Equal(t, "embedded", body["source"])
}

/*
Scenario: Non-match or evaluation failure does not consume a one-shot example
Given a once reply example whose state condition initially evaluates false
When it falls through and the state later satisfies the condition
Then the once example is still eligible and matches

Related spec scenarios: RS.ATM.29, RS.EXT.29, RS.EXT.54
*/
func TestDynamicReply_NonMatchDoesNotConsumeOnce(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck
	srv.stateStore.Set("", "flag", "off")

	registerReplyExample(t, ts.URL, `{"channel":"/employees","conditions":{"{$message.payload.kind}":"cond","{$state.flag}":"on"},"once":true,"response":{"code":200,"body":{"source":"once-dynamic"}}}`)

	resp1, err := http.Post(ts.URL+"/employees", "application/json", strings.NewReader(`{"kind":"cond"}`))
	require.NoError(t, err)
	defer resp1.Body.Close() //nolint:errcheck
	var b1 map[string]any
	require.NoError(t, json.NewDecoder(resp1.Body).Decode(&b1))
	assert.Equal(t, "static-fallback", b1["source"])

	srv.stateStore.Set("", "flag", "on")
	resp2, err := http.Post(ts.URL+"/employees", "application/json", strings.NewReader(`{"kind":"cond"}`))
	require.NoError(t, err)
	defer resp2.Body.Close() //nolint:errcheck
	var b2 map[string]any
	require.NoError(t, json.NewDecoder(resp2.Body).Decode(&b2))
	assert.Equal(t, "once-dynamic", b2["source"])
}

/*
Scenario: Concurrent one-shot selection is atomic for dynamic and static replies
Given concurrent matching requests for a once dynamic reply and a once static
reply
When they arrive simultaneously
Then exactly one consumer selects each one-shot example

Related spec scenarios: RS.MAPI.80, RS.ATM.27
*/
func TestDynamicReply_ConcurrentOnceAtomic(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	registerReplyExample(t, ts.URL, `{"channel":"/employees","conditions":{"{$message.payload.kind}":"racy"},"once":true,"response":{"code":200,"body":{"source":"dyn-once"}}}`)

	const n = 12
	results := make(chan string, n)
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := http.Post(ts.URL+"/employees", "application/json", strings.NewReader(`{"kind":"racy"}`))
			if err != nil {
				results <- "err"
				return
			}
			defer resp.Body.Close() //nolint:errcheck
			var body map[string]any
			_ = json.NewDecoder(resp.Body).Decode(&body)
			results <- body["source"].(string)
		}()
	}
	wg.Wait()
	close(results)
	dyn := 0
	for r := range results {
		if r == "dyn-once" {
			dyn++
		}
	}
	assert.Equal(t, 1, dyn, "exactly one concurrent request may consume the once dynamic reply")

	// Static once example under concurrency.
	staticResults := make(chan string, n)
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := http.Post(ts.URL+"/employees", "application/json", strings.NewReader(`{"kind":"once"}`))
			if err != nil {
				staticResults <- "err"
				return
			}
			defer resp.Body.Close() //nolint:errcheck
			var body map[string]any
			_ = json.NewDecoder(resp.Body).Decode(&body)
			src, _ := body["source"].(string)
			staticResults <- src
		}()
	}
	wg.Wait()
	close(staticResults)
	once := 0
	for r := range staticResults {
		if r == "static-once" {
			once++
		}
	}
	assert.Equal(t, 1, once, "exactly one concurrent request may consume the once static reply")
}

/*
Scenario: Delayed HTTP reply respects cancellation and keeps once consumed
Given a once dynamic HTTP reply with a delay
When the client cancels during the delay
Then no response is written and the once example stays consumed

Related spec scenarios: RS.ASP.16, RS.MAPI.78
*/
func TestDynamicReply_HTTPCancelConsumesOnce(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck
	registerReplyExample(t, ts.URL, `{"channel":"/employees","conditions":{"{$message.payload.kind}":"cancel"},"once":true,"delay":250,"response":{"code":200,"body":{"source":"cancelled-dyn"}}}`)

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodPost, "/employees", strings.NewReader(`{"kind":"cancel"}`)).WithContext(ctx)
	rec := &writeTrackingRecorder{ResponseRecorder: httptest.NewRecorder()}
	done := make(chan struct{})
	go func() {
		srv.router.ServeHTTP(rec, req)
		close(done)
	}()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("handler did not return after cancellation")
	}
	assert.False(t, rec.wrote, "cancelled request must not write a response")

	resp, err := http.Post(ts.URL+"/employees", "application/json", strings.NewReader(`{"kind":"cancel"}`))
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck
	var body map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	assert.Equal(t, "static-fallback", body["source"], "cancelled once reply must remain consumed")
}

/*
Scenario: History records the inbound exchange during a reply delay
Given a matching delayed AsyncAPI reply
When the request is still waiting in the reply delay
Then history already contains the single inbound exchange and it is not rewritten
after cancellation

Related spec scenarios: RS.MAPI.79, RS.ASP.16
*/
func TestDynamicReply_HistoryDuringDelay(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	registerReplyExample(t, ts.URL, `{"channel":"/employees","conditions":{"{$message.payload.kind}":"hist"},"delay":250,"response":{"code":201,"body":{"source":"delayed"}}}`)

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodPost, "/employees", strings.NewReader(`{"kind":"hist"}`)).WithContext(ctx)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		srv.router.ServeHTTP(rec, req)
		close(done)
	}()
	time.Sleep(60 * time.Millisecond)
	records := srv.historyStore.GetAll()
	require.Len(t, records, 1, "history record must exist while reply is pending")
	cancel()
	<-done
	recordsAfter := srv.historyStore.GetAll()
	require.Len(t, recordsAfter, 1, "history must remain single after cancellation")
}

/*
Scenario: HTTP delayed static reply applies x-mock-delay
Given a static spec reply example declaring x-mock-delay
When a matching request arrives
Then the response is delayed and carries the rendered static payload

Related spec scenarios: RS.EXT.48, RS.ASP.15
*/
func TestDynamicReply_StaticDelayApplied(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck
	srv.stateStore.Set("", "mark", "before")

	go func() {
		time.Sleep(40 * time.Millisecond)
		srv.stateStore.Set("", "mark", "after")
	}()
	start := time.Now()
	resp, err := http.Post(ts.URL+"/employees", "application/json", strings.NewReader(`{"kind":"delayed"}`))
	require.NoError(t, err)
	elapsed := time.Since(start)
	defer resp.Body.Close() //nolint:errcheck
	var body map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	assert.Equal(t, "static-delayed", body["source"])
	assert.Equal(t, "before", resp.Header.Get("X-Static"), "static reply headers are rendered at match time")
	assert.GreaterOrEqual(t, elapsed, 100*time.Millisecond)
}

/*
Scenario: Static reply x-mock-headers are rendered and applied
Given a static AsyncAPI reply example declaring x-mock-headers with a template
When a matching HTTP request arrives
Then the response carries the rendered header value

Related spec scenarios: RS.EXT.48, RS.ATM.14
*/
func TestDynamicReply_StaticXMockHeaders(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	resp, err := http.Post(ts.URL+"/employees", "application/json", strings.NewReader(`{"kind":"xhdr"}`))
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "xhdr", resp.Header.Get("X-Mock"))
	var body map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	assert.Equal(t, "static-xheader", body["source"])
}

/*
Scenario: WS receive connect snapshot is not overridden by a conditioned reply
Given a WS receive channel with a conditioned dynamic reply
When a client connects and then sends a matching inbound frame
Then the connect snapshot is the emission example and the inbound frame receives
the dynamic reply

Related spec scenarios: RS.MAPI.72, RS.MAPI.73, RS.ASP.18, RS.ASP.19
*/
func TestDynamicReply_WSSnapshotAndInboundFrame(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	registerReplyExample(t, ts.URL, `{"channel":"/alerts","conditions":{"{$message.payload.kind}":"subscribe"},"response":{"code":200,"body":{"ack":true}}}`)

	conn := dialWS(t, ts.URL, "/alerts")
	snapshot := readWSFrame(t, conn, 2*time.Second)
	assert.JSONEq(t, `{"level":"info","msg":"default"}`, snapshot)

	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"kind":"subscribe"}`)))
	reply := readWSFrame(t, conn, 2*time.Second)
	assert.JSONEq(t, `{"ack":true}`, reply)
}

/*
Scenario: Unconditional dynamic example retains the receive connect snapshot override
Given a WS receive channel with an unconditional dynamic reply
When a client connects
Then the dynamic example overrides the initial connect snapshot

Related spec scenarios: RS.MAPI.73, RS.ASP.19
*/
func TestDynamicReply_UnconditionalOverridesSnapshot(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	registerReplyExample(t, ts.URL, `{"channel":"/alerts","delay":120,"response":{"code":200,"body":{"msg":"override"}}}`)
	start := time.Now()
	conn := dialWS(t, ts.URL, "/alerts")
	snapshot := readWSFrame(t, conn, 2*time.Second)
	assert.JSONEq(t, `{"msg":"override"}`, snapshot)
	assert.GreaterOrEqual(t, time.Since(start), 80*time.Millisecond, "receive snapshot honors reply delay")
}

/*
Scenario: WS zero-delay reply cannot overtake an earlier delayed reply
Given two WS replies where the first is delayed and the second is immediate
When both inbound frames arrive back-to-back
Then the server reads both without sleeping and writes them in match order

Related spec scenarios: RS.ASP.14, RS.ASP.20
*/
func TestDynamicReply_WSOrderedDelayedAndImmediate(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	registerReplyExample(t, ts.URL, `{"channel":"/empty","conditions":{"{$message.payload.kind}":"slow"},"delay":200,"response":{"code":200,"body":{"n":1}}}`)
	registerReplyExample(t, ts.URL, `{"channel":"/empty","conditions":{"{$message.payload.kind}":"fast"},"response":{"code":200,"body":{"n":2}}}`)

	conn := dialWS(t, ts.URL, "/empty")
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"kind":"slow"}`)))
	start := time.Now()
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"kind":"fast"}`)))

	first := readWSFrame(t, conn, 2*time.Second)
	firstElapsed := time.Since(start)
	second := readWSFrame(t, conn, 2*time.Second)
	assert.JSONEq(t, `{"n":1}`, first)
	assert.JSONEq(t, `{"n":2}`, second)
	assert.GreaterOrEqual(t, firstElapsed, 150*time.Millisecond)
}

/*
Scenario: WS ack and error frames queue behind a pending delayed reply
Given a pending delayed WS reply
When a later frame produces an ack and another produces an error
Then both frames are written after the delayed reply in match order

Related spec scenarios: RS.ASP.21
*/
func TestDynamicReply_WSAckAndErrorBehindDelay(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	registerReplyExample(t, ts.URL, `{"channel":"/empty","conditions":{"{$message.payload.kind}":"slow"},"delay":150,"response":{"code":200,"body":{"n":1}}}`)
	registerReplyExample(t, ts.URL, `{"channel":"/empty","conditions":{"{$message.payload.kind}":"bad"},"response":{"code":200,"body":{"bad":"{$unknown.source}"}}}`)

	conn := dialWS(t, ts.URL, "/empty")
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"kind":"slow"}`)))
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"kind":"none"}`)))
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"kind":"bad"}`)))

	first := readWSFrame(t, conn, 2*time.Second)
	assert.JSONEq(t, `{"n":1}`, first)
	second := readWSFrame(t, conn, 2*time.Second)
	assert.JSONEq(t, `{}`, second)
	third := readWSFrame(t, conn, 2*time.Second)
	assert.Contains(t, third, `"error"`)
}

/*
Scenario: WS reply connection conditions and raw frame header isolation
Given a dynamic reply conditioned on upgrade connection metadata and another
conditioned on message headers
When frames arrive on a connection with matching metadata
Then the connection-conditioned reply matches, the header-conditioned reply
fails closed, and no per-frame headers are invented

Related spec scenarios: RS.MAPI.74, RS.EXT.54, RS.ATM.26, RS.ATM.25
*/
func TestDynamicReply_WSConnectionContextAndHeaderIsolation(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	registerReplyExample(t, ts.URL, `{"channel":"/empty","conditions":{"{$connection.query.tenant}":"acme","{$connection.header.x-tenant}":"acme","{$connection.channel}":"/empty","{$message.payload.kind}":"conn"},"response":{"code":200,"body":{"matched":true}}}`)
	registerReplyExample(t, ts.URL, `{"channel":"/empty","conditions":{"{$message.headers.x-tenant}":"acme"},"response":{"code":200,"body":{"matched":"headers"}}}`)

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/empty?tenant=acme"
	header := http.Header{"X-Tenant": {"acme"}}
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, header)
	require.NoError(t, err)
	defer conn.Close() //nolint:errcheck

	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"kind":"conn"}`)))
	assert.JSONEq(t, `{"matched":true}`, readWSFrame(t, conn, 2*time.Second))
}

/*
Scenario: WS receive snapshot and raw frame message payload conditions
Given a dynamic reply conditioned on the inbound payload and channel parameter
When a matching WS frame arrives on a parameterized channel
Then the reply is selected using payload and channel context

Related spec scenarios: RS.ATM.25, RS.MAPI.65
*/
func TestDynamicReply_WSChannelAndPayloadContext(t *testing.T) {
	t.Parallel()

	doc, err := asyncapi.Parse([]byte(tenantChannelDoc))
	require.NoError(t, err)
	srv, err := New(Config{HistorySize: DefaultHistorySize, EnableControlAPI: true}, []loader.SchemaInfo{{
		Kind:  loader.KindAsyncAPI,
		Async: doc,
	}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	registerReplyExample(t, ts.URL, `{"channel":"/tenant/{tenantId}","conditions":{"{$channel.tenantId}":"abc","{$message.payload.kind}":"ping"},"response":{"code":200,"body":{"pong":true}}}`)
	conn := dialWS(t, ts.URL, "/tenant/abc")
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"kind":"ping"}`)))
	assert.JSONEq(t, `{"pong":true}`, readWSFrame(t, conn, 2*time.Second))
}

/*
Scenario: WS dynamic reply ignores response code and headers
Given a WS dynamic reply declaring code and headers
When a matching frame arrives
Then the server writes only the rendered body payload

Related spec scenarios: RS.MAPI.71
*/
func TestDynamicReply_WSIgnoresCodeAndHeaders(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	registerReplyExample(t, ts.URL, `{"channel":"/empty","conditions":{"{$message.payload.kind}":"x"},"response":{"code":202,"headers":{"X-Test":"v"},"body":{"ok":1}}}`)
	conn := dialWS(t, ts.URL, "/empty")
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"kind":"x"}`)))
	assert.JSONEq(t, `{"ok":1}`, readWSFrame(t, conn, 2*time.Second))
}

/*
Scenario: WS consumed one-shot survives disconnect before the delayed write
Given a once dynamic WS reply with a delay
When the connection closes during the delay and reconnects
Then the one-shot stays consumed and the later frame falls through

Related spec scenarios: RS.MAPI.78, RS.ASP.22
*/
func TestDynamicReply_WSDisconnectConsumesOnce(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	registerReplyExample(t, ts.URL, `{"channel":"/empty","conditions":{"{$message.payload.kind}":"disc"},"once":true,"delay":150,"response":{"code":200,"body":{"source":"once"}}}`)
	conn := dialWS(t, ts.URL, "/empty")
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"kind":"disc"}`)))
	require.Eventually(t, func() bool { return len(srv.historyStore.GetAll()) == 1 }, time.Second, 5*time.Millisecond)
	require.NoError(t, conn.Close())

	time.Sleep(200 * time.Millisecond)
	require.Len(t, srv.historyStore.GetAll(), 1, "disconnect must not duplicate or rewrite history")
	conn2 := dialWS(t, ts.URL, "/empty")
	require.NoError(t, conn2.WriteMessage(websocket.TextMessage, []byte(`{"kind":"disc"}`)))
	assert.JSONEq(t, `{}`, readWSFrame(t, conn2, 2*time.Second))
}

/*
Scenario: WS queue overflow closes the connection with code 1013
Given a WS dynamic reply with a long delay
When more pending reply writes than the per-connection cap accumulate
Then the connection closes with code 1013 and reason reply queue full

Related spec scenarios: RS.ASP.23
*/
func TestDynamicReply_WSQueueOverflowCloses1013(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	registerReplyExample(t, ts.URL, `{"channel":"/empty","delay":5000,"response":{"code":200,"body":{"ok":true}}}`)
	conn := dialWS(t, ts.URL, "/empty")
	frame := []byte(`{"kind":"flood"}`)
	for i := 0; i <= maxPendingReplyWrites; i++ {
		if err := conn.WriteMessage(websocket.TextMessage, frame); err != nil {
			break
		}
	}
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var gotErr error
	for {
		_, _, err := conn.ReadMessage()
		if err != nil {
			gotErr = err
			break
		}
	}
	require.Error(t, gotErr)
	var closeErr *websocket.CloseError
	if assert.ErrorAs(t, gotErr, &closeErr) {
		assert.Equal(t, websocket.CloseTryAgainLater, closeErr.Code)
		assert.Equal(t, "reply queue full", closeErr.Text)
	}
}

/*
Scenario: Server shutdown cancels pending WS reply writes
Given a delayed WS reply is pending on an open connection
When the server shuts down
Then no delayed write is delivered

Related spec scenarios: RS.ASP.22
*/
func TestDynamicReply_ShutdownCancelsPendingWSWrites(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	registerReplyExample(t, ts.URL, `{"channel":"/empty","conditions":{"{$message.payload.kind}":"slow"},"delay":200,"response":{"code":200,"body":{"n":1}}}`)
	conn := dialWS(t, ts.URL, "/empty")
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"kind":"slow"}`)))
	time.Sleep(30 * time.Millisecond)
	require.NoError(t, srv.Shutdown(context.Background()))

	_ = conn.SetReadDeadline(time.Now().Add(400 * time.Millisecond))
	_, _, err := conn.ReadMessage()
	require.Error(t, err, "pending delayed reply must not be written after shutdown")
	require.Len(t, srv.historyStore.GetAll(), 1, "shutdown must not rewrite inbound history")
}

/*
Scenario: Static reply with x-mock-delay above 24h is rejected at load
Given an AsyncAPI spec with a reply example declaring an over-bound
x-mock-delay
When the server loads the schema
Then startup returns an error

Related spec scenarios: RS.EXT.49, RS.MAPI.82
*/
func TestDynamicReply_StaticOverBoundDelayRejectedAtLoad(t *testing.T) {
	t.Parallel()

	docText := strings.Replace(dynamicReplyDoc, "x-mock-delay: 150", "x-mock-delay: 86400001", 1)
	doc, err := asyncapi.Parse([]byte(docText))
	require.NoError(t, err)
	_, err = New(Config{HistorySize: DefaultHistorySize}, []loader.SchemaInfo{{
		Kind:  loader.KindAsyncAPI,
		Async: doc,
	}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "delay")
}

/*
Scenario: Render error consumes a one-shot dynamic reply
Given a once dynamic reply whose response body fails to render
When it is selected and a later request matches the same conditions
Then the first request gets an error, the example stays consumed, and the
second falls through without reusing it

Related spec scenarios: RS.MAPI.78
*/
func TestDynamicReply_RenderErrorConsumesOnce(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	registerReplyExample(t, ts.URL, `{"channel":"/employees","conditions":{"{$message.payload.kind}":"err"},"once":true,"response":{"code":200,"body":{"bad":"{$unknown.source}"}}}`)

	resp, err := http.Post(ts.URL+"/employees", "application/json", strings.NewReader(`{"kind":"err"}`))
	require.NoError(t, err)
	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	resp.Body.Close() //nolint:errcheck

	resp2, err := http.Post(ts.URL+"/employees", "application/json", strings.NewReader(`{"kind":"err"}`))
	require.NoError(t, err)
	defer resp2.Body.Close() //nolint:errcheck
	var body map[string]any
	require.NoError(t, json.NewDecoder(resp2.Body).Decode(&body))
	assert.Equal(t, "static-fallback", body["source"], "failed once reply must not be reused")
}

/*
Scenario: Deleting a dynamic reply removes selection and its once marker
Given a registered dynamic reply that has been consumed once
When DELETE /_mock/examples/{id} is called
Then the example is no longer selected and its once marker is gone

Related spec scenarios: RS.MAPI.68
*/
func TestDynamicReply_DeleteRemovesSelectionAndOnceMarker(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	id := registerReplyExample(t, ts.URL, `{"channel":"/employees","conditions":{"{$message.payload.kind}":"del"},"once":true,"response":{"code":200,"body":{"source":"dynamic-del"}}}`)
	resp, err := http.Post(ts.URL+"/employees", "application/json", strings.NewReader(`{"kind":"del"}`))
	require.NoError(t, err)
	resp.Body.Close() //nolint:errcheck
	require.True(t, srv.registry.isOnceUsed(id))

	req, err := http.NewRequest(http.MethodDelete, ts.URL+"/_mock/examples/"+id, nil)
	require.NoError(t, err)
	delResp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	delResp.Body.Close() //nolint:errcheck
	require.Equal(t, http.StatusOK, delResp.StatusCode)
	assert.False(t, srv.registry.isOnceUsed(id), "delete must remove the once marker")

	resp2, err := http.Post(ts.URL+"/employees", "application/json", strings.NewReader(`{"kind":"del"}`))
	require.NoError(t, err)
	defer resp2.Body.Close() //nolint:errcheck
	var body map[string]any
	require.NoError(t, json.NewDecoder(resp2.Body).Decode(&body))
	assert.Equal(t, "static-fallback", body["source"])
}

/*
Scenario: HTTP async request body context parses form-urlencoded bodies
Given an HTTP async request with application/x-www-form-urlencoded body
When a dynamic reply condition references {$request.body.<field>}
Then the form field is available in the request context

Related spec scenarios: RS.ATM.30
*/
func TestDynamicReply_HTTPFormBodyContext(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	registerReplyExample(t, ts.URL, `{"channel":"/employees","conditions":{"{$request.body.orderId}":"abc"},"response":{"code":200,"body":{"source":"form-match"}}}`)
	resp, err := http.Post(ts.URL+"/employees", "application/x-www-form-urlencoded", strings.NewReader("orderId=abc"))
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck
	var body map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	assert.Equal(t, "form-match", body["source"])
}

/*
Scenario: WS read loop keeps processing frames during a delayed reply
Given a delayed WS reply is pending
When a second frame arrives during the delay
Then the server records/handles it immediately while reply writes preserve
match order

Related spec scenarios: RS.ASP.14, RS.ASP.20
*/
func TestDynamicReply_WSReadLoopContinuesDuringDelay(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	registerReplyExample(t, ts.URL, `{"channel":"/empty","conditions":{"{$message.payload.kind}":"slow"},"delay":400,"response":{"code":200,"body":{"n":1}}}`)
	registerReplyExample(t, ts.URL, `{"channel":"/empty","conditions":{"{$message.payload.kind}":"fast"},"response":{"code":200,"body":{"n":2}}}`)

	conn := dialWS(t, ts.URL, "/empty")
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"kind":"slow"}`)))
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"kind":"fast"}`)))
	require.Eventually(t, func() bool { return len(srv.historyStore.GetAll()) >= 2 }, 250*time.Millisecond, 5*time.Millisecond,
		"second frame must be processed before the first reply delay elapses")

	assert.JSONEq(t, `{"n":1}`, readWSFrame(t, conn, 2*time.Second))
	assert.JSONEq(t, `{"n":2}`, readWSFrame(t, conn, 2*time.Second))
}

/*
Scenario: Raw WS frames do not expose per-message headers
Given a dynamic reply conditioned only on {$message.headers.*}
When a client connects with an upgrade header and sends a frame
Then the condition fails closed (the upgrade header is only visible via
{$connection.*})

Related spec scenarios: RS.ATM.26, RS.EXT.54
*/
func TestDynamicReply_WSRawHeaderFailsClosed(t *testing.T) {
	t.Parallel()

	srv := newDynamicReplyServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	registerReplyExample(t, ts.URL, `{"channel":"/empty","conditions":{"{$message.headers.x-tenant}":"acme"},"response":{"code":200,"body":{"source":"invented-headers"}}}`)
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/empty"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"X-Tenant": {"acme"}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"kind":"any"}`)))
	assert.JSONEq(t, `{}`, readWSFrame(t, conn, 2*time.Second), "message.headers must not be invented from upgrade metadata")
}

/*
Scenario: Dynamic reply registry keys isolate HTTP and WS on the same address
Given an HTTP and a WS route with the same channel address
When a dynamic reply is registered for HTTP
Then a WS request on that address does not select it

Related spec scenarios: RS.MAPI.69, RS.SHR.34
*/
func TestDynamicReply_ProtocolIsolationHTTPWS(t *testing.T) {
	t.Parallel()

	const isoDoc = `asyncapi: 3.0.0
info:
  title: Isolation
  version: 1.0.0
channels:
  sharedHttp:
    address: /shared
    messages:
      m:
        examples:
          - name: static-http
            payload:
              source: static-http
  sharedWs:
    address: /shared
    bindings:
      ws:
        method: GET
    messages:
      m:
        examples:
          - name: static-ws
            payload:
              source: static-ws
operations:
  sendHttp:
    action: send
    channel:
      $ref: '#/channels/sharedHttp'
    bindings:
      http:
        method: POST
  sendWs:
    action: send
    channel:
      $ref: '#/channels/sharedWs'
`
	doc, err := asyncapi.Parse([]byte(isoDoc))
	require.NoError(t, err)
	srv, err := New(Config{HistorySize: DefaultHistorySize, EnableControlAPI: true}, []loader.SchemaInfo{{
		Kind:  loader.KindAsyncAPI,
		Async: doc,
	}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	registerReplyExample(t, ts.URL, `{"protocol":"http","channel":"/shared","conditions":{"{$message.payload.kind}":"iso-http"},"response":{"code":200,"body":{"source":"dynamic-http"}}}`)
	registerReplyExample(t, ts.URL, `{"protocol":"ws","channel":"/shared","conditions":{"{$message.payload.kind}":"iso-ws"},"response":{"code":200,"body":{"source":"dynamic-ws"}}}`)

	resp, err := http.Post(ts.URL+"/shared", "application/json", strings.NewReader(`{"kind":"iso-http"}`))
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck
	var httpBody map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&httpBody))
	assert.Equal(t, "dynamic-http", httpBody["source"])

	conn := dialWS(t, ts.URL, "/shared")
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"kind":"iso-ws"}`)))
	assert.JSONEq(t, `{"source":"dynamic-ws"}`, readWSFrame(t, conn, 2*time.Second))

	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"kind":"iso-http"}`)))
	assert.JSONEq(t, `{"source":"static-ws"}`, readWSFrame(t, conn, 2*time.Second), "HTTP dynamic reply must not be selected on WS")
}
