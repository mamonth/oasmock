package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mamonth/oasmock/internal/runtime"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

/*
Scenario: Failing add expressions reject management pushed and fired payloads
Given a server whose state lacks the base referenced by an add expression
When a pushed payload or fired-event payload contains that failing add expression
Then the server responds with HTTP 400

Related spec scenarios: RS.EXT.69
*/
func TestAddModifierErrorPolicy_PushAndFire(t *testing.T) {
	t.Parallel()

	srv := newAsyncMgmtServer(t)
	ts := httptest.NewServer(srv.router)
	defer ts.Close() //nolint:errcheck

	tests := []struct {
		name string
		path string
		body string
	}{
		{
			name: "pushed payload",
			path: "/_mock/async/messages",
			body: `{"channel":"/alerts","payload":{"value":"{$state.missing|add:1}"}}`,
		},
		{
			name: "fired event payload",
			path: "/_mock/events",
			body: `{"name":"levelUp","payload":{"value":"{$state.missing|add:1}"}}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, err := http.Post(ts.URL+tt.path, "application/json", strings.NewReader(tt.body))
			require.NoError(t, err)
			defer resp.Body.Close() //nolint:errcheck
			assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
		})
	}
}

/*
Scenario: Embedded failing add expressions remain verbatim
Given a string embedding a failing add expression alongside literal text
When embedded template rendering evaluates the string
Then the failed expression token remains verbatim

Related spec scenarios: RS.EXT.71
*/
func TestAddModifierErrorPolicy_EmbeddedLenient(t *testing.T) {
	t.Parallel()

	srv := newPushServer(t)
	eval := runtime.NewEvaluator()
	eval.AddSource(runtime.SourceState, &runtime.StateSource{Data: map[string]any{}})

	input := "before-{$state.missing|add:1}-after"
	got, err := srv.engine.replaceEmbeddedExpressions(input, eval)
	require.NoError(t, err)
	assert.Equal(t, input, got)
}
