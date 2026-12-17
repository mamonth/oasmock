package server

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newStateAPIServer builds a server with the control API enabled and the given
// state-store expectations wired through its real router.
func newStateAPIServer(t *testing.T) (*Server, *MockStateStore) {
	t.Helper()
	server, _, store, _ := newMockedServerWithGeneratedMocks(t, Config{EnableControlAPI: true})
	return server, store
}

// doStateRequest drives a request through the server router.
func doStateRequest(server *Server, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	server.router.ServeHTTP(rec, req)
	return rec
}

/*
Scenario: Listing and reading state namespaces
Given a state store with namespace data
When GET requests address the collection and a namespace
Then each returns the documented data envelope, and an absent namespace yields an empty object

Related spec scenarios: RS.MAPI.56, RS.MAPI.57
*/
func TestStateAPIRead(t *testing.T) {
	t.Parallel()

	t.Run("list all", func(t *testing.T) {
		t.Parallel()
		server, store := newStateAPIServer(t)
		store.EXPECT().GetAll().Return(map[string]map[string]any{
			"":    {"orders": map[string]any{"account-1": "v"}},
			"/v1": {"counter": 1.0},
		})

		rec := doStateRequest(server, http.MethodGet, "/_mock/state", "")
		require.Equal(t, http.StatusOK, rec.Code)
		var body struct {
			Data map[string]map[string]any `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		assert.Contains(t, body.Data, "", "empty prefix serialized under the empty key")
		assert.Equal(t, 1.0, body.Data["/v1"]["counter"])
	})

	t.Run("empty store has no namespaces", func(t *testing.T) {
		t.Parallel()
		server, store := newStateAPIServer(t)
		store.EXPECT().GetAll().Return(map[string]map[string]any{})

		rec := doStateRequest(server, http.MethodGet, "/_mock/state", "")
		require.Equal(t, http.StatusOK, rec.Code)
		var body struct {
			Data map[string]map[string]any `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		assert.Empty(t, body.Data, "an absent namespace is not invented; no \"\" key on an empty store")
	})

	t.Run("read namespace", func(t *testing.T) {
		t.Parallel()
		server, store := newStateAPIServer(t)
		store.EXPECT().GetNamespace("v1").Return(map[string]any{"a": 1.0})

		rec := doStateRequest(server, http.MethodGet, "/_mock/state/v1", "")
		require.Equal(t, http.StatusOK, rec.Code)
		var body struct {
			Data map[string]any `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		assert.Equal(t, 1.0, body.Data["a"])
	})

	t.Run("empty namespace yields empty object", func(t *testing.T) {
		t.Parallel()
		server, store := newStateAPIServer(t)
		store.EXPECT().GetNamespace("").Return(nil)

		rec := doStateRequest(server, http.MethodGet, "/_mock/state/", "")
		require.Equal(t, http.StatusOK, rec.Code)
		var body struct {
			Data map[string]any `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		assert.Empty(t, body.Data)
	})
}

/*
Scenario: Writing state values with a values map
Given a POST body with a values map holding a path-aware key
When the request addresses a namespace
Then the decoded value is stored at the key and success is returned

Related spec scenarios: RS.MAPI.58
*/
func TestStateAPIWrite(t *testing.T) {
	t.Parallel()

	server, store := newStateAPIServer(t)
	store.EXPECT().GetNamespace("").Return(nil).AnyTimes()
	var stored any
	store.EXPECT().Set("", "orders.account-1", gomock.Any()).Do(
		func(_ string, _ string, value any) { stored = value })

	rec := doStateRequest(server, http.MethodPost, "/_mock/state/",
		`{"values":{"orders.account-1":[{"id":1}]}}`)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, []any{map[string]any{"id": 1.0}}, stored, "value decoded and stored")
	assert.JSONEq(t, `{"success":true}`, rec.Body.String())
}

/*
Scenario: Writing the empty namespace with or without a trailing slash
Given POST requests with a values body
When they address /_mock/state and /_mock/state/
Then both use the empty namespace and store the values

Related spec scenarios: RS.MAPI.93
*/
func TestStateAPIWriteEmptyNamespaceAlias(t *testing.T) {
	t.Parallel()

	for _, path := range []string{"/_mock/state", "/_mock/state/"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			server, store := newStateAPIServer(t)
			store.EXPECT().GetNamespace("").Return(nil)
			store.EXPECT().Set("", "k", 1.0)

			rec := doStateRequest(server, http.MethodPost, path, `{"values":{"k":1}}`)
			require.Equal(t, http.StatusOK, rec.Code)
			assert.JSONEq(t, `{"success":true}`, rec.Body.String())
		})
	}
}

/*
Scenario: Applying state write operators and null semantics
Given a values map carrying plain values, operator objects, and nulls
When the write is applied
Then operators follow x-mock-set-state semantics and precedence, plain null deletes, and explicit value null stores null

Related spec scenarios: RS.MAPI.94, RS.MAPI.95, RS.MAPI.96, RS.MAPI.97, RS.MAPI.98
*/
func TestStateAPIWriteOperations(t *testing.T) {
	t.Parallel()

	t.Run("plain values and explicit value wrappers", func(t *testing.T) {
		t.Parallel()
		server, store := newStateAPIServer(t)
		store.EXPECT().GetNamespace("").Return(nil)
		store.EXPECT().Set("", "depth.lastUpdateId", 1000.0)
		var gotSnapshot any
		store.EXPECT().Set("", "depth.TONUSDT", gomock.Any()).Do(
			func(_ string, _ string, value any) { gotSnapshot = value })

		rec := doStateRequest(server, http.MethodPost, "/_mock/state/",
			`{"values":{"depth.lastUpdateId":1000,"depth.TONUSDT":{"value":{"lastUpdateId":1000,"bids":[]}}}}`)
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, map[string]any{"lastUpdateId": 1000.0, "bids": []any{}}, gotSnapshot)
	})

	t.Run("increment operator", func(t *testing.T) {
		t.Parallel()
		server, store := newStateAPIServer(t)
		store.EXPECT().GetNamespace("").Return(nil)
		store.EXPECT().Increment("", "depth.counter", 1.0).Return(42.0, nil)

		rec := doStateRequest(server, http.MethodPost, "/_mock/state/",
			`{"values":{"depth.counter":{"increment":1}}}`)
		require.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("append and merge operators", func(t *testing.T) {
		t.Parallel()
		server, store := newStateAPIServer(t)
		store.EXPECT().GetNamespace("").Return(nil)
		var appended any
		store.EXPECT().Mutate("", "orders", gomock.Any()).DoAndReturn(
			func(_ string, _ string, fn func(any, bool) (any, error)) (any, error) {
				appended, _ = fn([]any{1.0}, true)
				return appended, nil
			})
		var merged any
		store.EXPECT().Mutate("", "order", gomock.Any()).DoAndReturn(
			func(_ string, _ string, fn func(any, bool) (any, error)) (any, error) {
				merged, _ = fn(map[string]any{"a": 1.0}, true)
				return merged, nil
			})

		rec := doStateRequest(server, http.MethodPost, "/_mock/state/",
			`{"values":{"orders":{"append":[2]},"order":{"merge":{"b":2}}}}`)
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, []any{1.0, 2.0}, appended)
		assert.Equal(t, map[string]any{"a": 1.0, "b": 2.0}, merged)
	})

	t.Run("plain null deletes while explicit value null stores null", func(t *testing.T) {
		t.Parallel()
		server, store := newStateAPIServer(t)
		store.EXPECT().GetNamespace("").Return(nil)
		store.EXPECT().Delete("", "gone")
		var explicit any = "unset"
		store.EXPECT().Set("", "explicit", gomock.Any()).Do(
			func(_ string, _ string, value any) { explicit = value })

		rec := doStateRequest(server, http.MethodPost, "/_mock/state/",
			`{"values":{"gone":null,"explicit":{"value":null}}}`)
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Nil(t, explicit, "explicit value:null stores JSON null")
	})

	t.Run("multiple operators follow fixed precedence and warn", func(t *testing.T) {
		prev := slog.Default()
		buf := &lockedBuffer{}
		slog.SetDefault(slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
		t.Cleanup(func() { slog.SetDefault(prev) })

		server, store := newStateAPIServer(t)
		store.EXPECT().GetNamespace("").Return(nil)
		store.EXPECT().Increment("", "counter", 1.0).Return(1.0, nil)

		rec := doStateRequest(server, http.MethodPost, "/_mock/state/",
			`{"values":{"counter":{"merge":{"a":1},"increment":1}}}`)
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Contains(t, buf.String(), "Multiple management state operators present",
			"conflicting operators must log a warning")
	})
}

/*
Scenario: Evaluating state write templates against a pre-apply snapshot
Given a namespace state snapshot and environment variables
When keys, values, and operator payloads contain runtime expressions
Then dynamic keys stay single segments, templates resolve, the pre-apply snapshot is used, and embedded failures stay lenient

Related spec scenarios: RS.MAPI.99, RS.MAPI.100, RS.MAPI.101, RS.MAPI.102
*/
func TestStateAPIWriteTemplates(t *testing.T) {
	// Not parallel across the package: some subtests use t.Setenv.
	t.Run("dynamic key resolution escapes a dot", func(t *testing.T) {
		t.Parallel()
		server, store := newStateAPIServer(t)
		store.EXPECT().GetNamespace("").Return(map[string]any{"symbol": "TON.USDT"})
		store.EXPECT().Set("", `depth.TON\.USDT`, 1.0)

		rec := doStateRequest(server, http.MethodPost, "/_mock/state/",
			`{"values":{"depth.{$state.symbol}":1}}`)
		require.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("templates resolve from state and env in values and operator payloads", func(t *testing.T) {
		t.Setenv("OASMOCK_STEP", "2")
		server, store := newStateAPIServer(t)
		store.EXPECT().GetNamespace("").Return(map[string]any{
			"depth": map[string]any{"TONUSDT": map[string]any{"lastUpdateId": 1000.0}},
		})
		store.EXPECT().Set("", "depth.lastUpdateId", 1000.0)
		store.EXPECT().Increment("", "depth.counter", 2.0).Return(2.0, nil)

		rec := doStateRequest(server, http.MethodPost, "/_mock/state/",
			`{"values":{"depth.lastUpdateId":"{$state.depth.TONUSDT.lastUpdateId}","depth.counter":{"increment":"{$env.OASMOCK_STEP}"}}}`)
		require.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("templates resolve against the pre-apply snapshot", func(t *testing.T) {
		t.Parallel()
		server, store := newStateAPIServer(t)
		store.EXPECT().GetNamespace("").Return(map[string]any{"counter": 1.0})
		store.EXPECT().Set("", "counter", 2.0)
		store.EXPECT().Set("", "copy", 1.0)

		rec := doStateRequest(server, http.MethodPost, "/_mock/state/",
			`{"values":{"counter":2,"copy":"{$state.counter}"}}`)
		require.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("embedded failures remain verbatim while valid expressions resolve", func(t *testing.T) {
		t.Parallel()
		server, store := newStateAPIServer(t)
		store.EXPECT().GetNamespace("").Return(map[string]any{"counter": 7.0})
		store.EXPECT().Set("", "mixed", "ok-7-bad-{$state.missing|add:1}")

		rec := doStateRequest(server, http.MethodPost, "/_mock/state/",
			`{"values":{"mixed":"ok-{$state.counter}-bad-{$state.missing|add:1}"}}`)
		require.Equal(t, http.StatusOK, rec.Code)
	})
}

/*
Scenario: Rejecting invalid and oversized state writes
Given a state write body with malformed JSON, missing/empty values, blank keys, bad templates, or malformed operators
When the request is sent
Then it is rejected with 400 or 413 and the store is not mutated

Related spec scenarios: RS.MAPI.61, RS.MAPI.62, RS.MAPI.103, RS.MAPI.104
*/
func TestStateAPIWriteValidation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		body           string
		contentLength  int64
		expectSnapshot bool
		snapshot       map[string]any
		wantStatus     int
	}{
		{name: "malformed JSON", body: "{not json", wantStatus: http.StatusBadRequest},
		{name: "legacy single-key body", body: `{"key":"k","value":1}`, wantStatus: http.StatusBadRequest},
		{name: "missing values", body: `{}`, wantStatus: http.StatusBadRequest},
		{name: "null values", body: `{"values":null}`, wantStatus: http.StatusBadRequest},
		{name: "empty values", body: `{"values":{}}`, wantStatus: http.StatusBadRequest},
		{name: "blank key", body: `{"values":{"  ":1}}`, wantStatus: http.StatusBadRequest},
		{name: "oversized body", body: `{}`, contentLength: maxRequestBodySize + 1, wantStatus: http.StatusRequestEntityTooLarge},
		{
			name: "dynamic key resolution failure", body: `{"values":{"depth.{$state.missing}":1}}`,
			expectSnapshot: true, snapshot: nil, wantStatus: http.StatusBadRequest,
		},
		{
			name: "whole expression failure", body: `{"values":{"k":"{$state.missing|add:1}"}}`,
			expectSnapshot: true, snapshot: nil, wantStatus: http.StatusBadRequest,
		},
		{
			name: "malformed append payload", body: `{"values":{"orders":{"append":"not-array"}}}`,
			expectSnapshot: true, snapshot: nil, wantStatus: http.StatusBadRequest,
		},
		{
			name: "malformed merge payload", body: `{"values":{"order":{"merge":5}}}`,
			expectSnapshot: true, snapshot: nil, wantStatus: http.StatusBadRequest,
		},
		{
			name: "non-numeric increment payload", body: `{"values":{"counter":{"increment":"abc"}}}`,
			expectSnapshot: true, snapshot: nil, wantStatus: http.StatusBadRequest,
		},
		{
			name: "non-finite increment payload", body: `{"values":{"counter":{"increment":"NaN"}}}`,
			expectSnapshot: true, snapshot: nil, wantStatus: http.StatusBadRequest,
		},
		{
			name:           "valid entry alongside malformed operator performs no mutation",
			body:           `{"values":{"good":1,"bad":{"append":"x"}}}`,
			expectSnapshot: true, snapshot: nil, wantStatus: http.StatusBadRequest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			server, store := newStateAPIServer(t) // no Set/Increment/Mutate/Delete expectation: must not mutate
			if tt.expectSnapshot {
				store.EXPECT().GetNamespace("").Return(tt.snapshot)
			}

			req := httptest.NewRequest(http.MethodPost, "/_mock/state/", strings.NewReader(tt.body))
			req.Header.Set("Content-Type", "application/json")
			if tt.contentLength != 0 {
				req.ContentLength = tt.contentLength
			}
			rec := httptest.NewRecorder()
			server.router.ServeHTTP(rec, req)

			assert.Equal(t, tt.wantStatus, rec.Code)
		})
	}

	// Validation error selection is stable despite Go map iteration order.
	t.Run("first invalid key is reported deterministically", func(t *testing.T) {
		body := `{"values":{"zzz":"{$state.missing|add:1}","aaa":"{$state.missing|add:1}"}}`
		for i := 0; i < 20; i++ {
			server, store := newStateAPIServer(t)
			store.EXPECT().GetNamespace("").Return(nil)
			rec := doStateRequest(server, http.MethodPost, "/_mock/state/", body)
			require.Equal(t, http.StatusBadRequest, rec.Code)
			assert.Contains(t, rec.Body.String(), "aaa")
			assert.NotContains(t, rec.Body.String(), "zzz")
		}
	})
}

/*
Scenario: Rejected state writes do not emit ambiguity warnings
Given a state write containing an ambiguous operator map and an invalid entry
When the request is rejected with HTTP 400
Then no multi-operator warning is logged and state is not mutated

Related spec scenarios: RS.MAPI.98, RS.MAPI.103
*/
func TestStateAPIWriteValidationSuppressesAmbiguityWarning(t *testing.T) {
	prev := slog.Default()
	buf := &lockedBuffer{}
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	server, store := newStateAPIServer(t)
	store.EXPECT().GetNamespace("").Return(nil)

	rec := doStateRequest(server, http.MethodPost, "/_mock/state/",
		`{"values":{"counter":{"merge":{"a":1},"increment":1},"zzz":{"append":"not-array"}}}`)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	assert.NotContains(t, buf.String(), "Multiple management state operators present")
}

/*
Scenario: Rejecting an oversized state write with unknown content length
Given a state write whose body exceeds 1 MiB and whose Content-Length is unknown
When the request is sent
Then MaxBytesReader rejects it with 413 and the store is not mutated

Related spec scenarios: RS.MAPI.61
*/
func TestStateAPIWriteOversizedBodyStreamed(t *testing.T) {
	t.Parallel()

	server, _ := newStateAPIServer(t) // no store expectation: must not mutate

	big := strings.Repeat("a", maxRequestBodySize+1)
	body := `{"values":{"k":"` + big + `"}}`
	req := httptest.NewRequest(http.MethodPost, "/_mock/state/", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.ContentLength = -1
	rec := httptest.NewRecorder()
	server.router.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
}

/*
Scenario: Target-type conflicts apply partially without ordering guarantees
Given a state write targeting a valid key and a conflicting append target
When the write is applied
Then the conflicting key is skipped with a warning, the other key is applied, and success is returned

Related spec scenarios: RS.MAPI.105
*/
func TestStateAPIWritePartialApplication(t *testing.T) {
	prev := slog.Default()
	buf := &lockedBuffer{}
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	server, store := newStateAPIServer(t)
	store.EXPECT().GetNamespace("").Return(nil)
	store.EXPECT().Set("", "good", 1.0)
	store.EXPECT().Mutate("", "bad", gomock.Any()).DoAndReturn(
		func(_ string, _ string, fn func(any, bool) (any, error)) (any, error) {
			return fn("scalar", true)
		})

	rec := doStateRequest(server, http.MethodPost, "/_mock/state/",
		`{"values":{"good":1,"bad":{"append":[1]}}}`)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{"success":true}`, rec.Body.String())
	assert.Contains(t, buf.String(), "Skipping state write operation",
		"conflicting target must log a warning")
}

/*
Scenario: Clearing one namespace and all state
Given a state store with data
When DELETE requests address a namespace or the collection
Then the namespace or the whole store is cleared

Related spec scenarios: RS.MAPI.59, RS.MAPI.60
*/
func TestStateAPIClear(t *testing.T) {
	t.Parallel()

	t.Run("clear namespace", func(t *testing.T) {
		t.Parallel()
		server, store := newStateAPIServer(t)
		store.EXPECT().ClearNamespace("v1").Return()

		rec := doStateRequest(server, http.MethodDelete, "/_mock/state/v1", "")
		require.Equal(t, http.StatusOK, rec.Code)
		assert.JSONEq(t, `{"success":true}`, rec.Body.String())
	})

	t.Run("clear all", func(t *testing.T) {
		t.Parallel()
		server, store := newStateAPIServer(t)
		store.EXPECT().ClearAll().Return()

		rec := doStateRequest(server, http.MethodDelete, "/_mock/state", "")
		require.Equal(t, http.StatusOK, rec.Code)
		assert.JSONEq(t, `{"success":true}`, rec.Body.String())
	})
}
