package server

import (
	"encoding/json"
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
Scenario: Writing a state value at a path-aware key
Given a POST body with a key and value
When the request addresses a namespace
Then the decoded value is stored at the key and success is returned

Related spec scenarios: RS.MAPI.58
*/
func TestStateAPIWrite(t *testing.T) {
	t.Parallel()

	server, store := newStateAPIServer(t)
	var stored any
	store.EXPECT().Set("", "orders.account-1", gomock.Any()).Do(
		func(_ string, _ string, value any) { stored = value })

	rec := doStateRequest(server, http.MethodPost, "/_mock/state/",
		`{"key":"orders.account-1","value":[{"id":1}]}`)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, []any{map[string]any{"id": 1.0}}, stored, "value decoded and stored")
	assert.JSONEq(t, `{"success":true}`, rec.Body.String())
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

/*
Scenario: Rejecting invalid and oversized state writes
Given a state write body
When the JSON is malformed, the key is missing, or the value exceeds 1 MiB
Then the request is rejected with 400 or 413 and the store is not mutated

Related spec scenarios: RS.MAPI.61, RS.MAPI.62
*/
func TestStateAPIWriteValidation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		body          string
		contentLength int64
		wantStatus    int
	}{
		{name: "malformed JSON", body: "{not json", wantStatus: http.StatusBadRequest},
		{name: "missing key", body: `{"value":1}`, wantStatus: http.StatusBadRequest},
		{name: "blank key", body: `{"key":"  ","value":1}`, wantStatus: http.StatusBadRequest},
		{name: "oversized body", body: `{}`, contentLength: maxRequestBodySize + 1, wantStatus: http.StatusRequestEntityTooLarge},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			server, _ := newStateAPIServer(t) // no Set/Clear expectation: must not mutate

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
}

/*
Scenario: Rejecting an oversized state value with unknown content length
Given a state write whose body exceeds 1 MiB and whose Content-Length is unknown
When the request is sent
Then MaxBytesReader rejects it with 413 and the store is not mutated

Related spec scenarios: RS.MAPI.61
*/
func TestStateAPIWriteOversizedBodyStreamed(t *testing.T) {
	t.Parallel()

	server, _ := newStateAPIServer(t) // no Set expectation: must not mutate

	big := strings.Repeat("a", maxRequestBodySize+1)
	body := `{"key":"k","value":"` + big + `"}`
	req := httptest.NewRequest(http.MethodPost, "/_mock/state/", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.ContentLength = -1
	rec := httptest.NewRecorder()
	server.router.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
}
