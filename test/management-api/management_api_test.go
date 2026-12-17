package managementapi_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mamonth/oasmock/test/_shared/binhelper"
	"github.com/mamonth/oasmock/test/_shared/clihelper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

/*
Scenario: Adding a conditional example
Given a running server
When a POST request to /_mock/examples includes conditions object with runtime expressions
Then the server stores the example and will match it only when conditions are satisfied

Related spec scenarios: RS.MAPI.3
*/
func TestManagementAPIConditionalExample(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	t.Parallel()

	// Start CLI server with test schema (control API enabled by default) and auto port discovery
	cmd, errCh, port := clihelper.Cmd(t).SetSchema("../_shared/resources/test.yaml", "").Run()
	defer clihelper.StopServer(t, cmd)

	// Wait for server to be ready
	if !clihelper.WaitForServer(t, port, 2*time.Second) {
		t.Fatal("server did not start within timeout")
	}

	// Add a conditional example based on query parameter
	exampleJSON := `{
		"path": "/conditional",
		"method": "GET",
		"once": false,
		"conditions": {
			"{$request.query.mode}": "test"
		},
		"response": {
			"code": 200,
			"headers": { "X-Condition": "matched" },
			"body": { "status": "conditional" }
		}
	}`
	resp, err := http.Post(fmt.Sprintf("http://localhost:%d/_mock/examples", port), "application/json", strings.NewReader(exampleJSON))
	require.NoError(t, err, "failed to POST conditional example")
	defer resp.Body.Close() //nolint:errcheck
	assert.Equal(t, 200, resp.StatusCode, "expected status 200")
	var result map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&result), "failed to decode response")
	success, ok := result["success"].(bool)
	require.True(t, ok, "success field missing or not bool")
	assert.True(t, success, "expected success true")

	// Make request with matching query parameter
	req, err := http.Get(fmt.Sprintf("http://localhost:%d/conditional?mode=test", port))
	require.NoError(t, err, "failed to make matching request")
	defer req.Body.Close() //nolint:errcheck
	assert.Equal(t, 200, req.StatusCode, "expected status 200")
	assert.Equal(t, "matched", req.Header.Get("X-Condition"), "expected X-Condition header 'matched'")
	var data map[string]any
	require.NoError(t, json.NewDecoder(req.Body).Decode(&data), "failed to decode response")
	assert.Equal(t, "conditional", data["status"], "expected status 'conditional'")

	// Make request with non-matching query parameter (should not match conditional example, fallback to default)
	req2, err := http.Get(fmt.Sprintf("http://localhost:%d/conditional?mode=other", port))
	require.NoError(t, err, "failed to make non-matching request")
	defer req2.Body.Close() //nolint:errcheck
	// Expect 501 because no default example defined for /conditional (route exists but no example matches)
	assert.Equal(t, 501, req2.StatusCode, "expected status 501 for non-matching condition")

	// Check for any errors from the server process
	select {
	case err := <-errCh:
		if err != nil && err.Error() != "signal: terminated" {
			t.Logf("server process exited with error: %v", err)
		}
	default:
		// No error yet, process still running
	}
}

/*
Scenario: Adding a one-time example
Given a running server
When a POST request to /_mock/examples includes once: true
Then the server stores the example as one-time (disposed after first match)

Related spec scenarios: RS.MAPI.4
*/
func TestManagementAPIOneTimeExample(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	t.Parallel()

	// Start CLI server with test schema (control API enabled by default) and auto port discovery
	cmd, errCh, port := clihelper.Cmd(t).SetSchema("../_shared/resources/test.yaml", "").Run()
	defer clihelper.StopServer(t, cmd)

	// Wait for server to be ready
	if !clihelper.WaitForServer(t, port, 2*time.Second) {
		t.Fatal("server did not start within timeout")
	}

	// Add a one-time example
	exampleJSON := `{
		"path": "/once",
		"method": "GET",
		"once": true,
		"conditions": {},
		"response": {
			"code": 200,
			"headers": { "X-Once": "first" },
			"body": { "message": "first and only" }
		}
	}`
	resp, err := http.Post(fmt.Sprintf("http://localhost:%d/_mock/examples", port), "application/json", strings.NewReader(exampleJSON))
	require.NoError(t, err, "failed to POST one-time example")
	defer resp.Body.Close() //nolint:errcheck
	assert.Equal(t, 200, resp.StatusCode, "expected status 200")
	var result map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&result), "failed to decode response")
	success, ok := result["success"].(bool)
	require.True(t, ok, "success field missing or not bool")
	assert.True(t, success, "expected success true")

	// First request should match the one-time example
	req1, err := http.Get(fmt.Sprintf("http://localhost:%d/once", port))
	require.NoError(t, err, "failed to make first request")
	defer req1.Body.Close() //nolint:errcheck
	assert.Equal(t, 200, req1.StatusCode, "expected status 200")
	assert.Equal(t, "first", req1.Header.Get("X-Once"), "expected X-Once header 'first'")
	var data1 map[string]any
	require.NoError(t, json.NewDecoder(req1.Body).Decode(&data1), "failed to decode response")
	assert.Equal(t, "first and only", data1["message"], "expected message 'first and only'")

	// Second request should not match the one-time example (should be removed)
	req2, err := http.Get(fmt.Sprintf("http://localhost:%d/once", port))
	require.NoError(t, err, "failed to make second request")
	defer req2.Body.Close() //nolint:errcheck
	// Expect 501 because no default example defined for /once (route exists but no example matches)
	assert.Equal(t, 501, req2.StatusCode, "expected status 501 after one-time example consumed")

	// Check for any errors from the server process
	select {
	case err := <-errCh:
		if err != nil && err.Error() != "signal: terminated" {
			t.Logf("server process exited with error: %v", err)
		}
	default:
		// No error yet, process still running
	}
}

/*
Scenario: Adding an example with validation disabled
Given a running server
When a POST request to /_mock/examples includes validate: false
Then the server does not validate the example data against the OpenAPI schema

Related spec scenarios: RS.MAPI.5
*/
func TestManagementAPIValidationDisabled(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	t.Parallel()

	// Start CLI server with test schema (control API enabled by default) and auto port discovery
	cmd, errCh, port := clihelper.Cmd(t).SetSchema("../_shared/resources/test.yaml", "").Run()
	defer clihelper.StopServer(t, cmd)

	// Wait for server to be ready
	if !clihelper.WaitForServer(t, port, 2*time.Second) {
		t.Fatal("server did not start within timeout")
	}

	// Add an example with validation disabled (path not in schema, but should be accepted)
	exampleJSON := `{
		"path": "/not-in-schema",
		"method": "GET",
		"once": false,
		"validate": false,
		"conditions": {},
		"response": {
			"code": 200,
			"headers": {},
			"body": { "custom": "path" }
		}
	}`
	resp, err := http.Post(fmt.Sprintf("http://localhost:%d/_mock/examples", port), "application/json", strings.NewReader(exampleJSON))
	require.NoError(t, err, "failed to POST example with validation disabled")
	defer resp.Body.Close() //nolint:errcheck
	assert.Equal(t, 200, resp.StatusCode, "expected status 200")
	var result map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&result), "failed to decode response")
	success, ok := result["success"].(bool)
	require.True(t, ok, "success field missing or not bool")
	assert.True(t, success, "expected success true")

	// Make request to the custom path
	req, err := http.Get(fmt.Sprintf("http://localhost:%d/not-in-schema", port))
	require.NoError(t, err, "failed to make request")
	defer req.Body.Close() //nolint:errcheck
	assert.Equal(t, 200, req.StatusCode, "expected status 200")
	var data map[string]any
	require.NoError(t, json.NewDecoder(req.Body).Decode(&data), "failed to decode response")
	assert.Equal(t, "path", data["custom"], "expected custom field 'path'")

	// Check for any errors from the server process
	select {
	case err := <-errCh:
		if err != nil && err.Error() != "signal: terminated" {
			t.Logf("server process exited with error: %v", err)
		}
	default:
		// No error yet, process still running
	}
}

/*
Scenario: ExampleResponse structure
Given a running server
When an example response is provided
Then it includes code (integer), headers (object), and body (any JSON value)

Related spec scenarios: RS.MAPI.15
*/
func TestManagementAPIExampleResponseStructure(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	t.Parallel()

	// Start CLI server with test schema (control API enabled by default) and auto port discovery
	cmd, errCh, port := clihelper.Cmd(t).SetSchema("../_shared/resources/test.yaml", "").Run()
	defer clihelper.StopServer(t, cmd)

	// Wait for server to be ready
	if !clihelper.WaitForServer(t, port, 2*time.Second) {
		t.Fatal("server did not start within timeout")
	}

	// Add an example with full response structure
	exampleJSON := `{
		"path": "/structured",
		"method": "GET",
		"once": false,
		"conditions": {},
		"response": {
			"code": 201,
			"headers": { "X-Custom": "value", "Content-Type": "application/json" },
			"body": { "nested": { "array": [1, 2, 3] }, "string": "text" }
		}
	}`
	resp, err := http.Post(fmt.Sprintf("http://localhost:%d/_mock/examples", port), "application/json", strings.NewReader(exampleJSON))
	require.NoError(t, err, "failed to POST example")
	defer resp.Body.Close() //nolint:errcheck
	assert.Equal(t, 200, resp.StatusCode, "expected status 200")
	var result map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&result), "failed to decode response")
	success, ok := result["success"].(bool)
	require.True(t, ok, "success field missing or not bool")
	assert.True(t, success, "expected success true")

	// Make request and verify response structure matches
	req, err := http.Get(fmt.Sprintf("http://localhost:%d/structured", port))
	require.NoError(t, err, "failed to make request")
	defer req.Body.Close() //nolint:errcheck
	assert.Equal(t, 201, req.StatusCode, "expected status 201")
	assert.Equal(t, "value", req.Header.Get("X-Custom"), "expected X-Custom header 'value'")
	assert.Equal(t, "application/json", req.Header.Get("Content-Type"), "expected Content-Type header 'application/json'")
	var data map[string]any
	require.NoError(t, json.NewDecoder(req.Body).Decode(&data), "failed to decode response")
	nested, ok := data["nested"].(map[string]any)
	require.True(t, ok, "nested field missing or not object")
	arr, ok := nested["array"].([]any)
	require.True(t, ok, "array field missing or not array")
	assert.Len(t, arr, 3, "expected array length 3")
	assert.Equal(t, "text", data["string"], "expected string field 'text'")

	// Check for any errors from the server process
	select {
	case err := <-errCh:
		if err != nil && err.Error() != "signal: terminated" {
			t.Logf("server process exited with error: %v", err)
		}
	default:
		// No error yet, process still running
	}
}

/*
Scenario: Management API endpoint accessible
Given a running server with control API enabled (default)
When a GET request is sent to /_mock/requests and a valid POST is sent to /_mock/examples
Then the server responds to /_mock/requests with HTTP 200 and a JSON list of recent requests, and to /_mock/examples with HTTP 200 and a success payload

Related spec scenarios: RS.MAPI.1
*/
func TestManagementAPIAccessible(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	t.Parallel()

	// Start CLI server with test schema (control API enabled by default) and auto port discovery
	cmd, errCh, port := clihelper.Cmd(t).SetSchema("../_shared/resources/test.yaml", "").SetVerbose(true).Run()
	defer clihelper.StopServer(t, cmd)

	// Wait for server to be ready
	if !clihelper.WaitForServer(t, port, 2*time.Second) {
		t.Fatal("server did not start within timeout")
	}

	// Make a request to management API endpoint
	resp, err := http.Get(fmt.Sprintf("http://localhost:%d/_mock/requests", port))
	require.NoError(t, err, "failed to GET /_mock/requests")
	defer resp.Body.Close() //nolint:errcheck
	assert.Equal(t, 200, resp.StatusCode, "expected status 200")
	assert.Equal(t, "application/json", resp.Header.Get("Content-Type"), "expected JSON content type")
	var result map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&result), "failed to decode response")
	_, ok := result["data"].([]any)
	assert.True(t, ok, "response missing data array")

	exampleJSON := `{
		"path": "/users",
		"method": "GET",
		"once": false,
		"conditions": {},
		"response": {
			"code": 200,
			"body": { "message": "management api accessible" }
		}
	}`
	examplesResp, err := http.Post(fmt.Sprintf("http://localhost:%d/_mock/examples", port), "application/json", strings.NewReader(exampleJSON))
	require.NoError(t, err, "failed to POST /_mock/examples")
	defer examplesResp.Body.Close() //nolint:errcheck
	assert.Equal(t, http.StatusOK, examplesResp.StatusCode, "expected status 200 from /_mock/examples")
	assert.Equal(t, "application/json", examplesResp.Header.Get("Content-Type"), "expected JSON content type from /_mock/examples")
	var exampleResult map[string]any
	require.NoError(t, json.NewDecoder(examplesResp.Body).Decode(&exampleResult), "failed to decode /_mock/examples response")
	success, ok := exampleResult["success"].(bool)
	require.True(t, ok, "success field missing or not bool")
	assert.True(t, success, "expected success true from /_mock/examples")

	// Check for any errors from the server process
	select {
	case err := <-errCh:
		if err != nil && err.Error() != "signal: terminated" {
			t.Logf("server process exited with error: %v", err)
		}
	default:
		// No error yet, process still running
	}
}

/*
Scenario: Adding an example with TTL and verifying expiry
Given a running server
When a POST request to /_mock/examples includes ttl: 1
Then the example is returned before expiry and becomes unavailable after expiry

Related spec scenarios: RS.MSC.40, RS.MSC.41
*/
func TestManagementAPITTLExpiration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	t.Parallel()

	cmd, errCh, port := clihelper.Cmd(t).SetSchema("../_shared/resources/test.yaml", "").Run()
	defer clihelper.StopServer(t, cmd)

	if !clihelper.WaitForServer(t, port, 2*time.Second) {
		t.Fatal("server did not start within timeout")
	}

	// Add an example with a 1-second TTL
	exampleJSON := `{
		"path": "/conditional",
		"method": "GET",
		"ttl": 1,
		"response": {
			"code": 200,
			"headers": { "X-TTL": "short-lived" },
			"body": { "message": "expires soon" }
		}
	}`
	resp, err := http.Post(fmt.Sprintf("http://localhost:%d/_mock/examples", port), "application/json", strings.NewReader(exampleJSON))
	require.NoError(t, err, "failed to POST example with TTL")
	resp.Body.Close() //nolint:errcheck
	assert.Equal(t, 200, resp.StatusCode, "expected status 200")

	// Before expiry the example should be served
	req1, err := http.Get(fmt.Sprintf("http://localhost:%d/conditional", port))
	require.NoError(t, err, "failed to make request before expiry")
	defer req1.Body.Close() //nolint:errcheck
	assert.Equal(t, 200, req1.StatusCode, "expected status 200 before expiry")
	assert.Equal(t, "short-lived", req1.Header.Get("X-TTL"), "expected TTL example to be served before expiry")

	// After expiry the example should no longer be available (route exists, no example)
	require.Eventually(t, func() bool {
		req, err := http.Get(fmt.Sprintf("http://localhost:%d/conditional", port))
		if err != nil {
			return false
		}
		defer req.Body.Close() //nolint:errcheck
		return req.StatusCode == http.StatusNotImplemented
	}, 4*time.Second, 100*time.Millisecond, "expected status 501 after TTL expiry")

	// Check for any errors from the server process
	select {
	case err := <-errCh:
		if err != nil && err.Error() != "signal: terminated" {
			t.Logf("server process exited with error: %v", err)
		}
	default:
		// No error yet, process still running
	}
}

// safeBuffer is a goroutine-safe bytes.Buffer used to capture server stderr
// while the process is still running.
type safeBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *safeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *safeBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

/*
Scenario: Debug logging on example removal
Given a running server with verbose logging enabled
When a TTL example expires and the background sweep removes it
Then a debug-level log entry about the removal is emitted

Related spec scenarios: RS.MSC.47
*/
func TestManagementAPITTLDebugLog(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	t.Parallel()

	// Start the server manually to capture stderr (debug log output).
	ln, err := net.Listen("tcp", ":0")
	require.NoError(t, err, "failed to find free port")
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	cmd := exec.Command(binhelper.GetBuilded(t), "mock",
		"--from", "../_shared/resources/test.yaml",
		"--port", fmt.Sprintf("%d", port),
		"--verbose")
	var stderr safeBuffer
	cmd.Stderr = &stderr
	require.NoError(t, cmd.Start(), "failed to start oasmock")
	defer func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		_ = cmd.Wait()
	}()

	if !clihelper.WaitForServer(t, port, 2*time.Second) {
		t.Fatal("server did not start within timeout")
	}

	// Add a short-lived example
	exampleJSON := `{
		"path": "/conditional",
		"method": "GET",
		"ttl": 1,
		"response": { "code": 200, "body": { "message": "expires soon" } }
	}`
	resp, err := http.Post(fmt.Sprintf("http://localhost:%d/_mock/examples", port), "application/json", strings.NewReader(exampleJSON))
	require.NoError(t, err, "failed to POST example with TTL")
	resp.Body.Close() //nolint:errcheck
	assert.Equal(t, 200, resp.StatusCode, "expected status 200")

	// Wait for the sweep (1s ticker) to remove the expired example and log it
	require.Eventually(t, func() bool {
		return strings.Contains(stderr.String(), "Removed expired dynamic example")
	}, 4*time.Second, 100*time.Millisecond, "expected debug log about removed expired example")
}

/*
Scenario: Managing state through the management API
Given a running server
When a fresh store is listed, then state is written with values, templates and operators, read, listed, partially applied, validated, cleared, and an oversized write is attempted
Then the fresh store has no namespaces, values round-trip, templates use the pre-apply snapshot, operators and null semantics apply, invalid requests mutate nothing, conflicting targets apply partially, clearing empties it, and the oversized write is rejected with 413

Related spec scenarios: RS.MAPI.56, RS.MAPI.57, RS.MAPI.58, RS.MAPI.59, RS.MAPI.60, RS.MAPI.61, RS.MAPI.62, RS.MAPI.93, RS.MAPI.94, RS.MAPI.95, RS.MAPI.96, RS.MAPI.97, RS.MAPI.99, RS.MAPI.100, RS.MAPI.101, RS.MAPI.103, RS.MAPI.104, RS.MAPI.105
*/
func TestManagementAPIState(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	t.Parallel()

	cmd, _, port := clihelper.Cmd(t).SetSchema("../_shared/resources/test-state.yaml", "").Run()
	defer clihelper.StopServer(t, cmd)

	if !clihelper.WaitForServer(t, port, 2*time.Second) {
		t.Fatal("server did not start within timeout")
	}
	base := fmt.Sprintf("http://localhost:%d/_mock/state", port)

	getNamespace := func() map[string]any {
		t.Helper()
		resp, err := http.Get(base + "/")
		require.NoError(t, err, "failed to GET namespace state")
		defer resp.Body.Close() //nolint:errcheck
		require.Equal(t, http.StatusOK, resp.StatusCode)
		var body struct {
			Data map[string]any `json:"data"`
		}
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
		return body.Data
	}

	// A fresh store exposes no namespaces: the "" key is not invented.
	freshResp, freshErr := http.Get(base)
	require.NoError(t, freshErr, "failed to GET all state on a fresh store")
	defer freshResp.Body.Close() //nolint:errcheck
	require.Equal(t, http.StatusOK, freshResp.StatusCode)
	var freshBody struct {
		Data map[string]map[string]any `json:"data"`
	}
	require.NoError(t, json.NewDecoder(freshResp.Body).Decode(&freshBody))
	assert.Empty(t, freshBody.Data, "fresh store has no namespaces")

	// Write through the exact /_mock/state alias (no trailing slash) with
	// multiple plain values, an explicit value wrapper, and an increment.
	resp, err := http.Post(base, "application/json", strings.NewReader(`{"values":{
		"orders.account-1":[{"id":1},{"id":2}],
		"depth.TONUSDT":{"value":{"lastUpdateId":1000,"bids":[],"asks":[]}},
		"depth.counter":{"increment":1},
		"symbol":"TONUSDT",
		"deleteMe":{"value":1},
		"partial.bad":5
	}}`))
	require.NoError(t, err, "failed to POST state")
	defer resp.Body.Close() //nolint:errcheck
	require.Equal(t, http.StatusOK, resp.StatusCode, "expected POST status 200")

	data := getNamespace()
	orders, ok := data["orders"].(map[string]any)
	require.True(t, ok, "orders must be a nested object")
	arr, ok := orders["account-1"].([]any)
	require.True(t, ok, "orders.account-1 must be an array")
	assert.Len(t, arr, 2, "expected the stored array")
	depth, ok := data["depth"].(map[string]any)
	require.True(t, ok)
	tonusdt, ok := depth["TONUSDT"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, 1000.0, tonusdt["lastUpdateId"])
	assert.Equal(t, 1.0, depth["counter"])
	assert.Equal(t, "TONUSDT", data["symbol"])
	assert.Equal(t, 1.0, data["deleteMe"])
	assert.Equal(t, 5.0, data["partial"].(map[string]any)["bad"])

	// Second write via the trailing-slash empty namespace: templates in keys
	// and values, increment, append, merge, and plain-null deletion. Templates
	// resolve against the pre-apply snapshot (derived=1000 before increment).
	resp, err = http.Post(base+"/", "application/json", strings.NewReader(`{"values":{
		"depth.{$state.symbol}.lastUpdateId":{"increment":1},
		"depth.derived":"{$state.depth.TONUSDT.lastUpdateId}",
		"orders.extra":{"append":[{"id":3}]},
		"depth.meta":{"merge":{"asks":[["101","3"]]}},
		"deleteMe":null
	}}`))
	require.NoError(t, err, "failed to POST templated state")
	require.Equal(t, http.StatusOK, resp.StatusCode, "expected POST status 200")

	data = getNamespace()
	depth, ok = data["depth"].(map[string]any)
	require.True(t, ok)
	tonusdt, ok = depth["TONUSDT"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, 1001.0, tonusdt["lastUpdateId"], "templated dynamic key increment")
	assert.Equal(t, 1000.0, depth["derived"], "template resolves pre-apply snapshot")
	orders, ok = data["orders"].(map[string]any)
	require.True(t, ok)
	extra, ok := orders["extra"].([]any)
	require.True(t, ok)
	assert.Equal(t, []any{map[string]any{"id": 3.0}}, extra)
	meta, ok := depth["meta"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, []any{[]any{"101", "3"}}, meta["asks"])
	assert.NotContains(t, data, "deleteMe", "plain null deletes the key")

	// Legacy single-key body is rejected and cannot mutate state.
	resp, err = http.Post(base+"/", "application/json",
		strings.NewReader(`{"key":"legacy","value":1}`))
	require.NoError(t, err, "failed to POST legacy state body")
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.NotContains(t, getNamespace(), "legacy")

	// Malformed operator payload rejects the whole request without mutation.
	resp, err = http.Post(base+"/", "application/json",
		strings.NewReader(`{"values":{"good":1,"bad":{"append":"not-array"}}}`))
	require.NoError(t, err, "failed to POST malformed operator state")
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)
	data = getNamespace()
	assert.NotContains(t, data, "good", "no key is mutated on validation failure")
	assert.NotContains(t, data, "bad")

	// Runtime target-type conflict applies partially: the conflicting key is
	// skipped while the other key is applied.
	resp, err = http.Post(base+"/", "application/json",
		strings.NewReader(`{"values":{"partial.good":1,"partial.bad":{"append":[1]}}}`))
	require.NoError(t, err, "failed to POST partial state")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	data = getNamespace()
	partial, ok := data["partial"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, 1.0, partial["good"])
	assert.Equal(t, 5.0, partial["bad"], "conflicting append target is skipped")

	// List all state includes the empty namespace under the "" key.
	resp, err = http.Get(base)
	require.NoError(t, err, "failed to GET all state")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var allBody struct {
		Data map[string]map[string]any `json:"data"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&allBody))
	resp.Body.Close() //nolint:errcheck
	assert.Contains(t, allBody.Data, "", "empty prefix serialized under the empty key")

	// An oversized write is rejected with 413 and does not mutate state.
	oversized := fmt.Sprintf(`{"values":{"big":"%s"}}`, strings.Repeat("a", (1<<20)+100))
	resp, err = http.Post(base+"/", "application/json", strings.NewReader(oversized))
	require.NoError(t, err, "failed to POST oversized state")
	require.Equal(t, http.StatusRequestEntityTooLarge, resp.StatusCode, "expected 413")
	resp.Body.Close() //nolint:errcheck
	assert.NotContains(t, getNamespace(), "big", "oversized write must not mutate state")

	// Clear the empty namespace.
	delReq, err := http.NewRequest(http.MethodDelete, base+"/", nil)
	require.NoError(t, err)
	delResp, err := http.DefaultClient.Do(delReq)
	require.NoError(t, err, "failed to DELETE namespace state")
	require.Equal(t, http.StatusOK, delResp.StatusCode)
	delResp.Body.Close() //nolint:errcheck

	assert.Empty(t, getNamespace(), "namespace cleared")
}
