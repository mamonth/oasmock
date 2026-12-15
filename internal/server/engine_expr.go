package server

import (
	"fmt"
	"strings"

	"github.com/mamonth/oasmock/internal/runtime"
	"github.com/mamonth/oasmock/internal/statepath"
)

// ---------------------------------------------------------------------------
// Runtime expression evaluation
// ---------------------------------------------------------------------------

// scanEmbeddedExpressions renders every closed {$...} token in str through the
// shared template parser, propagating resolve errors. Unmatched braces remain
// literal.
func (e *exampleEngine) scanEmbeddedExpressions(str string, resolve func(expr string) (string, error)) (string, error) {
	var result strings.Builder
	for _, part := range runtime.ParseTemplate(str) {
		if !part.IsExpression() {
			result.WriteString(part.Literal)
			continue
		}
		replacement, err := resolve(part.Expr)
		if err != nil {
			return "", err
		}
		result.WriteString(replacement)
	}
	return result.String(), nil
}

// replaceEmbeddedExpressions renders every closed {$...} token in str through
// the shared template parser. Evaluation failures leave the original token
// verbatim (lenient payload/header rendering semantics).
func (e *exampleEngine) replaceEmbeddedExpressions(str string, eval runtime.Evaluator) (string, error) {
	var result strings.Builder
	for _, part := range runtime.ParseTemplate(str) {
		if !part.IsExpression() {
			result.WriteString(part.Literal)
			continue
		}
		value, err := eval.Evaluate(part.Expr)
		if err != nil {
			result.WriteString(part.Expr)
			continue
		}
		text, err := runtime.FormatTemplateValue(value)
		if err != nil {
			result.WriteString(part.Expr)
			continue
		}
		result.WriteString(text)
	}
	return result.String(), nil
}

// resolveStateKey resolves runtime expressions in an x-mock-set-state key. Every
// resolved value is rendered as a single path segment (dots escaped), matching
// the runtime-read side, so a value containing a dot cannot create extra nested
// segments. A whole-expression key is therefore a single segment too; literal
// dots between expressions remain path separators. A nil/object/array segment
// cannot be a path component and is an error, so the write is skipped.
func (e *exampleEngine) resolveStateKey(str string, eval runtime.Evaluator) (string, error) {
	return e.scanEmbeddedExpressions(str, func(expr string) (string, error) {
		value, err := eval.Evaluate(expr)
		if err != nil {
			return "", err
		}
		segment, missing, err := statepath.Segment(value)
		if err != nil {
			return "", err
		}
		if missing {
			return "", fmt.Errorf("state key segment %s resolved to nothing", expr)
		}
		return segment, nil
	})
}

func (e *exampleEngine) evaluateExpressionInString(str string, eval runtime.Evaluator) (string, error) {
	// First, check if the whole string is exactly one runtime expression
	// (optimization; whole-string evaluation errors propagate).
	if parts := runtime.ParseTemplate(str); len(parts) == 1 && parts[0].IsExpression() {
		result, err := eval.Evaluate(parts[0].Expr)
		if err != nil {
			return "", err
		}
		return runtime.FormatTemplateValue(result)
	}
	// Otherwise replace embedded expressions
	return e.replaceEmbeddedExpressions(str, eval)
}

// maxEvaluationDepth bounds recursive templating of nested values so a
// pathological dynamic example cannot overflow the stack.
const maxEvaluationDepth = 256

func (e *exampleEngine) evaluateValue(val any, eval runtime.Evaluator) (any, error) {
	return e.evaluateValueDepth(val, eval, 0)
}

// evaluateValueDepth recursively templates nested JSON values, branching on
// string/object/array/literal forms at every level. The branching is inherent
// to the value grammar; the depth bound guards stack overflow.
//
//nolint:gocyclo // inherent JSON shape switch
func (e *exampleEngine) evaluateValueDepth(val any, eval runtime.Evaluator, depth int) (any, error) {
	if depth > maxEvaluationDepth {
		return nil, fmt.Errorf("value nesting exceeds maximum depth of %d", maxEvaluationDepth)
	}
	// Handle strings: they may contain embedded runtime expressions
	if str, ok := val.(string); ok {
		// Check if the whole string is a single runtime expression (no other characters)
		if parts := runtime.ParseTemplate(str); len(parts) == 1 && parts[0].IsExpression() {
			return eval.Evaluate(parts[0].Expr)
		}
		// Otherwise replace embedded expressions
		return e.replaceEmbeddedExpressions(str, eval)
	}
	// Recursively handle maps and slices
	switch v := val.(type) {
	case map[string]any:
		result := make(map[string]any)
		for k, item := range v {
			resolvedK, err := e.evaluateExpressionInString(k, eval)
			if err != nil {
				return nil, err
			}
			resolvedItem, err := e.evaluateValueDepth(item, eval, depth+1)
			if err != nil {
				return nil, err
			}
			result[resolvedK] = resolvedItem
		}
		return result, nil
	case []any:
		result := make([]any, len(v))
		for i, item := range v {
			resolvedItem, err := e.evaluateValueDepth(item, eval, depth+1)
			if err != nil {
				return nil, err
			}
			result[i] = resolvedItem
		}
		return result, nil
	default:
		// Literal value
		return val, nil
	}
}
