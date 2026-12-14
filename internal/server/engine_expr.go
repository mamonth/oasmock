package server

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mamonth/oasmock/internal/runtime"
	"github.com/mamonth/oasmock/internal/statepath"
)

// ---------------------------------------------------------------------------
// Runtime expression evaluation
// ---------------------------------------------------------------------------

// scanEmbeddedExpressions scans a string for {$...} runtime expressions,
// tracking brace depth across nested expressions, and replaces each with the
// text returned by resolve. It is a stateful scanner with several interleaved
// branches (literal/evaluate/nested-brace fallback), so its cyclomatic surface
// is kept in one place rather than split across helpers. Unmatched braces are
// kept literal.
//
//nolint:gocyclo,gocognit // intentional brace-depth scan state machine
func (e *exampleEngine) scanEmbeddedExpressions(str string, resolve func(expr string) (string, error)) (string, error) {
	var result strings.Builder
	i := 0
	for i < len(str) {
		// Find start of expression "{$"
		start := strings.Index(str[i:], "{$")
		if start == -1 {
			result.WriteString(str[i:])
			break
		}
		start += i
		// Write literal part before expression
		result.WriteString(str[i:start])
		// Find matching '}'
		braceDepth := 1
		j := start + 2
		for j < len(str) && braceDepth > 0 {
			ch := str[j]
			if ch == '{' && j+1 < len(str) && str[j+1] == '$' {
				braceDepth++
				j += 2
				continue
			}
			if ch == '}' {
				braceDepth--
				if braceDepth == 0 {
					break
				}
			}
			j++
		}
		if braceDepth != 0 {
			// Unmatched braces, treat as literal
			result.WriteString(str[start:])
			break
		}
		// j now points at the closing '}'
		end := j
		replacement, err := resolve(str[start : end+1])
		if err != nil {
			return "", err
		}
		result.WriteString(replacement)
		i = end + 1
	}
	return result.String(), nil
}

// replaceEmbeddedExpressions substitutes embedded {$...} expressions with their
// resolved values for templating (values and headers). A failed evaluation keeps
// the original expression literal.
func (e *exampleEngine) replaceEmbeddedExpressions(str string, eval runtime.Evaluator) (string, error) {
	return e.scanEmbeddedExpressions(str, func(expr string) (string, error) {
		value, err := eval.Evaluate(expr)
		if err != nil {
			// If evaluation fails, keep the original expression
			return expr, nil
		}
		if v, ok := value.(string); ok {
			return v, nil
		}
		b, err := json.Marshal(value)
		if err != nil {
			return expr, nil
		}
		return string(b), nil
	})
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
	// First, check if the whole string is a runtime expression (optimization)
	if isWholeExpression(str) {
		result, err := eval.Evaluate(str)
		if err != nil {
			return "", err
		}
		// Convert result to string
		switch v := result.(type) {
		case string:
			return v, nil
		default:
			b, err := json.Marshal(v)
			if err != nil {
				return "", err
			}
			return string(b), nil
		}
	}
	// Otherwise replace embedded expressions
	return e.replaceEmbeddedExpressions(str, eval)
}

// isWholeExpression reports whether str is exactly one balanced {$...}
// expression (including nested {$...} sub-expressions), as opposed to a string
// with surrounding literal text or several expressions. A nested whole-value
// expression must be evaluated as a value, not stringified as template text.
func isWholeExpression(str string) bool {
	if !strings.HasPrefix(str, "{$") || !strings.HasSuffix(str, "}") {
		return false
	}
	depth := 0
	for i := 0; i < len(str); i++ {
		if str[i] == '{' && i+1 < len(str) && str[i+1] == '$' {
			depth++
			i++
			continue
		}
		if str[i] == '}' {
			depth--
			if depth == 0 {
				return i == len(str)-1
			}
		}
	}
	return false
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
		if isWholeExpression(str) {
			return eval.Evaluate(str)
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
