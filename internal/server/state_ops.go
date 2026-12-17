package server

import (
	"fmt"
	"log/slog"
	"maps"
	"math"
	"strconv"
)

// Operator names recognized inside an x-mock-set-state value map.
const (
	opAppend    = "append"
	opMerge     = "merge"
	opIncrement = "increment"
	opValue     = "value"
	// opDelete is an internal sentinel for a plain null value; it is not a
	// recognized operator key.
	opDelete = "delete"
)

// stateOperatorOrder is the fixed precedence of operators in one value map
// (append < merge < increment < value). Go maps do not preserve document order,
// so "last present wins" must be expressed as a fixed order.
var stateOperatorOrder = []string{opAppend, opMerge, opIncrement, opValue}

// Operator warning source labels.
const (
	stateOpSourceSetState        = "x-mock-set-state"
	stateOpSourceManagementState = "management state"
)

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

// selectStateOperator returns the operator to apply (the last present in the
// fixed precedence order) and how many operator keys were present. It does not
// log; callers decide when a warning is appropriate.
func selectStateOperator(m map[string]any) (operator string, count int, handled bool) {
	operator, count = selectOperator(m)
	return operator, count, operator != ""
}

// warnAmbiguousStateOperators logs the established warning for maps containing
// several operator keys. source labels the feature owning the value map so
// x-mock-set-state keeps its established warning text.
func warnAmbiguousStateOperators(key, source, operator string) {
	slog.Warn("Multiple "+source+" operators present; applying the last in precedence",
		"key", key, "operator", operator)
}

// stateOperation is a resolved, validated state mutation for one key. Payload
// fields are selected by operator.
type stateOperation struct {
	operator string
	value    any
	items    []any
	object   map[string]any
	delta    float64
}

// buildStateOperation validates a resolved operator payload and produces the
// operation to apply. It does not touch the state store.
func buildStateOperation(operator string, resolved any) (stateOperation, error) {
	switch operator {
	case opAppend:
		items, ok := resolved.([]any)
		if !ok {
			return stateOperation{}, fmt.Errorf("append payload is not an array: %T", resolved)
		}
		return stateOperation{operator: opAppend, items: items}, nil
	case opMerge:
		object, ok := resolved.(map[string]any)
		if !ok {
			return stateOperation{}, fmt.Errorf("merge payload is not an object: %T", resolved)
		}
		return stateOperation{operator: opMerge, object: object}, nil
	case opIncrement:
		delta, err := coerceNumber(resolved)
		if err != nil {
			return stateOperation{}, err
		}
		return stateOperation{operator: opIncrement, delta: delta}, nil
	case opValue:
		return stateOperation{operator: opValue, value: resolved}, nil
	default:
		return stateOperation{}, fmt.Errorf("unknown state operator: %s", operator)
	}
}

// isFiniteNumber reports whether v can be serialized as a JSON number.
func isFiniteNumber(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// applyStateOperation performs one resolved operation under the state store's
// per-key synchronization. It returns the stored result for increment and nil
// for other operations.
func applyStateOperation(store StateStore, namespace, key string, op stateOperation) (any, error) {
	switch op.operator {
	case opDelete:
		store.Delete(namespace, key)
		return nil, nil
	case opValue:
		store.Set(namespace, key, op.value)
		return nil, nil
	case opIncrement:
		return store.Increment(namespace, key, op.delta)
	case opAppend:
		return store.Mutate(namespace, key, func(current any, exists bool) (any, error) {
			if !exists {
				return append([]any{}, op.items...), nil
			}
			arr, ok := current.([]any)
			if !ok {
				return nil, fmt.Errorf("append target is not an array: %T", current)
			}
			out := make([]any, 0, len(arr)+len(op.items))
			out = append(out, arr...)
			return append(out, op.items...), nil
		})
	case opMerge:
		return store.Mutate(namespace, key, func(current any, exists bool) (any, error) {
			if !exists {
				return maps.Clone(op.object), nil
			}
			obj, ok := current.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("merge target is not an object: %T", current)
			}
			merged := maps.Clone(obj)
			maps.Copy(merged, op.object)
			return merged, nil
		})
	default:
		return nil, fmt.Errorf("unknown state operator: %s", op.operator)
	}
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
