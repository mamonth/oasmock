package managapi_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mamonth/oasmock/test/_shared/clihelper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func startDynamicReplyServer(t *testing.T) (int, func()) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	cmd, errCh, port := clihelper.Cmd(t).SetSchema("../../_shared/resources/asyncapi-dynamic-reply.yaml", "").Run()
	cleanup := func() { clihelper.StopServer(t, cmd) }
	if !clihelper.WaitForServer(t, port, 2*time.Second) {
		t.Fatal("server did not start within timeout")
	}
	_ = errCh
	return port, cleanup
}

func postDynamicExample(t *testing.T, port int, body string) *http.Response {
	t.Helper()
	resp, err := http.Post(fmt.Sprintf("http://localhost:%d/_mock/examples", port), "application/json", strings.NewReader(body))
	require.NoError(t, err)
	return resp
}

/*
Scenario: HTTP dynamic reply applies status, headers, and request context
Given a running server with an AsyncAPI HTTP channel
When a dynamic reply with request-context conditions is registered and matched
Then the HTTP response applies status, rendered headers, Content-Type override,
and the rendered body

Related spec scenarios: RS.MAPI.65, RS.MAPI.70, RS.ASP.17, RS.ATM.30
*/
func TestIntegration_DynamicReplyHTTPContextAndHeaders(t *testing.T) {
	t.Parallel()
	port, stop := startDynamicReplyServer(t)
	defer stop()

	body := `{"channel":"/employees","conditions":{"{$request.query.tenant}":"acme","{$request.header.x-tenant}":"acme","{$request.cookie.session}":"s1","{$request.body.kind}":"subscribe","{$message.payload.kind}":"subscribe","{$message.headers.x-tenant}":"acme"},"response":{"code":201,"headers":{"X-Trace":"{$message.payload.kind}","Content-Type":"application/vnd.test+json"},"body":{"kind":"{$message.payload.kind}"}}}`
	resp := postDynamicExample(t, port, body)
	defer resp.Body.Close() //nolint:errcheck
	require.Equal(t, http.StatusOK, resp.StatusCode)

	req, err := http.NewRequest(http.MethodPost, fmt.Sprintf("http://localhost:%d/employees?tenant=acme", port), strings.NewReader(`{"kind":"subscribe"}`))
	require.NoError(t, err)
	req.Header.Set("X-Tenant", "acme")
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "session", Value: "s1"})
	out, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer out.Body.Close() //nolint:errcheck
	assert.Equal(t, http.StatusCreated, out.StatusCode)
	assert.Equal(t, "subscribe", out.Header.Get("X-Trace"))
	assert.Equal(t, "application/vnd.test+json", out.Header.Get("Content-Type"))
	raw, err := io.ReadAll(out.Body)
	require.NoError(t, err)
	var payload map[string]any
	require.NoError(t, json.Unmarshal(raw, &payload))
	assert.Equal(t, "subscribe", payload["kind"])
}

/*
Scenario: Embedded template dynamic reply condition matches end-to-end
Given a running server with an AsyncAPI HTTP channel
When a dynamic reply condition uses embedded templates on both sides and a
matching request arrives
Then registration succeeds and the rendered template sides select the reply

Related spec scenarios: RS.MAPI.83, RS.EXT.50, RS.ATM.31
*/
func TestIntegration_DynamicReplyEmbeddedTemplateConditions(t *testing.T) {
	t.Parallel()
	port, stop := startDynamicReplyServer(t)
	defer stop()

	body := `{"channel":"/employees","conditions":{"pre-{$message.payload.kind}":"pre-{$request.body.type}"},"response":{"code":200,"body":{"kind":"{$message.payload.kind}"}}}`
	resp := postDynamicExample(t, port, body)
	defer resp.Body.Close() //nolint:errcheck
	require.Equal(t, http.StatusOK, resp.StatusCode)

	out, err := http.Post(fmt.Sprintf("http://localhost:%d/employees", port), "application/json", strings.NewReader(`{"kind":"subscribe","type":"subscribe"}`))
	require.NoError(t, err)
	defer out.Body.Close() //nolint:errcheck
	assert.Equal(t, http.StatusOK, out.StatusCode)
	raw, err := io.ReadAll(out.Body)
	require.NoError(t, err)
	var payload map[string]any
	require.NoError(t, json.Unmarshal(raw, &payload))
	assert.Equal(t, "subscribe", payload["kind"])
}

/*
Scenario: Delayed WS replies preserve match order end-to-end
Given a running server with two dynamic WS replies (delayed then immediate)
When the client sends both frames back-to-back
Then the delayed reply is written before the immediate reply

Related spec scenarios: RS.ASP.14, RS.ASP.20
*/
func TestIntegration_DynamicReplyWSOrderedDelayedImmediate(t *testing.T) {
	t.Parallel()
	port, stop := startDynamicReplyServer(t)
	defer stop()

	for _, body := range []string{
		`{"channel":"/alerts","conditions":{"{$message.payload.kind}":"slow"},"delay":180,"response":{"code":200,"body":{"n":1}}}`,
		`{"channel":"/alerts","conditions":{"{$message.payload.kind}":"fast"},"response":{"code":200,"body":{"n":2}}}`,
	} {
		resp := postDynamicExample(t, port, body)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		resp.Body.Close() //nolint:errcheck
	}

	url := fmt.Sprintf("ws://localhost:%d/alerts", port)
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	require.NoError(t, err)
	defer conn.Close() //nolint:errcheck
	// Drain the connect snapshot.
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, _, err = conn.ReadMessage()
	require.NoError(t, err)

	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"kind":"slow"}`)))
	start := time.Now()
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"kind":"fast"}`)))

	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, first, err := conn.ReadMessage()
	require.NoError(t, err)
	firstElapsed := time.Since(start)
	_, second, err := conn.ReadMessage()
	require.NoError(t, err)
	assert.JSONEq(t, `{"n":1}`, string(first))
	assert.JSONEq(t, `{"n":2}`, string(second))
	assert.GreaterOrEqual(t, firstElapsed, 120*time.Millisecond)
}
