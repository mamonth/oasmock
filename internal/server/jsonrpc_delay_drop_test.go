package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mamonth/oasmock/internal/loader"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const rpcDelayDropSpec = `
openapi: 3.0.3
info:
  title: RPC Delay API
  version: 1.0.0
x-rpc:
  gateway: /rpc
  protocolType: json-rpc
  procedure:
    call: method
    match: post.operationId
paths:
  /rpc/fast:
    post:
      operationId: fast
      responses:
        '200':
          description: OK
          content:
            application/json:
              examples:
                fast:
                  x-mock-delay: 0
                  value:
                    jsonrpc: "2.0"
                    result: "fast"
                    id: "{$request.body.id}"
  /rpc/slow:
    post:
      operationId: slow
      responses:
        '200':
          description: OK
          content:
            application/json:
              examples:
                slow:
                  x-mock-delay: "70ms"
                  value:
                    jsonrpc: "2.0"
                    result: "slow"
                    id: "{$request.body.id}"
  /rpc/global:
    post:
      operationId: global
      responses:
        '200':
          description: OK
          content:
            application/json:
              examples:
                plain:
                  value:
                    jsonrpc: "2.0"
                    result: "global"
                    id: "{$request.body.id}"
  /rpc/drop:
    post:
      operationId: drop
      responses:
        '200':
          description: OK
          content:
            application/json:
              examples:
                drop:
                  x-mock-drop: reset
                  value:
                    jsonrpc: "2.0"
                    result: "drop"
                    id: "{$request.body.id}"
  /rpc/drop-close:
    post:
      operationId: dropClose
      responses:
        '200':
          description: OK
          content:
            application/json:
              examples:
                drop:
                  x-mock-delay: "60ms"
                  x-mock-drop: close
                  value:
                    jsonrpc: "2.0"
                    result: "drop-close"
                    id: "{$request.body.id}"
`

func newRPCFaultServer(t *testing.T, globalDelay time.Duration) (*Server, *httptest.Server) {
	t.Helper()
	spec := mustOpenAPISpec(t, rpcDelayDropSpec)
	srv, err := New(Config{
		Delay:       globalDelay,
		HistorySize: DefaultHistorySize,
	}, []loader.SchemaInfo{{Kind: loader.KindOpenAPI, Spec: spec, Prefix: ""}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	return srv, httptest.NewServer(srv.router)
}

func postRPC(t *testing.T, url, body string) (int, time.Duration) {
	t.Helper()
	start := time.Now()
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck
	var payload any
	_ = json.NewDecoder(resp.Body).Decode(&payload)
	return resp.StatusCode, time.Since(start)
}

/*
Scenario: RPC calls apply effective delay with local override
Given a JSON-RPC server with global delay and examples with local zero/slow/no delay
When single calls are sent
Then local delay overrides global in either direction and no-local uses global,
while JSON-RPC transport status remains 200

Related spec scenarios: RS.JRP.37, RS.MSC.66
*/
func TestRPC_EffectiveDelayOverride(t *testing.T) {
	t.Parallel()

	_, ts := newRPCFaultServer(t, 150*time.Millisecond)
	defer ts.Close() //nolint:errcheck
	url := ts.URL + "/rpc"

	status, elapsed := postRPC(t, url, `{"jsonrpc":"2.0","method":"fast","id":1}`)
	assert.Equal(t, http.StatusOK, status)
	assert.Less(t, elapsed, 100*time.Millisecond, "local zero must override global delay")

	status, elapsed = postRPC(t, url, `{"jsonrpc":"2.0","method":"slow","id":1}`)
	assert.Equal(t, http.StatusOK, status)
	assert.GreaterOrEqual(t, elapsed, 50*time.Millisecond)
	assert.Less(t, elapsed, 180*time.Millisecond, "local slow delay must replace global delay")

	status, elapsed = postRPC(t, url, `{"jsonrpc":"2.0","method":"global","id":1}`)
	assert.Equal(t, http.StatusOK, status)
	assert.GreaterOrEqual(t, elapsed, 120*time.Millisecond, "no local delay uses global delay")
}

/*
Scenario: RPC batch waits the maximum effective delay
Given a batch containing fast and slow RPC calls
When the batch is sent
Then the response waits the slow call's delay, not the sum of delays

Related spec scenarios: RS.JRP.38
*/
func TestRPC_BatchWaitsMaximumDelay(t *testing.T) {
	t.Parallel()

	_, ts := newRPCFaultServer(t, 0)
	defer ts.Close() //nolint:errcheck

	status, elapsed := postRPC(t, ts.URL+"/rpc",
		`[{"jsonrpc":"2.0","method":"slow","id":1},{"jsonrpc":"2.0","method":"fast","id":2}]`)
	assert.Equal(t, http.StatusOK, status)
	assert.GreaterOrEqual(t, elapsed, 50*time.Millisecond)
	assert.Less(t, elapsed, 200*time.Millisecond, "batch must wait max delay, not sum")
}

/*
Scenario: RPC drop suppresses response and drops the whole batch transport
Given a JSON-RPC call or batch selecting a drop example
When the request is sent
Then no JSON-RPC response body is written and the connection is dropped after
the batch's maximum effective delay

Related spec scenarios: RS.JRP.39
*/
func TestRPC_DropSuppressesResponse(t *testing.T) {
	t.Parallel()

	srv, ts := newRPCFaultServer(t, 0)
	defer ts.Close() //nolint:errcheck
	addr := ts.Listener.Addr().String()

	data, err := rawTCPRequest(addr, http.MethodPost, "/rpc", `{"jsonrpc":"2.0","method":"drop","id":1}`)
	assert.Empty(t, data)
	require.Error(t, err)

	start := time.Now()
	data, err = rawTCPRequest(addr, http.MethodPost, "/rpc",
		`[{"jsonrpc":"2.0","method":"slow","id":1},{"jsonrpc":"2.0","method":"drop","id":2}]`)
	elapsed := time.Since(start)
	assert.Empty(t, data)
	require.Error(t, err)
	assert.GreaterOrEqual(t, elapsed, 50*time.Millisecond, "batch drop must honor the max delay")

	require.Eventually(t, func() bool {
		for _, rec := range srv.historyStore.GetAll() {
			if rec.Method == http.MethodPost && rec.Response != nil && rec.Response.StatusCode == 0 {
				return true
			}
		}
		return false
	}, time.Second, 5*time.Millisecond, "dropped RPC must record responseCode 0")
}

/*
Scenario: RPC close drop suppresses the response cleanly after the delay
Given a JSON-RPC call selecting a drop: close example with a local delay
When the request is sent over a raw TCP connection
Then no response body is written, the connection closes cleanly after the delay,
and history records responseCode 0

Related spec scenarios: RS.JRP.39
*/
func TestRPC_DropCloseSuppressesResponseAfterDelay(t *testing.T) {
	t.Parallel()

	srv, ts := newRPCFaultServer(t, 0)
	defer ts.Close() //nolint:errcheck
	addr := ts.Listener.Addr().String()

	start := time.Now()
	data, err := rawTCPRequest(addr, http.MethodPost, "/rpc", `{"jsonrpc":"2.0","method":"dropClose","id":1}`)
	elapsed := time.Since(start)
	assert.Empty(t, data, "close drop must not write a JSON-RPC response")
	require.NoError(t, err, "close drop must close cleanly without a transport abort")
	assert.GreaterOrEqual(t, elapsed, 45*time.Millisecond, "close drop must honor the effective delay")

	require.Eventually(t, func() bool {
		for _, rec := range srv.historyStore.GetAll() {
			if rec.Method == http.MethodPost && rec.Response != nil && rec.Response.StatusCode == 0 {
				return true
			}
		}
		return false
	}, time.Second, 5*time.Millisecond, "dropped RPC must record responseCode 0")
}
