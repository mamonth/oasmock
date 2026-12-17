package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/mamonth/oasmock/internal/runtime"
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
	Values map[string]any `json:"values"`
}

// resolvedStateWrite is one evaluated, validated key operation waiting for the
// independent apply pass.
type resolvedStateWrite struct {
	key                string
	op                 stateOperation
	ambiguousOperators bool
}

// handleSetState evaluates and validates every value entry against a pre-apply
// snapshot, then applies each key independently (RS.MAPI.58, RS.MAPI.93-105).
func (s *Server) handleSetState(w http.ResponseWriter, r *http.Request) {
	namespace := stateNamespaceFromPath(r)
	values, status, err := decodeStateWrite(w, r)
	if err != nil {
		writeJSONError(w, status, err.Error())
		return
	}
	writes, err := s.resolveStateWrites(namespace, values)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	for _, write := range writes {
		if write.ambiguousOperators {
			warnAmbiguousStateOperators(write.key, stateOpSourceManagementState, write.op.operator)
		}
	}
	for _, write := range writes {
		if _, applyErr := applyStateOperation(s.stateStore, namespace, write.key, write.op); applyErr != nil {
			slog.Warn("Skipping state write operation", "key", write.key, "namespace", namespace, "error", applyErr)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

// resolveStateWrites evaluates keys, templates, and operator payloads for every
// entry against one snapshot of the target namespace state and environment,
// validating shapes before any mutation is applied.
func (s *Server) resolveStateWrites(namespace string, values map[string]any) ([]resolvedStateWrite, error) {
	eval := runtime.NewEvaluator()
	eval.AddSource(runtime.SourceState, s.newStateSource(namespace))
	eval.AddSource(runtime.SourceEnv, s.newEnvSource())

	keys := slices.Collect(maps.Keys(values))
	slices.Sort(keys)

	writes := make([]resolvedStateWrite, 0, len(values))
	for _, rawKey := range keys {
		rawValue := values[rawKey]
		resolvedKey, err := resolveStateKey(rawKey, eval)
		if err != nil {
			return nil, fmt.Errorf("failed to resolve state key %q: %w", rawKey, err)
		}
		if strings.TrimSpace(resolvedKey) == "" {
			return nil, fmt.Errorf("state key resolves to an empty path")
		}
		op, ambiguousOperators, err := s.resolveStateWriteValue(resolvedKey, rawValue, eval)
		if err != nil {
			return nil, fmt.Errorf("invalid state value for key %q: %w", resolvedKey, err)
		}
		writes = append(writes, resolvedStateWrite{
			key:                resolvedKey,
			op:                 op,
			ambiguousOperators: ambiguousOperators,
		})
	}
	return writes, nil
}

// resolveStateWriteValue turns one raw value entry into a validated operation.
func (s *Server) resolveStateWriteValue(key string, raw any, eval runtime.Evaluator) (stateOperation, bool, error) {
	if raw == nil {
		return stateOperation{operator: opDelete}, false, nil
	}
	if m, ok := raw.(map[string]any); ok {
		operator, count, handled := selectStateOperator(m)
		if handled {
			resolved, err := s.evaluateValue(m[operator], eval)
			if err != nil {
				return stateOperation{}, false, err
			}
			op, err := buildStateOperation(operator, resolved)
			if err != nil {
				return stateOperation{}, false, err
			}
			if err := validateStateOperation(op); err != nil {
				return stateOperation{}, false, err
			}
			return op, count > 1, nil
		}
	}
	resolved, err := s.evaluateValue(raw, eval)
	if err != nil {
		return stateOperation{}, false, err
	}
	op := stateOperation{operator: opValue, value: resolved}
	if err := validateStateOperation(op); err != nil {
		return stateOperation{}, false, err
	}
	return op, false, nil
}

// validateStateOperation rejects non-finite numbers and values that cannot be
// serialized back to JSON.
func validateStateOperation(op stateOperation) error {
	switch op.operator {
	case opDelete:
		return nil
	case opIncrement:
		if !isFiniteNumber(op.delta) {
			return fmt.Errorf("increment value must be a finite number")
		}
		return nil
	case opValue:
		return validateJSONSerializable(op.value)
	case opAppend:
		return validateJSONSerializable(op.items)
	case opMerge:
		return validateJSONSerializable(op.object)
	default:
		return fmt.Errorf("unknown state operator: %s", op.operator)
	}
}

func validateJSONSerializable(value any) error {
	if _, err := json.Marshal(value); err != nil {
		return fmt.Errorf("state value is not JSON-serializable: %w", err)
	}
	return nil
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
// 1 MiB per-request limit (413) and rejects malformed JSON, a missing or empty
// values map, or a blank key (400) (RS.MAPI.61, RS.MAPI.62).
func decodeStateWrite(w http.ResponseWriter, r *http.Request) (map[string]any, int, error) {
	// The history middleware may already have truncated an oversized body to
	// the request limit, so reject an oversized Content-Length up front.
	if r.ContentLength > maxRequestBodySize {
		return nil, http.StatusRequestEntityTooLarge, fmt.Errorf("state write request exceeds 1 MiB")
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodySize)
	body, readErr := io.ReadAll(r.Body)
	if readErr != nil {
		var maxErr *http.MaxBytesError
		if errors.As(readErr, &maxErr) {
			return nil, http.StatusRequestEntityTooLarge, fmt.Errorf("state write request exceeds 1 MiB")
		}
		return nil, http.StatusBadRequest, fmt.Errorf("failed to read request body")
	}

	var req stateWriteRequest
	if jsonErr := json.Unmarshal(body, &req); jsonErr != nil {
		return nil, http.StatusBadRequest, fmt.Errorf("invalid JSON")
	}
	if req.Values == nil {
		return nil, http.StatusBadRequest, fmt.Errorf("missing values")
	}
	if len(req.Values) == 0 {
		return nil, http.StatusBadRequest, fmt.Errorf("values must not be empty")
	}
	for key := range req.Values {
		if strings.TrimSpace(key) == "" {
			return nil, http.StatusBadRequest, fmt.Errorf("blank key")
		}
	}
	return req.Values, http.StatusOK, nil
}
