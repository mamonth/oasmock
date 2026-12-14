package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
)

// stateAPIPath is the management state collection prefix. The namespace is the
// raw schema prefix appended to it; the empty remainder is the empty namespace.
const stateAPIPath = "/_mock/state"

// stateNamespaceFromPath returns the namespace addressed by a state request.
// It is the catch-all remainder: empty for `/_mock/state/` (the empty
// namespace), `v1` for `/_mock/state/v1`, and `/v1` for `/_mock/state//v1`
// (a schema prefix such as `/v1`).
func stateNamespaceFromPath(r *http.Request) string {
	return chi.URLParam(r, "*")
}

// handleGetAllState returns every namespace keyed by namespace, including the
// empty prefix under the "" key (RS.MAPI.56).
func (s *Server) handleGetAllState(w http.ResponseWriter, _ *http.Request) {
	all := s.stateStore.GetAll()
	if all == nil {
		all = map[string]map[string]any{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": all})
}

// handleGetState returns one namespace's state (an empty object when it has no
// values) (RS.MAPI.57).
func (s *Server) handleGetState(w http.ResponseWriter, r *http.Request) {
	data := s.stateStore.GetNamespace(stateNamespaceFromPath(r))
	if data == nil {
		data = map[string]any{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": data})
}

// stateWriteRequest is the decoded body of a management state write.
type stateWriteRequest struct {
	Key   string `json:"key"`
	Value any    `json:"value"`
}

// handleSetState stores a value at a path-aware key in the namespace
// (RS.MAPI.58).
func (s *Server) handleSetState(w http.ResponseWriter, r *http.Request) {
	namespace := stateNamespaceFromPath(r)
	key, value, status, err := decodeStateWrite(w, r)
	if err != nil {
		writeJSONError(w, status, err.Error())
		return
	}
	s.stateStore.Set(namespace, key, value)
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

// handleClearState removes every key in one namespace (RS.MAPI.59).
func (s *Server) handleClearState(w http.ResponseWriter, r *http.Request) {
	s.stateStore.ClearNamespace(stateNamespaceFromPath(r))
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

// handleClearAllState removes every namespace and key (RS.MAPI.60).
func (s *Server) handleClearAllState(w http.ResponseWriter, _ *http.Request) {
	s.stateStore.ClearAll()
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

// decodeStateWrite reads and validates a state write body. It enforces the
// 1 MiB body/value limit (413) and rejects malformed JSON or a missing key
// (400) (RS.MAPI.61, RS.MAPI.62).
func decodeStateWrite(w http.ResponseWriter, r *http.Request) (key string, value any, status int, err error) {
	// The history middleware may already have truncated an oversized body to
	// the request limit, so reject an oversized Content-Length up front.
	if r.ContentLength > maxRequestBodySize {
		return "", nil, http.StatusRequestEntityTooLarge, fmt.Errorf("state value exceeds 1 MiB")
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodySize)
	body, readErr := io.ReadAll(r.Body)
	if readErr != nil {
		var maxErr *http.MaxBytesError
		if errors.As(readErr, &maxErr) {
			return "", nil, http.StatusRequestEntityTooLarge, fmt.Errorf("state value exceeds 1 MiB")
		}
		return "", nil, http.StatusBadRequest, fmt.Errorf("failed to read request body")
	}

	var req stateWriteRequest
	if jsonErr := json.Unmarshal(body, &req); jsonErr != nil {
		return "", nil, http.StatusBadRequest, fmt.Errorf("invalid JSON")
	}
	if strings.TrimSpace(req.Key) == "" {
		return "", nil, http.StatusBadRequest, fmt.Errorf("missing key")
	}

	encoded, marshalErr := json.Marshal(req.Value)
	if marshalErr != nil {
		return "", nil, http.StatusBadRequest, fmt.Errorf("invalid value")
	}
	if len(encoded) > maxRequestBodySize {
		return "", nil, http.StatusRequestEntityTooLarge, fmt.Errorf("state value exceeds 1 MiB")
	}

	return req.Key, req.Value, http.StatusOK, nil
}
