package servercore_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mamonth/oasmock/test/_shared/clihelper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func integrationRawRequest(t *testing.T, addr, method, path, body string) ([]byte, error) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, time.Second)
	require.NoError(t, err)
	defer conn.Close() //nolint:errcheck
	require.NoError(t, conn.SetDeadline(time.Now().Add(2*time.Second)))
	req := fmt.Sprintf("%s %s HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n%s",
		method, path, len(body), body)
	if _, err := conn.Write([]byte(req)); err != nil {
		return nil, err
	}
	return io.ReadAll(conn)
}

func integrationAddExample(t *testing.T, baseURL, body string) {
	t.Helper()
	resp, err := http.Post(baseURL+"/_mock/examples", "application/json", strings.NewReader(body))
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck
	require.Equal(t, http.StatusOK, resp.StatusCode, "body=%s", body)
}

func integrationGetJSON(t *testing.T, url string) (int, map[string]any, time.Duration) {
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
Scenario: End-to-end delay override, once fallback, and drop over the CLI server
Given a CLI server started with a global delay and management API enabled
When management calls, delayed/once examples, and a drop example are exercised
Then management stays immediate, local delay overrides global, once consumes
before delay, drop closes without a response, and history records responseCode 0

Related spec scenarios: RS.MSC.64, RS.MSC.65, RS.MSC.66, RS.MSC.67, RS.MSC.68, RS.MSC.70, RS.MAPI.86, RS.MAPI.87, RS.MAPI.89, RS.MAPI.90, RS.MAPI.91
*/
func TestServerDelayOverrideOnceDropIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	t.Parallel()

	cmd, errCh, port := clihelper.Cmd(t).SetSchema("../_shared/resources/test.yaml", "").SetDelay(150).Run()
	defer clihelper.StopServer(t, cmd)
	if !clihelper.WaitForServer(t, port, 2*time.Second) {
		t.Fatal("server did not start within timeout")
	}
	baseURL := fmt.Sprintf("http://localhost:%d", port)
	addr := fmt.Sprintf("127.0.0.1:%d", port)

	status, _, elapsed := integrationGetJSON(t, baseURL+"/_mock/requests")
	assert.Equal(t, http.StatusOK, status)
	assert.Less(t, elapsed, 100*time.Millisecond, "management endpoint must ignore global delay")

	status, _, elapsed = integrationGetJSON(t, baseURL+"/users")
	assert.Equal(t, http.StatusOK, status)
	assert.GreaterOrEqual(t, elapsed, 120*time.Millisecond, "mock response uses global delay")

	integrationAddExample(t, baseURL, `{"path":"/conditional","delay":0,"response":{"code":200,"body":{"local":true}}}`)
	status, body, elapsed := integrationGetJSON(t, baseURL+"/conditional")
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, true, body["local"])
	assert.Less(t, elapsed, 100*time.Millisecond, "local zero cancels global delay")

	integrationAddExample(t, baseURL, `{"path":"/structured","once":true,"delay":"80ms","response":{"code":200,"body":{"id":1}}}`)
	integrationAddExample(t, baseURL, `{"path":"/structured","delay":"20ms","response":{"code":200,"body":{"id":2}}}`)
	status, body, elapsed = integrationGetJSON(t, baseURL+"/structured")
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, float64(1), body["id"])
	assert.GreaterOrEqual(t, elapsed, 60*time.Millisecond, "once example delay applies")
	status, body, elapsed = integrationGetJSON(t, baseURL+"/structured")
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, float64(2), body["id"], "second request falls through to fallback")
	assert.GreaterOrEqual(t, elapsed, 10*time.Millisecond)

	integrationAddExample(t, baseURL, `{"path":"/not-in-schema","drop":"reset","response":{"code":200,"body":{"x":1}}}`)
	data, err := integrationRawRequest(t, addr, http.MethodGet, "/not-in-schema", "")
	assert.Empty(t, data)
	require.Error(t, err)

	integrationAddExample(t, baseURL, `{"path":"/once","drop":"close","response":{"code":200,"body":{"x":1}}}`)
	data, err = integrationRawRequest(t, addr, http.MethodGet, "/once", "")
	assert.Empty(t, data)
	require.NoError(t, err, "close drop should end with clean EOF")

	require.Eventually(t, func() bool {
		_, payload, _ := integrationGetJSON(t, baseURL+"/_mock/requests?order=asc")
		items, _ := payload["data"].([]any)
		for _, raw := range items {
			item, _ := raw.(map[string]any)
			if item["url"] == "/not-in-schema?" {
				return item["responseCode"] == float64(0)
			}
		}
		return false
	}, 2*time.Second, 10*time.Millisecond, "dropped integration request must record responseCode 0")

	select {
	case err := <-errCh:
		if err != nil && err.Error() != "signal: terminated" {
			t.Logf("server process exited with error: %v", err)
		}
	default:
	}
}
