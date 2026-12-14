package server

import (
	"fmt"
	"log/slog"
	"maps"
	"strconv"

	"github.com/mamonth/oasmock/internal/runtime"
)

// ---------------------------------------------------------------------------
// State mutation (x-mock-set-state)
// ---------------------------------------------------------------------------

// Operator names recognized inside an x-mock-set-state value map.
const (
	opAppend    = "append"
	opMerge     = "merge"
	opIncrement = "increment"
	opValue     = "value"
)

// stateOperatorOrder is the fixed precedence of operators in one value map
// (append < merge < increment < value). Go maps do not preserve document order,
// so "last present wins" must be expressed as a fixed order.
var stateOperatorOrder = []string{opAppend, opMerge, opIncrement, opValue}

// selectOperator returns the operator to apply (the last present in the fixed
// precedence order) and how many operator keys were present.
func selectOperator(m map[string]any) (operator string, count int) {
	for _, name := range stateOperatorOrder {
		if _, ok := m[name]; ok {
			operator = name
			count++
		}
	}
	return operator, count
}

func (e *exampleEngine) handleDeleteState(prefix, resolvedKey string) {
	e.stateStore.Delete(prefix, resolvedKey)
	if e.verbose {
		slog.Debug("Deleted state", "key", resolvedKey, "namespace", prefix)
	}
}

func (e *exampleEngine) handleIncrementState(prefix, resolvedKey string, incVal any, eval runtime.Evaluator) error {
	resolvedInc, err := e.evaluateValue(incVal, eval)
	if err != nil {
		if e.verbose {
			slog.Debug("Failed to evaluate increment value", "error", err)
		}
		return err
	}
	delta, err := coerceNumber(resolvedInc)
	if err != nil {
		if e.verbose {
			slog.Debug("Increment value is not a number", "value", resolvedInc, "error", err)
		}
		return err
	}
	newVal, err := e.stateStore.Increment(prefix, resolvedKey, delta)
	if err != nil {
		if e.verbose {
			slog.Debug("Failed to increment state", "key", resolvedKey, "error", err)
		}
		return err
	}
	if e.verbose {
		slog.Debug("Incremented state", "key", resolvedKey, "namespace", prefix, "delta", delta, "newValue", newVal)
	}
	return nil
}

// handleAppendState appends an array payload to a state array. A missing target
// is created as an array; a non-array target is an operator error that leaves
// state unchanged.
func (e *exampleEngine) handleAppendState(prefix, resolvedKey string, appendVal any, eval runtime.Evaluator) error {
	resolved, err := e.evaluateValue(appendVal, eval)
	if err != nil {
		slog.Warn("Skipping x-mock-set-state append", "key", resolvedKey, "error", err)
		return err
	}
	payload, ok := resolved.([]any)
	if !ok {
		err = fmt.Errorf("append payload is not an array: %T", resolved)
		slog.Warn("Skipping x-mock-set-state append", "key", resolvedKey, "error", err)
		return err
	}
	_, err = e.stateStore.Mutate(prefix, resolvedKey, func(current any, exists bool) (any, error) {
		if !exists {
			return append([]any{}, payload...), nil
		}
		arr, ok := current.([]any)
		if !ok {
			return nil, fmt.Errorf("append target is not an array: %T", current)
		}
		out := make([]any, 0, len(arr)+len(payload))
		out = append(out, arr...)
		return append(out, payload...), nil
	})
	if err != nil {
		slog.Warn("Skipping x-mock-set-state append", "key", resolvedKey, "error", err)
		return err
	}
	if e.verbose {
		slog.Debug("Appended state", "key", resolvedKey, "namespace", prefix)
	}
	return nil
}

// handleMergeState shallow-merges an object payload into a state object. A
// missing target is created as an object; a non-object target is an operator
// error that leaves state unchanged.
func (e *exampleEngine) handleMergeState(prefix, resolvedKey string, mergeVal any, eval runtime.Evaluator) error {
	resolved, err := e.evaluateValue(mergeVal, eval)
	if err != nil {
		slog.Warn("Skipping x-mock-set-state merge", "key", resolvedKey, "error", err)
		return err
	}
	payload, ok := resolved.(map[string]any)
	if !ok {
		err = fmt.Errorf("merge payload is not an object: %T", resolved)
		slog.Warn("Skipping x-mock-set-state merge", "key", resolvedKey, "error", err)
		return err
	}
	_, err = e.stateStore.Mutate(prefix, resolvedKey, func(current any, exists bool) (any, error) {
		if !exists {
			return maps.Clone(payload), nil
		}
		obj, ok := current.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("merge target is not an object: %T", current)
		}
		merged := maps.Clone(obj)
		maps.Copy(merged, payload)
		return merged, nil
	})
	if err != nil {
		slog.Warn("Skipping x-mock-set-state merge", "key", resolvedKey, "error", err)
		return err
	}
	if e.verbose {
		slog.Debug("Merged state", "key", resolvedKey, "namespace", prefix)
	}
	return nil
}

// coerceNumber converts an increment delta value to float64, accepting numeric
// and numeric-string representations.
func coerceNumber(v any) (float64, error) {
	switch x := v.(type) {
	case float64:
		return x, nil
	case int:
		return float64(x), nil
	case string:
		f, err := strconv.ParseFloat(x, 64)
		if err != nil {
			return 0, fmt.Errorf("increment value is not a number: %s", x)
		}
		return f, nil
	default:
		return 0, fmt.Errorf("increment value has unsupported type: %T", x)
	}
}

func (e *exampleEngine) handleValueObjectState(prefix, resolvedKey string, valObj any, eval runtime.Evaluator) error {
	resolvedVal, err := e.evaluateValue(valObj, eval)
	if err != nil {
		if e.verbose {
			slog.Debug("Failed to evaluate value object", "error", err)
		}
		return err
	}
	e.stateStore.Set(prefix, resolvedKey, resolvedVal)
	if e.verbose {
		slog.Debug("Set state", "key", resolvedKey, "namespace", prefix, "value", resolvedVal)
	}
	return nil
}

// handleMapState applies the operator map for one state key, resolving the
// fixed precedence (append < merge < increment < value). It reports handled=false
// when the map carries no operator so the caller can treat it as a plain value.
func (e *exampleEngine) handleMapState(prefix, resolvedKey string, m map[string]any, eval runtime.Evaluator) (handled bool, err error) {
	operator, count := selectOperator(m)
	if operator == "" {
		return false, nil
	}
	if count > 1 {
		slog.Warn("Multiple x-mock-set-state operators present; applying the last in precedence",
			"key", resolvedKey, "operator", operator)
	}
	switch operator {
	case opAppend:
		err = e.handleAppendState(prefix, resolvedKey, m[opAppend], eval)
	case opMerge:
		err = e.handleMergeState(prefix, resolvedKey, m[opMerge], eval)
	case opIncrement:
		err = e.handleIncrementState(prefix, resolvedKey, m[opIncrement], eval)
	case opValue:
		err = e.handleValueObjectState(prefix, resolvedKey, m[opValue], eval)
	}
	return true, err
}

func (e *exampleEngine) handleSimpleState(prefix, resolvedKey string, val any, eval runtime.Evaluator) error {
	resolvedVal, err := e.evaluateValue(val, eval)
	if err != nil {
		if e.verbose {
			slog.Debug("Failed to evaluate value for key", "key", resolvedKey, "error", err)
		}
		return err
	}
	e.stateStore.Set(prefix, resolvedKey, resolvedVal)
	if e.verbose {
		slog.Debug("Set state", "key", resolvedKey, "namespace", prefix, "value", resolvedVal)
	}
	return nil
}

func (e *exampleEngine) ApplySetState(stateMap map[string]any, eval runtime.Evaluator, prefix string) {
	for key, val := range stateMap {
		// Evaluate runtime expressions in key; each substituted value is one
		// path segment (dots escaped), matching the runtime-read side.
		resolvedKey, err := e.resolveStateKey(key, eval)
		if err != nil {
			if e.verbose {
				slog.Debug("Failed to evaluate key", "key", key, "error", err)
			}
			continue
		}

		// Handle null value (delete)
		if val == nil {
			e.handleDeleteState(prefix, resolvedKey)
			continue
		}

		// Handle map (operator or value object)
		if m, ok := val.(map[string]any); ok {
			handled, _ := e.handleMapState(prefix, resolvedKey, m, eval)
			if handled {
				// Error already logged inside helpers
				continue
			}
			// Not a recognized operator map, fall through to simple value
		}

		// Simple value (could be runtime expression)
		if err := e.handleSimpleState(prefix, resolvedKey, val, eval); err != nil {
			// Error already logged inside helper
			continue
		}
	}
}
