package extensions_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/mamonth/oasmock/test/_shared/clihelper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

/*
Scenario: Resolving form-urlencoded body expressions
Given a running server with a form-urlencoded operation
And a dynamic example using {$request.body.newClientOrderId} and {$request.body.quantity}
When a form-urlencoded request arrives
Then the response contains the submitted values, with quantity typed by the schema

Related spec scenarios: RS.MSC.54, RS.MSC.58, RS.MSC.60
*/
func TestFormURLEncodedBodyExpression(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	t.Parallel()

	cmd, _, port := clihelper.Cmd(t).SetSchema("../_shared/resources/form-body.yaml", "").SetVerbose(true).Run()
	defer clihelper.StopServer(t, cmd)

	if !clihelper.WaitForServer(t, port, 2*time.Second) {
		t.Fatal("server did not start within timeout")
	}

	exampleJSON := `{
		"path": "/v3/order",
		"method": "POST",
		"validate": false,
		"response": {
			"code": 200,
			"body": {
				"newClientOrderId": "{$request.body.newClientOrderId}",
				"quantity": "{$request.body.quantity}",
				"side": "{$request.body.side}"
			}
		}
	}`
	resp, err := http.Post(fmt.Sprintf("http://localhost:%d/_mock/examples", port), "application/json", strings.NewReader(exampleJSON))
	require.NoError(t, err, "failed to POST dynamic example")
	defer resp.Body.Close() //nolint:errcheck
	require.Equal(t, http.StatusOK, resp.StatusCode, "expected example registration to succeed")

	form := url.Values{}
	form.Set("newClientOrderId", "abc")
	form.Set("quantity", "1.5")
	form.Set("side", "SELL")

	orderResp, err := http.Post(
		fmt.Sprintf("http://localhost:%d/v3/order", port),
		"application/x-www-form-urlencoded",
		strings.NewReader(form.Encode()),
	)
	require.NoError(t, err, "failed to POST form request")
	defer orderResp.Body.Close() //nolint:errcheck
	require.Equal(t, http.StatusOK, orderResp.StatusCode, "expected mock response")

	var orderBody map[string]any
	require.NoError(t, json.NewDecoder(orderResp.Body).Decode(&orderBody), "failed to decode mock response")
	assert.Equal(t, "abc", orderBody["newClientOrderId"])
	assert.Equal(t, float64(1.5), orderBody["quantity"])
	assert.Equal(t, "SELL", orderBody["side"])
}

/*
Scenario: Exposing parsed form body in request history
Given a running server that processed a form-urlencoded request
When GET /_mock/requests is called
Then the record's body contains the parsed fields and rawBody contains the original text

Related spec scenarios: RS.MAPI.40
*/
func TestFormURLEncodedHistory(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	t.Parallel()

	cmd, _, port := clihelper.Cmd(t).SetSchema("../_shared/resources/form-body.yaml", "").SetVerbose(true).Run()
	defer clihelper.StopServer(t, cmd)

	if !clihelper.WaitForServer(t, port, 2*time.Second) {
		t.Fatal("server did not start within timeout")
	}

	form := url.Values{}
	form.Set("newClientOrderId", "abc")
	form.Set("quantity", "1.5")
	form.Set("side", "SELL")

	orderResp, err := http.Post(
		fmt.Sprintf("http://localhost:%d/v3/order", port),
		"application/x-www-form-urlencoded",
		strings.NewReader(form.Encode()),
	)
	require.NoError(t, err, "failed to POST form request")
	orderResp.Body.Close() //nolint:errcheck

	historyResp, err := http.Get(fmt.Sprintf("http://localhost:%d/_mock/requests?path=%s", port, url.QueryEscape("/v3/order")))
	require.NoError(t, err, "failed to GET request history")
	defer historyResp.Body.Close() //nolint:errcheck
	require.Equal(t, http.StatusOK, historyResp.StatusCode)

	historyBytes, err := io.ReadAll(historyResp.Body)
	require.NoError(t, err)

	var payload struct {
		Data []map[string]any `json:"data"`
	}
	require.NoError(t, json.Unmarshal(historyBytes, &payload), "failed to decode history response")
	require.NotEmpty(t, payload.Data, "expected a recorded request")

	record := payload.Data[0]
	body, ok := record["body"].(map[string]any)
	require.True(t, ok, "history body should be a parsed map")
	assert.Equal(t, "abc", body["newClientOrderId"])
	assert.Equal(t, float64(1.5), body["quantity"])
	assert.Equal(t, "SELL", body["side"])
	assert.Equal(t, form.Encode(), record["rawBody"])
}
