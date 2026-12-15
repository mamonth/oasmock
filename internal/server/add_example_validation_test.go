package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/mamonth/oasmock/internal/loader"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const validateOpenAPISpec = `
openapi: 3.0.3
info:
  title: Validate API
  version: 1.0.0
paths:
  /validate:
    post:
      operationId: validateIt
      responses:
        '200':
          description: OK
          content:
            application/json:
              schema:
                type: object
                required: [kind, count]
                properties:
                  kind:
                    type: string
                  count:
                    type: integer
                  tags:
                    type: array
                    items:
                      type: string
`

func mustOpenAPISpec(t *testing.T, yamlSpec string) *openapi3.T {
	t.Helper()
	ldr := openapi3.NewLoader()
	spec, err := ldr.LoadFromData([]byte(yamlSpec))
	require.NoError(t, err)
	require.NoError(t, spec.Validate(ldr.Context))
	return spec
}

/*
Scenario: Mixing sync and async targeting is rejected
Given a POST with both path and channel
When /_mock/examples is invoked
Then the server responds with HTTP 400

Related spec scenarios: RS.MAPI.27
*/
func TestAddExampleValidation_PathAndChannel(t *testing.T) {
	t.Parallel()

	srv := newPushServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	body := `{"path":"/users","channel":"/alerts","response":{"code":200,"body":{"a":1}}}`
	resp := postExample(t, ts.URL, body)
	defer resp.Body.Close() //nolint:errcheck
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

/*
Scenario: Async-only fields on an OpenAPI target are rejected
Given a POST with path and an async-only timing field (interval) but no AsyncAPI target
When /_mock/examples is invoked
Then the server responds with HTTP 400

Related spec scenarios: RS.MAPI.28
*/
func TestAddExampleValidation_AsyncFieldsOnSyncedPath(t *testing.T) {
	t.Parallel()

	srv := newPushServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	body := `{"path":"/users","interval":100,"response":{"code":200,"body":{"a":1}}}`
	resp := postExample(t, ts.URL, body)
	defer resp.Body.Close() //nolint:errcheck
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

/*
Scenario: Zero and negative async-only timing fields on a sync target are rejected
Given an OpenAPI route and a POST body that includes interval or delay with
zero or negative values
When /_mock/examples is invoked
Then the server responds with HTTP 400 and registers nothing

Related spec scenarios: RS.MAPI.28, RS.MAPI.29
*/
func TestAddExampleValidation_SyncTimingPresenceRejected(t *testing.T) {
	t.Parallel()

	schemas := []loader.SchemaInfo{{Kind: loader.KindOpenAPI, Spec: mustOpenAPISpec(t, validateOpenAPISpec), Prefix: ""}}
	srv, err := New(Config{HistorySize: DefaultHistorySize, EnableControlAPI: true}, schemas)
	require.NoError(t, err)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	bodies := []string{
		`{"path":"/validate","method":"POST","delay":0,"response":{"code":200,"body":{"kind":"ok","count":1}}}`,
		`{"path":"/validate","method":"POST","delay":-1,"response":{"code":200,"body":{"kind":"ok","count":1}}}`,
		`{"path":"/validate","method":"POST","interval":0,"response":{"code":200,"body":{"kind":"ok","count":1}}}`,
		`{"path":"/validate","method":"POST","interval":-5,"response":{"code":200,"body":{"kind":"ok","count":1}}}`,
	}
	for _, body := range bodies {
		resp := postExample(t, ts.URL, body)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "body=%s", body)
		resp.Body.Close() //nolint:errcheck
	}
	assertNoRuntimeExampleRegistered(t, srv, "rejected sync timing fields must not register a runtime example")
	srv.registry.dyMu.RLock()
	defer srv.registry.dyMu.RUnlock()
	assert.Empty(t, srv.registry.dynamicExamples)
}

/*
Scenario: Dual triggers are rejected
Given a POST with interval alongside an event-based match
When /_mock/examples is invoked
Then the server responds with HTTP 400

Related spec scenarios: RS.MAPI.29, RS.EXT.28
*/
func TestAddExampleValidation_DualTriggers(t *testing.T) {
	t.Parallel()

	srv := newPushServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	body := `{"channel":"/alerts","interval":100,"conditions":{"{$event.name}":"x"},"response":{"code":200,"body":{"a":1}}}`
	resp := postExample(t, ts.URL, body)
	defer resp.Body.Close() //nolint:errcheck
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

/*
Scenario: A non-positive interval is rejected
Given a POST with a non-positive interval on an AsyncAPI target
When /_mock/examples is invoked
Then the server responds with HTTP 400

Related spec scenarios: RS.MAPI.29
*/
func TestAddExampleValidation_NonPositiveInterval(t *testing.T) {
	t.Parallel()

	srv := newPushServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	for _, interval := range []string{"0", "-5"} {
		body := `{"channel":"/alerts","interval":` + interval + `,"response":{"code":200,"body":{"a":1}}}`
		resp := postExample(t, ts.URL, body)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
		resp.Body.Close() //nolint:errcheck
	}
}

/*
Scenario: A non-event match on an AsyncAPI target is rejected
Given a POST with an async target and a connection-only match whose values do
not reference the event context
When /_mock/examples is invoked
Then the server responds with HTTP 400 and registers nothing

Related spec scenarios: RS.MAPI.35
*/
func TestAddExampleValidation_NonEventMatchRejected(t *testing.T) {
	t.Parallel()

	srv := newPushServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	body := `{"channel":"/alerts","conditions":{"{$connection.channel}":"/alerts"},"response":{"code":200,"body":{"a":1}}}`
	resp := postExample(t, ts.URL, body)
	defer resp.Body.Close() //nolint:errcheck
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	assertNoRuntimeExampleRegistered(t, srv, "a connection-only match must not register a runtime example")
}

/*
Scenario: A connection match whose value references an event is accepted
Given a POST with an async target and '{$connection.id}': '{$event.connectionId}'
When /_mock/examples is invoked
Then the server accepts the event-driven example with HTTP 200

Related spec scenarios: RS.MAPI.33, RS.EVT.19
*/
func TestAddExampleValidation_ConnectionMatchWithEventValueAccepted(t *testing.T) {
	t.Parallel()

	srv := newPushServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	body := `{"channel":"/alerts","conditions":{"{$connection.id}":"{$event.connectionId}"},"response":{"code":200,"body":{"a":1}}}`
	resp := postExample(t, ts.URL, body)
	defer resp.Body.Close() //nolint:errcheck
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

/*
Scenario: A match with no event or connection references is rejected
Given a POST with an async target and a literal-only match
When /_mock/examples is invoked
Then the server responds with HTTP 400 and registers nothing

Related spec scenarios: RS.MAPI.35
*/
func TestAddExampleValidation_LiteralOnlyMatchRejected(t *testing.T) {
	t.Parallel()

	srv := newPushServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	body := `{"channel":"/alerts","conditions":{"kind":"tick"},"response":{"code":200,"body":{"a":1}}}`
	resp := postExample(t, ts.URL, body)
	defer resp.Body.Close() //nolint:errcheck
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	assertNoRuntimeExampleRegistered(t, srv, "a literal-only match must not register a runtime example")
}

// assertNoRuntimeExampleRegistered proves a rejected request left no live
// async-driven example behind (no broker subscription, no interval job),
// pinning the "registers nothing" part of the validation scenarios.
func assertNoRuntimeExampleRegistered(t *testing.T, srv *Server, msg string) {
	t.Helper()
	srv.runtimeExamples.mu.RLock()
	defer srv.runtimeExamples.mu.RUnlock()
	assert.Empty(t, srv.runtimeExamples.byID, msg)
}

/*
Scenario: An event match alongside a delay is accepted
Given a POST with an async target, an event match and a delay
When /_mock/examples is invoked
Then the server accepts it with HTTP 200

Related spec scenarios: RS.MAPI.24, RS.EXT.23
*/
func TestAddExampleValidation_EventMatchWithDelayAccepted(t *testing.T) {
	t.Parallel()

	srv := newPushServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	body := `{"channel":"/alerts","delay":10,"conditions":{"{$event.name}":"levelUp"},"response":{"code":200,"body":{"a":1}}}`
	resp := postExample(t, ts.URL, body)
	defer resp.Body.Close() //nolint:errcheck
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

/*
Scenario: Existing valid request shapes still pass
Given valid sync and async add-example requests
When /_mock/examples is invoked
Then they are accepted with HTTP 200

Related spec scenarios: RS.MAPI.19, RS.MAPI.20
*/
func TestAddExampleValidation_ValidShapesPass(t *testing.T) {
	t.Parallel()

	srv := newPushServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	tests := []string{
		`{"channel":"/alerts","response":{"code":200,"body":{"a":1}}}`,
		`{"channel":"/alerts","conditions":{"{$event.name}":"levelUp"},"response":{"code":200,"body":{"a":1}}}`,
		`{"channel":"/alerts","interval":200,"response":{"code":200,"body":{"a":1}}}`,
		`{"channel":"/alerts","delay":10,"response":{"code":200,"body":{"a":1}}}`,
	}
	for _, body := range tests {
		resp := postExample(t, ts.URL, body)
		assert.Equal(t, http.StatusOK, resp.StatusCode, "body=%s", body)
		var payload map[string]any
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&payload))
		resp.Body.Close() //nolint:errcheck
		require.NotEmpty(t, payload["id"])
	}
}

/*
Scenario: Validation failures return a valid JSON error envelope
Given a POST /_mock/examples body rejected by schema validation or handler rules
When the server responds with HTTP 400
Then the body parses as JSON with an "error" key and a JSON content type

Related spec scenarios: RS.MAPI.19, RS.MAPI.27
*/
func TestAddExampleValidation_ErrorEnvelopeIsValidJSON(t *testing.T) {
	t.Parallel()

	srv := newPushServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	invalidBodies := []string{
		`{"path":"/users","channel":"/alerts","response":{"code":200,"body":{"a":1}}}`,                                   // oneOf violation
		`{"channel":"/alerts","interval":100,"conditions":{"{$event.name}":"x"},"response":{"code":200,"body":{"a":1}}}`, // dual trigger
		`{"path":"/does-not-exist","response":{"code":200}}`,                                                             // no matching route
		`not-json`, // malformed body
	}
	for _, body := range invalidBodies {
		resp := postExample(t, ts.URL, body)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "body=%s", body)

		assert.Equal(t, "application/json", resp.Header.Get("Content-Type"), "body=%s", body)
		var envelope map[string]any
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&envelope), "invalid JSON error envelope for body=%s", body)
		resp.Body.Close() //nolint:errcheck
		require.NotEmpty(t, envelope["error"])
	}
}

/*
Scenario: Response body validation honors the validate flag
Given an OpenAPI route whose response schema constrains the body
When an add-example body violates the schema and validate is unset (default true)
Then the server responds with HTTP 400
When the same body is posted with validate: false
Then the server accepts it

Related spec scenarios: RS.MAPI.5, RS.MAPI.34
*/
func TestAddExampleValidation_ValidateFlag(t *testing.T) {
	t.Parallel()

	schemas := []loader.SchemaInfo{{Kind: loader.KindOpenAPI, Spec: mustOpenAPISpec(t, validateOpenAPISpec), Prefix: ""}}
	srv, err := New(Config{HistorySize: DefaultHistorySize, EnableControlAPI: true}, schemas)
	require.NoError(t, err)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	// The /validate route's response schema requires body.kind to be a string
	// and body.count to be an integer; body.tags to be an array of strings.
	mismatched := `{"path":"/validate","method":"POST","response":{"code":200,"body":{"kind":42,"count":"oops"}}}`

	resp := postExample(t, ts.URL, mismatched)
	defer resp.Body.Close() //nolint:errcheck
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "validate defaults to true")

	// Explicit opt-out.
	resp2 := postExample(t, ts.URL, `{"path":"/validate","method":"POST","validate":false,"response":{"code":200,"body":{"kind":42,"count":"oops"}}}`)
	defer resp2.Body.Close() //nolint:errcheck
	assert.Equal(t, http.StatusOK, resp2.StatusCode, "validate:false must skip schema validation")

	// A conforming body passes with validation on.
	resp3 := postExample(t, ts.URL, `{"path":"/validate","method":"POST","response":{"code":200,"body":{"kind":"ok","count":1,"tags":["a"]}}}`)
	defer resp3.Body.Close() //nolint:errcheck
	assert.Equal(t, http.StatusOK, resp3.StatusCode, "a conforming body must pass validation")
}

/*
Scenario: The removed match field is rejected
Given a POST /_mock/examples body carrying the removed async-only match field
When the server processes it
Then it responds with HTTP 400 and registers nothing (RS.MAPI.37)

Related spec scenarios: RS.MAPI.37
*/
func TestAddExampleValidation_RemovedMatchFieldRejected(t *testing.T) {
	t.Parallel()

	srv := newPushServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	bodies := []string{
		`{"path":"/users","match":{"{$event.name}":"orderCreated"},"response":{"code":200,"body":{"a":1}}}`,
		`{"channel":"/alerts","match":{"{$event.name}":"levelUp"},"response":{"code":200,"body":{"a":1}}}`,
	}
	for _, body := range bodies {
		resp := postExample(t, ts.URL, body)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "body=%s", body)
		resp.Body.Close() //nolint:errcheck
	}
	assertNoRuntimeExampleRegistered(t, srv, "a removed match field must not register a runtime example")
}

/*
Scenario: The sync/async target discriminator is strict
Given the POST /_mock/examples oneOf fence
When a body mixes a sync target field (path) with an async target field
Then the request is rejected with HTTP 400 -- the fence only accepts the two
declared target kinds, and mixing them is invalid (RS.MAPI.27)

Related spec scenarios: RS.MAPI.27
*/
func TestAddExampleValidation_DiscriminatorFence(t *testing.T) {
	t.Parallel()

	schemas := []loader.SchemaInfo{{Kind: loader.KindOpenAPI, Spec: mustOpenAPISpec(t, validateOpenAPISpec), Prefix: ""}}
	srv, err := New(Config{HistorySize: DefaultHistorySize, EnableControlAPI: true}, schemas)
	require.NoError(t, err)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	// A sync (path) target carrying any async-only field violates the sync
	// branch's `not` and the async branch's `not.path`, so the oneOf yields no
	// matching branch and the request is rejected.
	invalidBodies := []string{
		`{"path":"/validate","protocol":"http","response":{"code":200}}`,
		`{"path":"/validate","channel":"/alerts","response":{"code":200}}`,
		`{"path":"/validate","interval":100,"response":{"code":200}}`,
	}
	for _, body := range invalidBodies {
		resp := postExample(t, ts.URL, body)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "body=%s", body)
		resp.Body.Close() //nolint:errcheck
	}
}
