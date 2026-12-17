package server

import (
	"log/slog"

	"github.com/mamonth/oasmock/internal/runtime"
)

// ---------------------------------------------------------------------------
// State mutation (x-mock-set-state)
// ---------------------------------------------------------------------------

func (e *exampleEngine) handleDeleteState(prefix, resolvedKey string) {
	_, _ = applyStateOperation(e.stateStore, prefix, resolvedKey, stateOperation{operator: opDelete})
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
	op, err := buildStateOperation(opIncrement, resolvedInc)
	if err != nil {
		if e.verbose {
			slog.Debug("Increment value is not a number", "value", resolvedInc, "error", err)
		}
		return err
	}
	newVal, err := applyStateOperation(e.stateStore, prefix, resolvedKey, op)
	if err != nil {
		if e.verbose {
			slog.Debug("Failed to increment state", "key", resolvedKey, "error", err)
		}
		return err
	}
	if e.verbose {
		slog.Debug("Incremented state", "key", resolvedKey, "namespace", prefix, "delta", op.delta, "newValue", newVal)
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
	op, err := buildStateOperation(opAppend, resolved)
	if err != nil {
		slog.Warn("Skipping x-mock-set-state append", "key", resolvedKey, "error", err)
		return err
	}
	if _, err := applyStateOperation(e.stateStore, prefix, resolvedKey, op); err != nil {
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
	op, err := buildStateOperation(opMerge, resolved)
	if err != nil {
		slog.Warn("Skipping x-mock-set-state merge", "key", resolvedKey, "error", err)
		return err
	}
	if _, err := applyStateOperation(e.stateStore, prefix, resolvedKey, op); err != nil {
		slog.Warn("Skipping x-mock-set-state merge", "key", resolvedKey, "error", err)
		return err
	}
	if e.verbose {
		slog.Debug("Merged state", "key", resolvedKey, "namespace", prefix)
	}
	return nil
}

func (e *exampleEngine) handleValueObjectState(prefix, resolvedKey string, valObj any, eval runtime.Evaluator) error {
	resolvedVal, err := e.evaluateValue(valObj, eval)
	if err != nil {
		if e.verbose {
			slog.Debug("Failed to evaluate value object", "error", err)
		}
		return err
	}
	_, _ = applyStateOperation(e.stateStore, prefix, resolvedKey, stateOperation{operator: opValue, value: resolvedVal})
	if e.verbose {
		slog.Debug("Set state", "key", resolvedKey, "namespace", prefix, "value", resolvedVal)
	}
	return nil
}

// handleMapState applies the operator map for one state key, resolving the
// fixed precedence (append < merge < increment < value). It reports handled=false
// when the map carries no operator so the caller can treat it as a plain value.
func (e *exampleEngine) handleMapState(prefix, resolvedKey string, m map[string]any, eval runtime.Evaluator) (handled bool, err error) {
	operator, count, handled := selectStateOperator(m)
	if !handled {
		return false, nil
	}
	if count > 1 {
		warnAmbiguousStateOperators(resolvedKey, stateOpSourceSetState, operator)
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
	_, _ = applyStateOperation(e.stateStore, prefix, resolvedKey, stateOperation{operator: opValue, value: resolvedVal})
	if e.verbose {
		slog.Debug("Set state", "key", resolvedKey, "namespace", prefix, "value", resolvedVal)
	}
	return nil
}

func (e *exampleEngine) ApplySetState(stateMap map[string]any, eval runtime.Evaluator, prefix string) {
	for key, val := range stateMap {
		// Evaluate runtime expressions in key; each substituted value is one
		// path segment (dots escaped), matching the runtime-read side.
		resolvedKey, err := resolveStateKey(key, eval)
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
