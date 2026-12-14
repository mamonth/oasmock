package servercore_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mamonth/oasmock/test/_shared/clihelper"
)

const historyOpenAPIDoc = `openapi: 3.0.3
info:
  title: History API
  version: 1.0.0
paths:
  /accounts/{accountId}/orders:
    put:
      parameters:
        - name: accountId
          in: path
          required: true
          schema:
            type: string
      responses:
        '200':
          description: OK
          content:
            application/json:
              examples:
                default:
                  value:
                    ok: true
    delete:
      parameters:
        - name: accountId
          in: path
          required: true
          schema:
            type: string
      responses:
        '200':
          description: OK
          content:
            application/json:
              examples:
                default:
                  value:
                    ok: true
  /echo:
    post:
      responses:
        '200':
          description: OK
          content:
            application/json:
              examples:
                default:
                  value:
                    ok: true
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
                    - id: 1
`

const historyAsyncAPIDoc = `asyncapi: 3.0.0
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
          - name: snap
            payload:
              level: info
              msg: hello-ws
operations:
  receiveAlerts:
    action: receive
    channel:
      $ref: '#/channels/alerts'
`

// historyItem mirrors the GET /_mock/requests item fields used by the tests.
type historyItem struct {
	Seq          uint64 `json:"seq"`
	Ts           int64  `json:"ts"`
	URL          string `json:"url"`
	Method       string `json:"method"`
	Protocol     string `json:"protocol"`
	Direction    string `json:"direction"`
	ResolvedPath string `json:"resolvedPath"`
	ResponseCode int    `json:"responseCode"`
}

// startHistoryServer starts a CLI server with the history OpenAPI and ws
// AsyncAPI fixtures.
func startHistoryServer(t *testing.T) int {
	t.Helper()
	dir := t.TempDir()
	openapiPath := filepath.Join(dir, "history-openapi.yaml")
	require.NoError(t, os.WriteFile(openapiPath, []byte(historyOpenAPIDoc), 0o644))
	asyncPath := filepath.Join(dir, "history-asyncapi.yaml")
	require.NoError(t, os.WriteFile(asyncPath, []byte(historyAsyncAPIDoc), 0o644))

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

// doHistoryRequest performs an HTTP request and drains the body.
func doHistoryRequest(t *testing.T, method, url, contentType, body string) {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, url, reader)
	require.NoError(t, err)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck
	_, _ = io.Copy(io.Discard, resp.Body)
	require.Less(t, resp.StatusCode, 400, "request %s %s failed: %d", method, url, resp.StatusCode)
}

// getHistory fetches and decodes GET /_mock/requests for the given filters.
func getHistory(t *testing.T, port int, values url.Values) []historyItem {
	t.Helper()
	endpoint := fmt.Sprintf("http://localhost:%d/_mock/requests", port)
	if encoded := values.Encode(); encoded != "" {
		endpoint += "?" + encoded
	}
	resp, err := http.Get(endpoint)
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var payload struct {
		Data []historyItem `json:"data"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&payload))
	return payload.Data
}

// historySeq returns the sequence numbers of the items.
func historySeq(items []historyItem) []uint64 {
	out := make([]uint64, len(items))
	for i, item := range items {
		out[i] = item.Seq
	}
	return out
}

// itemPath strips any query string from a recorded item URL.
func itemPath(rawURL string) string {
	if idx := strings.Index(rawURL, "?"); idx != -1 {
		return rawURL[:idx]
	}
	return rawURL
}

/*
Scenario: Glob selection of parameterized routes with cursor paging
Given a server with PUT and DELETE routes on /accounts/{accountId}/orders
When history is queried with path_glob and order=asc&from_seq paging
Then both methods are selected and pages neither lose nor duplicate records

Related spec scenarios: RS.MAPI.53, RS.MAPI.54, RS.MAPI.55, RS.MAPI.48
*/
func TestHistoryGlobCursorPaging(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	t.Parallel()

	port := startHistoryServer(t)
	base := fmt.Sprintf("http://localhost:%d", port)
	doHistoryRequest(t, http.MethodPut, base+"/accounts/alpha/orders", "application/json", `{}`)
	doHistoryRequest(t, http.MethodDelete, base+"/accounts/alpha/orders", "", "")
	doHistoryRequest(t, http.MethodPut, base+"/accounts/beta/orders", "application/json", `{}`)
	doHistoryRequest(t, http.MethodDelete, base+"/accounts/beta/orders", "", "")

	all := getHistory(t, port, url.Values{
		"path_glob": {"/accounts/*/orders"},
		"order":     {"asc"},
	})
	require.Len(t, all, 4, "glob should select both accounts and both methods")
	methods := map[string]bool{}
	for _, item := range all {
		methods[item.Method] = true
		assert.Empty(t, item.ResolvedPath, "sync records omit resolvedPath equal to the route path")
		assert.Contains(t, []string{"/accounts/alpha/orders", "/accounts/beta/orders"}, itemPath(item.URL))
	}
	assert.True(t, methods[http.MethodPut], "PUT route must be selected")
	assert.True(t, methods[http.MethodDelete], "DELETE route must be selected")

	firstPage := getHistory(t, port, url.Values{
		"path_glob": {"/accounts/*/orders"},
		"order":     {"asc"},
		"limit":     {"2"},
	})
	require.Len(t, firstPage, 2)

	secondPage := getHistory(t, port, url.Values{
		"path_glob": {"/accounts/*/orders"},
		"order":     {"asc"},
		"limit":     {"2"},
		"from_seq":  {fmt.Sprintf("%d", firstPage[len(firstPage)-1].Seq)},
	})
	require.Len(t, secondPage, 2)

	combined := append(historySeq(firstPage), historySeq(secondPage)...)
	assert.Equal(t, historySeq(all), combined, "from_seq paging must not lose or duplicate records")
}

/*
Scenario: Filtering form-urlencoded request bodies
Given a form POST to /echo with newClientOrderId=abc
When history is filtered by body.newClientOrderId=abc
Then only the matching form request is returned

Related spec scenarios: RS.MAPI.47, RS.MAPI.52
*/
func TestHistoryFormBodyFilter(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	t.Parallel()

	port := startHistoryServer(t)
	base := fmt.Sprintf("http://localhost:%d", port)
	doHistoryRequest(t, http.MethodPost, base+"/echo", "application/x-www-form-urlencoded", "newClientOrderId=abc&symbol=BTC")
	doHistoryRequest(t, http.MethodPost, base+"/echo", "application/x-www-form-urlencoded", "newClientOrderId=xyz&symbol=ETH")

	matching := getHistory(t, port, url.Values{"body.newClientOrderId": {"abc"}})
	require.Len(t, matching, 1)
	assert.Equal(t, "/echo", itemPath(matching[0].URL))
	assert.Empty(t, matching[0].ResolvedPath, "sync records omit resolvedPath equal to the route path")
	assert.Equal(t, http.MethodPost, matching[0].Method)
}

/*
Scenario: Default descending page returns the ten newest requests
Given more than ten requests to the same route
When history is requested with order=desc&limit=10
Then the ten newest records are returned newest first

Related spec scenarios: RS.MAPI.7, RS.MAPI.53
*/
func TestHistoryDescendingNewestPage(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	t.Parallel()

	port := startHistoryServer(t)
	base := fmt.Sprintf("http://localhost:%d", port)
	for range 12 {
		doHistoryRequest(t, http.MethodGet, base+"/users", "", "")
	}

	all := getHistory(t, port, url.Values{"path": {"/users"}, "order": {"asc"}, "limit": {"1000"}})
	require.Len(t, all, 12)

	page := getHistory(t, port, url.Values{"path": {"/users"}, "order": {"desc"}, "limit": {"10"}})
	require.Len(t, page, 10)

	want := make([]uint64, 0, 10)
	for i := len(all) - 1; i >= len(all)-10; i-- {
		want = append(want, all[i].Seq)
	}
	assert.Equal(t, want, historySeq(page), "desc page must be the ten newest in descending order")
}

/*
Scenario: Filtering history by the WebSocket protocol
Given a ws consumer connection that triggers an AsyncAPI exchange
When history is filtered by protocol=ws
Then the async ws exchange is returned with direction=in

Related spec scenarios: RS.ATM.19, RS.MAPI.44
*/
func TestHistoryProtocolWSIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	t.Parallel()

	port := startHistoryServer(t)
	conn, _, err := websocket.DefaultDialer.Dial(fmt.Sprintf("ws://localhost:%d/alerts", port), nil)
	require.NoError(t, err)
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, _, err = conn.ReadMessage()
	require.NoError(t, err)
	require.NoError(t, conn.Close())

	items := getHistory(t, port, url.Values{"protocol": {"ws"}})
	require.NotEmpty(t, items, "ws exchange should be recorded")
	for _, item := range items {
		assert.Equal(t, "ws", item.Protocol)
		assert.Equal(t, "in", item.Direction)
		assert.Equal(t, "/alerts", itemPath(item.URL))
		assert.Empty(t, item.ResolvedPath, "resolvedPath equal to the route path is omitted")
	}
}

/*
Scenario: Management calls are absent from request history
Given a running server with the control API enabled
When management endpoints are called
Then they do not appear in history

Related spec scenarios: RS.MAPI.50
*/
func TestHistoryExcludesManagementTraffic(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	t.Parallel()

	port := startHistoryServer(t)
	base := fmt.Sprintf("http://localhost:%d", port)
	doHistoryRequest(t, http.MethodGet, base+"/users", "", "")

	before := getHistory(t, port, url.Values{"path": {"/users"}})
	doHistoryRequest(t, http.MethodGet, base+"/_mock/requests", "", "")
	after := getHistory(t, port, url.Values{"path": {"/users"}})
	assert.Equal(t, historySeq(before), historySeq(after), "management call must not add history")

	management := getHistory(t, port, url.Values{"path_prefix": {"/_mock"}})
	assert.Empty(t, management, "management traffic must not be recorded")
}
