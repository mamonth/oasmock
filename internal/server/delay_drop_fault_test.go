package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mamonth/oasmock/internal/loader"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const delayDropOpenAPISpec = `
openapi: 3.0.3
info:
  title: Delay Drop API
  version: 1.0.0
paths:
  /global:
    get:
      responses:
        '200':
          description: OK
          content:
            application/json:
              examples:
                plain:
                  value:
                    ok: true
  /static-delay:
    get:
      responses:
        '200':
          description: OK
          content:
            application/json:
              examples:
                delayed:
                  x-mock-delay: "80ms"
                  value:
                    delayed: true
  /static-zero:
    get:
      responses:
        '200':
          description: OK
          content:
            application/json:
              examples:
                fast:
                  x-mock-delay: 0
                  value:
                    fast: true
  /drop-reset:
    get:
      responses:
        '200':
          description: OK
          content:
            application/json:
              examples:
                dropped:
                  x-mock-drop: reset
                  value:
                    ok: true
  /drop-close:
    get:
      responses:
        '200':
          description: OK
          content:
            application/json:
              examples:
                dropped:
                  x-mock-drop: close
                  value:
                    ok: true
`

func newFaultServer(t *testing.T, globalDelay time.Duration) *Server {
	t.Helper()
	spec := mustOpenAPISpec(t, delayDropOpenAPISpec)
	srv, err := New(Config{
		Port:             0,
		Delay:            globalDelay,
		HistorySize:      DefaultHistorySize,
		EnableControlAPI: true,
	}, []loader.SchemaInfo{{Kind: loader.KindOpenAPI, Spec: spec, Prefix: ""}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	return srv
}

func rawTCPRequest(addr, method, path, body string) ([]byte, error) {
	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		return nil, err
	}
	defer conn.Close() //nolint:errcheck
	if err := conn.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		return nil, err
	}
	request := fmt.Sprintf("%s %s HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n%s",
		method, path, len(body), body)
	if _, err := conn.Write([]byte(request)); err != nil {
		return nil, err
	}
	return io.ReadAll(conn)
}

func getJSON(t *testing.T, url string) (int, map[string]any, time.Duration) {
	t.Helper()
	start := time.Now()
	resp, err := http.Get(url)
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck
	var body map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&body)
	return resp.StatusCode, body, time.Since(start)
}

/*
Scenario: Effective delay uses local presence over global default
Given global and local delay combinations including explicit zero
When the effective delay is resolved
Then a declared local delay replaces the global value in either direction

Related spec scenarios: RS.MSC.66
*/
func TestEffectiveDelayMs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		global   time.Duration
		localMs  int
		hasLocal bool
		want     int
	}{
		{name: "absent local uses global", global: 500 * time.Millisecond, want: 500},
		{name: "local smaller overrides global", global: 500 * time.Millisecond, localMs: 120, hasLocal: true, want: 120},
		{name: "local zero cancels global", global: 500 * time.Millisecond, localMs: 0, hasLocal: true, want: 0},
		{name: "local larger overrides zero global", global: 0, localMs: 80, hasLocal: true, want: 80},
		{name: "absent local with zero global", global: 0, want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, effectiveDelayMs(tt.global, tt.localMs, tt.hasLocal))
		})
	}
}

/*
Scenario: Global delay applies to mocks, excludes management, and is overridden locally
Given a server with a 200ms global delay and sync delay examples
When management and mocked requests are made with and without local delays
Then management responses are immediate, global-delayed mocks wait, and local
zero/positive delays override the global amount

Related spec scenarios: RS.MSC.64, RS.MSC.65, RS.MSC.66, RS.MAPI.91
*/
func TestGlobalDelayScopeOverrideAndManagementExclusion(t *testing.T) {
	t.Parallel()

	srv := newFaultServer(t, 200*time.Millisecond)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	// Management endpoint must not inherit global delay.
	status, _, elapsed := getJSON(t, ts.URL+"/_mock/requests")
	assert.Equal(t, http.StatusOK, status)
	assert.Less(t, elapsed, 100*time.Millisecond, "management endpoint must not be delayed")

	// No local delay: global delay applies.
	status, _, elapsed = getJSON(t, ts.URL+"/global")
	assert.Equal(t, http.StatusOK, status)
	assert.GreaterOrEqual(t, elapsed, 170*time.Millisecond)

	// Explicit local zero cancels global delay.
	status, _, elapsed = getJSON(t, ts.URL+"/static-zero")
	assert.Equal(t, http.StatusOK, status)
	assert.Less(t, elapsed, 100*time.Millisecond, "explicit zero must cancel global delay")

	// Local positive delay replaces global delay (downward in this case).
	addExample(t, ts.URL, `{"path":"/global","delay":50,"response":{"code":200,"body":{"dynamic":true}}}`)
	status, _, elapsed = getJSON(t, ts.URL+"/global")
	assert.Equal(t, http.StatusOK, status)
	assert.GreaterOrEqual(t, elapsed, 35*time.Millisecond)
	assert.Less(t, elapsed, 170*time.Millisecond, "local delay must replace, not add to, global delay")
}

/*
Scenario: OpenAPI static example delay accepts duration strings
Given a static OpenAPI example declaring x-mock-delay as a duration string
When the matching HTTP request is made
Then the response is delayed by the rounded millisecond amount

Related spec scenarios: RS.EXT.47, RS.EXT.50
*/
func TestOpenAPIStaticDurationDelay(t *testing.T) {
	t.Parallel()

	srv := newFaultServer(t, 0)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	status, body, elapsed := getJSON(t, ts.URL+"/static-delay")
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, true, body["delayed"])
	assert.GreaterOrEqual(t, elapsed, 60*time.Millisecond)
	assert.Less(t, elapsed, 700*time.Millisecond)
}

/*
Scenario: Management delay accepts duration strings on sync targets
Given an OpenAPI target and POST /_mock/examples bodies with duration delays
When valid and invalid values are submitted
Then valid values register (including sync targets) and invalid values return 400

Related spec scenarios: RS.MAPI.82, RS.MAPI.86, RS.MAPI.87
*/
func TestManagementSyncDelayDurationAndValidation(t *testing.T) {
	t.Parallel()

	srv := newFaultServer(t, 0)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	addExample(t, ts.URL, `{"path":"/global","delay":"60ms","response":{"code":200,"body":{"dynamic":true}}}`)
	status, _, elapsed := getJSON(t, ts.URL+"/global")
	assert.Equal(t, http.StatusOK, status)
	assert.GreaterOrEqual(t, elapsed, 45*time.Millisecond)

	for _, body := range []string{
		`{"path":"/global","delay":"soon","response":{"code":200,"body":{"a":1}}}`,
		`{"path":"/global","delay":"-1s","response":{"code":200,"body":{"a":1}}}`,
		`{"path":"/global","delay":1.5,"response":{"code":200,"body":{"a":1}}}`,
		`{"path":"/global","delay":86400001,"response":{"code":200,"body":{"a":1}}}`,
		`{"path":"/global","drop":"hang","response":{"code":200,"body":{"a":1}}}`,
	} {
		resp := postExample(t, ts.URL, body)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "body=%s", body)
		resp.Body.Close() //nolint:errcheck
	}

	// Valid sync drop is accepted.
	resp := postExample(t, ts.URL, `{"path":"/static-delay","drop":"close","response":{"code":200,"body":{"a":1}}}`)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	resp.Body.Close() //nolint:errcheck
}

/*
Scenario: Drop is rejected on emission but accepted on async replies
Given an AsyncAPI server and management example requests
When drop is combined with event/interval emission versus a reply example
Then emission drops return 400 and reply drops register

Related spec scenarios: RS.MAPI.88
*/
func TestManagementDropEmissionRejected(t *testing.T) {
	t.Parallel()

	srv := newPushServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	for _, body := range []string{
		`{"channel":"/alerts","conditions":{"{$event.name}":"levelUp"},"drop":"reset","response":{"code":200,"body":{"a":1}}}`,
		`{"channel":"/alerts","interval":100,"drop":"close","response":{"code":200,"body":{"a":1}}}`,
	} {
		resp := postExample(t, ts.URL, body)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "body=%s", body)
		resp.Body.Close() //nolint:errcheck
	}

	resp := postExample(t, ts.URL, `{"channel":"/alerts","drop":"reset","response":{"code":200,"body":{"a":1}}}`)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	resp.Body.Close() //nolint:errcheck
}

/*
Scenario: HTTP drop reset closes abruptly while drop close closes cleanly
Given OpenAPI examples declaring x-mock-drop reset and close
When raw HTTP/1.1 requests are sent
Then reset produces no response with a connection error and close produces no
response with clean EOF

Related spec scenarios: RS.MSC.67, RS.MSC.68, RS.ASP.26
*/
func TestHTTPDropResetAndClose(t *testing.T) {
	t.Parallel()

	srv := newFaultServer(t, 0)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck
	addr := ts.Listener.Addr().String()

	data, err := rawTCPRequest(addr, http.MethodGet, "/drop-reset", "")
	assert.Empty(t, data, "reset drop must not send a response")
	require.Error(t, err, "reset drop must abort the connection")
	assert.True(t, errors.Is(err, syscall.ECONNRESET) || !errors.Is(err, io.EOF),
		"reset should surface as a connection reset/abrupt read error, got %v", err)

	data, err = rawTCPRequest(addr, http.MethodGet, "/drop-close", "")
	assert.Empty(t, data, "close drop must not send a response")
	require.NoError(t, err, "clean close should read EOF without a transport error")
}

/*
Scenario: Delayed drop does not block other requests and records history metadata
Given a delayed dropped dynamic example and a normal fast example
When both are requested
Then the normal request is served immediately while the dropped request waits,
and history records delay with responseCode 0 and no extra fields

Related spec scenarios: RS.MSC.69, RS.MSC.70, RS.MAPI.89, RS.MAPI.90
*/
func TestHTTPDelayedDropHistoryAndNonBlocking(t *testing.T) {
	t.Parallel()

	srv := newFaultServer(t, 0)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck
	addr := ts.Listener.Addr().String()

	addExample(t, ts.URL, `{"path":"/global","delay":"120ms","drop":"reset","response":{"code":200,"body":{"x":1}}}`)

	type rawResult struct {
		data []byte
		err  error
	}
	dropCh := make(chan rawResult, 1)
	go func() {
		data, err := rawTCPRequest(addr, http.MethodGet, "/global", "")
		dropCh <- rawResult{data: data, err: err}
	}()

	time.Sleep(20 * time.Millisecond)
	status, _, elapsed := getJSON(t, ts.URL+"/static-zero")
	assert.Equal(t, http.StatusOK, status)
	assert.Less(t, elapsed, 100*time.Millisecond, "normal request must not wait for delayed drop")

	res := <-dropCh
	assert.Empty(t, res.data)
	assert.Error(t, res.err)

	require.Eventually(t, func() bool {
		for _, rec := range srv.historyStore.GetAll() {
			if rec.Path == "/global" {
				return true
			}
		}
		return false
	}, time.Second, 5*time.Millisecond)

	var dropped *RequestRecord
	records := srv.historyStore.GetAll()
	for i := range records {
		if records[i].Path == "/global" {
			rec := records[i]
			dropped = &rec
		}
	}
	require.NotNil(t, dropped)
	assert.Equal(t, 120, dropped.Delay)
	require.NotNil(t, dropped.Response)
	assert.Equal(t, 0, dropped.Response.StatusCode, "dropped exchange must record responseCode 0")
	assert.Empty(t, dropped.Response.Body)

	req, err := http.NewRequest(http.MethodGet, ts.URL+"/_mock/requests?order=asc", nil)
	require.NoError(t, err)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck
	var payload struct {
		Data []map[string]any `json:"data"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&payload))
	found := false
	for _, item := range payload.Data {
		if item["url"] == "/global?" {
			found = true
			assert.Equal(t, float64(0), item["responseCode"])
			assert.Equal(t, float64(120), item["delay"])
			assert.NotContains(t, item, "durationMs")
			assert.NotContains(t, item, "responseWritten")
			assert.NotContains(t, item, "drop")
		}
	}
	assert.True(t, found)
}

/*
Scenario: Server shutdown cancels pending delayed drops
Given a request waiting on a delayed drop
When the server shuts down before the delay elapses
Then shutdown returns promptly and the pending drop is cancelled

Related spec scenarios: RS.MSC.69
*/
func TestHTTPDelayedDropShutdownCancels(t *testing.T) {
	t.Parallel()

	srv := newFaultServer(t, 0)
	ln, port, err := srv.Listen()
	require.NoError(t, err)
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	baseURL := "http://" + addr

	addExample(t, baseURL, `{"path":"/global","delay":"5s","drop":"reset","response":{"code":200,"body":{"x":1}}}`)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = rawTCPRequest(addr, http.MethodGet, "/global", "")
	}()
	time.Sleep(50 * time.Millisecond)

	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	require.NoError(t, srv.Shutdown(ctx))
	assert.Less(t, time.Since(start), 800*time.Millisecond, "shutdown must cancel pending delay")

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("pending delayed drop did not stop after shutdown")
	}
	if err := <-serveErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
		t.Logf("serve returned: %v", err)
	}
}

/*
Scenario: Async management endpoints ignore global delay
Given a server with a global delay and async management endpoints
When push, fire-event, consumer discovery, and stream endpoints are called
Then they respond without the global delay while explicit push delay is accepted

Related spec scenarios: RS.AMG.33, RS.AMG.34
*/
func TestManagementAsyncEndpointsIgnoreGlobalDelay(t *testing.T) {
	t.Parallel()

	doc := parsePushDoc(t)
	srv, err := New(Config{
		Delay:            200 * time.Millisecond,
		HistorySize:      DefaultHistorySize,
		EnableControlAPI: true,
	}, []loader.SchemaInfo{{Kind: loader.KindAsyncAPI, Async: doc, Prefix: ""}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	start := time.Now()
	resp, err := http.Post(ts.URL+"/_mock/async/messages", "application/json",
		strings.NewReader(`{"channel":"/alerts","payload":{"x":1},"delay":150}`))
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	resp.Body.Close() //nolint:errcheck
	assert.Less(t, time.Since(start), 100*time.Millisecond, "management push must not wait for global or explicit delay")

	status, _, elapsed := getJSON(t, ts.URL+"/_mock/async/consumers")
	assert.Equal(t, http.StatusOK, status)
	assert.Less(t, elapsed, 100*time.Millisecond)

	start = time.Now()
	resp, err = http.Get(ts.URL + "/_mock/stream")
	require.NoError(t, err)
	assert.Equal(t, http.StatusMethodNotAllowed, resp.StatusCode)
	resp.Body.Close() //nolint:errcheck
	assert.Less(t, time.Since(start), 100*time.Millisecond)
}
