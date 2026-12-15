package extensions

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/mamonth/oasmock/internal/runtime"
	"github.com/xeipuuv/gojsonschema"
)

// ParamsMatch represents a parsed x-mock-params-match extension.
type ParamsMatch map[string]any

// schemaCacheCapacity bounds the compiled-schema cache so a long-running mock
// server fed many distinct dynamic examples (POST /_mock/examples) cannot grow
// it without limit. On overflow the least-recently-inserted entry is evicted.
const schemaCacheCapacity = 1024

// schemaCache is a fixed-capacity, thread-safe cache of compiled JSON schemas
// keyed by content hash. It bounds memory while keeping the hot re-match path
// (same schema across many requests) fast.
var schemaCache = &schemaCacheStore{
	store: make(map[string]*gojsonschema.Schema),
}

type schemaCacheStore struct {
	mu    sync.Mutex
	store map[string]*gojsonschema.Schema
	order []string
}

// get returns a cached schema by key, or nil when absent.
func (c *schemaCacheStore) get(key string) *gojsonschema.Schema {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.store[key]
}

// put stores a schema by key, evicting the oldest when at capacity.
func (c *schemaCacheStore) put(key string, schema *gojsonschema.Schema) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.store[key]; ok {
		return
	}
	c.store[key] = schema
	c.order = append(c.order, key)
	if len(c.order) > schemaCacheCapacity {
		evicted := c.order[0]
		c.order = c.order[1:]
		delete(c.store, evicted)
	}
}

// getCachedSchema returns a cached compiled schema or compiles and caches it.
func getCachedSchema(schema map[string]any) (*gojsonschema.Schema, error) {
	// Create a hash of the schema for caching
	schemaJSON, err := json.Marshal(schema)
	if err != nil {
		return nil, err
	}
	hash := sha256.Sum256(schemaJSON)
	key := hex.EncodeToString(hash[:])

	// Check cache
	if cached := schemaCache.get(key); cached != nil {
		return cached, nil
	}

	// Compile and cache
	compiled, err := gojsonschema.NewSchema(gojsonschema.NewGoLoader(schema))
	if err != nil {
		return nil, err
	}
	schemaCache.put(key, compiled)
	return compiled, nil
}

// MaxReplyDelayMs is the upper bound (24 hours) for a reply delay in
// milliseconds. It prevents time.Duration overflow and unbounded timer queues.
const MaxReplyDelayMs = 86_400_000

// EvaluateParamsMatch evaluates whether the given params match the conditions.
// An evaluation failure (an expression source unavailable in the context, e.g.
// {$event.*} on the reply path) fails closed; when verbose is true the failure
// is logged at warning level (RS.EXT.29), otherwise at debug.
//
//nolint:gocyclo // per-condition grammar branches (compare matrix)
func EvaluateParamsMatch(pm ParamsMatch, eval runtime.Evaluator, verbose ...bool) (bool, error) {
	keepVerbose := len(verbose) > 0 && verbose[0]
	for expr, condition := range pm {
		value, expected, ok := resolveConditionSides(expr, condition, eval, keepVerbose)
		if !ok {
			return false, nil
		}
		slog.Debug("EvaluateParamsMatch: condition resolved", "expr", expr, "value", value, "condition", expected)

		// Check condition based on its type
		switch cond := expected.(type) {
		case map[string]any:
			// JSON schema condition
			matched, err := matchesJSONSchema(value, cond)
			if err != nil {
				return false, fmt.Errorf("schema validation error for %q: %w", expr, err)
			}
			if !matched {
				return false, nil
			}
		case string:
			// Rendered string operands compare as exact strings (no numeric
			// coercion; "042" does not equal "42").
			actual, ok := value.(string)
			if !ok || actual != cond {
				return false, nil
			}
		default:
			// Non-string condition values keep existing JSON equality
			// semantics (including numeric-string vs number coercion).
			if !equalJSON(value, cond) {
				return false, nil
			}
		}
	}
	return true, nil
}

// resolveConditionSides resolves the condition key (actual value) and value
// (expected value) for one entry.
//
// JSON-schema condition objects validate the evaluated key retaining its JSON
// type so schema conditions on structured values keep working. Scalar
// conditions render the key and string value as templates: every closed
// {$...} token is resolved and inserted as a string, with literal text
// preserved. Missing sources and evaluation failures fail closed (RS.EXT.29).
func resolveConditionSides(expr string, condition any, eval runtime.Evaluator, keepVerbose bool) (any, any, bool) {
	if _, isSchema := condition.(map[string]any); isSchema {
		value, ok := resolveSchemaKey(expr, eval, keepVerbose)
		if !ok {
			return nil, nil, false
		}
		return value, condition, true
	}

	value, ok := resolveStringTemplate(expr, eval, keepVerbose, "key")
	if !ok {
		return nil, nil, false
	}
	expected := condition
	if str, ok := condition.(string); ok {
		rendered, ok := resolveStringTemplate(str, eval, keepVerbose, "value")
		if !ok {
			return nil, nil, false
		}
		expected = rendered
	}
	return value, expected, true
}

// resolveSchemaKey resolves the key expression for a JSON-schema condition.
// A whole-string expression keeps its evaluated JSON type; embedded templates
// render a string.
func resolveSchemaKey(expr string, eval runtime.Evaluator, keepVerbose bool) (any, bool) {
	if isFullExpression(expr) {
		resolved, err := eval.Evaluate(expr)
		if err != nil || resolved == nil {
			logMatchEvalFailure(keepVerbose, "EvaluateParamsMatch: expression evaluation failed", "expr", expr, "value", resolved, "err", err)
			return nil, false
		}
		return resolved, true
	}
	return resolveStringTemplate(expr, eval, keepVerbose, "key")
}

// resolveStringTemplate renders one condition string template. Every closed
// {$...} token is evaluated and converted to a string; literal text is kept.
func resolveStringTemplate(template string, eval runtime.Evaluator, keepVerbose bool, side string) (string, bool) {
	var result strings.Builder
	for _, part := range runtime.ParseTemplate(template) {
		if !part.IsExpression() {
			result.WriteString(part.Literal)
			continue
		}
		resolved, err := eval.Evaluate(part.Expr)
		if err != nil || resolved == nil {
			logMatchEvalFailure(keepVerbose, "EvaluateParamsMatch: condition template evaluation failed", "side", side, "expr", part.Expr, "err", err)
			return "", false
		}
		text, err := runtime.FormatTemplateValue(resolved)
		if err != nil {
			logMatchEvalFailure(keepVerbose, "EvaluateParamsMatch: condition template rendering failed", "side", side, "expr", part.Expr, "err", err)
			return "", false
		}
		result.WriteString(text)
	}
	return result.String(), true
}

// logMatchEvalFailure reports a silent match-evaluation failure. Failures are
// warnings in verbose mode (RS.EXT.29) and debug-level otherwise, so hot paths
// stay quiet by default and operators can see why a condition never matched.
func logMatchEvalFailure(verbose bool, msg string, args ...any) {
	if verbose {
		slog.Warn(msg, args...)
		return
	}
	slog.Debug(msg, args...)
}

// ReferencesEvent reports whether a condition key or value references the
// event context ({$event.*}).
func ReferencesEvent(expr string, condition any) bool {
	return referencesContext(expr, condition, eventRefPattern)
}

// ReferencesNonEventContext reports whether a condition key or value references
// a reply-path context ({$request.*}, {$message.*}, {$channel.*}).
func ReferencesNonEventContext(expr string, condition any) bool {
	return referencesContext(expr, condition, nonEventContextPattern)
}

// referencesConnection reports whether a condition key or value references the
// connection context ({$connection.*}).
func referencesConnection(expr string, condition any) bool {
	return referencesContext(expr, condition, connectionRefPattern)
}

// referencesContext reports whether a condition key or its string value
// contains a closed {$...} template token matching any of the given patterns.
// Only actual template tokens are inspected, matching evaluation grammar
// (embedded templates count; malformed/unclosed "{$" text stays literal).
func referencesContext(expr string, condition any, patterns ...*regexp.Regexp) bool {
	if templateReferencesContext(expr, patterns...) {
		return true
	}
	if s, ok := condition.(string); ok {
		return templateReferencesContext(s, patterns...)
	}
	return false
}

// templateReferencesContext reports whether any closed template token in s
// matches one of the context patterns.
func templateReferencesContext(s string, patterns ...*regexp.Regexp) bool {
	for _, part := range runtime.ParseTemplate(s) {
		if !part.IsExpression() {
			continue
		}
		for _, p := range patterns {
			if p.MatchString(part.Expr) {
				return true
			}
		}
	}
	return false
}

// isFullExpression reports whether a string is exactly one runtime-expression
// token (e.g. "{$event.connectionId}") with no surrounding literal text.
func isFullExpression(s string) bool {
	parts := runtime.ParseTemplate(s)
	return len(parts) == 1 && parts[0].IsExpression()
}

// hasTemplate reports whether s contains at least one closed {$...} template
// token.
func hasTemplate(s string) bool {
	for _, part := range runtime.ParseTemplate(s) {
		if part.IsExpression() {
			return true
		}
	}
	return false
}

// connectionRefPattern matches a {$connection.*} reference anywhere in a
// condition key or value string.
var connectionRefPattern = regexp.MustCompile(`\{\$connection\.`)

// eventRefPattern matches a {$event.*} reference.
var eventRefPattern = regexp.MustCompile(`\{\$event\.`)

// nonEventContextPattern matches the HTTP/message/channel reply contexts
// ({$request.*}, {$message.*}, {$channel.*}).
var nonEventContextPattern = regexp.MustCompile(`\{\$(request|message|channel)\.`)

// MatchReferencesEvent reports whether any condition in a match references the
// event context. A match with no and no event reference is a plain reply match.
func MatchReferencesEvent(match map[string]any) bool {
	for expr, condition := range match {
		if ReferencesEvent(expr, condition) {
			return true
		}
	}
	return false
}

// MatchReferencesReplyContext reports whether any condition in a match
// references a reply context ({$request.*}/{$message.*}/{$channel.*}).
func MatchReferencesReplyContext(match map[string]any) bool {
	for expr, condition := range match {
		if ReferencesNonEventContext(expr, condition) {
			return true
		}
	}
	return false
}

// MatchMixedContext reports whether a match mixes event conditions with
// reply-path ({$request.*}/{$message.*}/{$channel.*}) conditions, which is
// rejected at load (RS.EXT.20).
func MatchMixedContext(match map[string]any) bool {
	hasEvent := false
	hasNonEvent := false
	for expr, condition := range match {
		if ReferencesEvent(expr, condition) {
			hasEvent = true
		}
		if ReferencesNonEventContext(expr, condition) {
			hasNonEvent = true
		}
	}
	return hasEvent && hasNonEvent
}

// EventIdentity extracts the identity condition from a match: the literal value
// of a "{$event.name}" condition. It returns ("", false) when the match does
// not pin an identity.
func EventIdentity(match map[string]any) (string, bool) {
	for expr, condition := range match {
		if !eventRefPattern.MatchString(expr) {
			continue
		}
		if expr != "{$event.name}" {
			continue
		}
		if s, ok := condition.(string); ok && s != "" {
			return s, true
		}
	}
	return "", false
}

// PartitionConnectionConditions splits an x-mock-match into the conditions
// that reference {$connection.*} (the per-connection recipient filter) and the
// conditions that do not (evaluated once per emission). An empty connection
// bucket means delivery broadcasts to all consumers of the channel (design D6,
// RS.EXT.24-25).
func PartitionConnectionConditions(pm ParamsMatch) (common, connection ParamsMatch) {
	common = make(ParamsMatch)
	connection = make(ParamsMatch)
	for expr, condition := range pm {
		if referencesConnection(expr, condition) {
			connection[expr] = condition
		} else {
			common[expr] = condition
		}
	}
	return common, connection
}

// MatchReferencesConnection reports whether any condition in a match references
// the connection context (so the example needs a per-connection recipient
// decision at delivery).
func MatchReferencesConnection(match map[string]any) bool {
	for expr, condition := range match {
		if referencesConnection(expr, condition) {
			return true
		}
	}
	return false
}

// equalJSON compares two JSON values for equality.
func equalJSON(a, b any) bool {
	// Handle numeric string vs number equality
	if equal, ok := numericEqual(a, b); ok {
		return equal
	}
	// Fallback to JSON equality
	aj, err := json.Marshal(a)
	if err != nil {
		return false
	}
	bj, err := json.Marshal(b)
	if err != nil {
		return false
	}
	return string(aj) == string(bj)
}

// numericEqual returns true if both values are numerically equal.
// Second return indicates if comparison was numeric (i.e., at least one is a numeric string).
func numericEqual(a, b any) (bool, bool) {
	// Convert both to float64 if possible
	var fa, fb float64
	var okA, okB bool

	if sa, ok := a.(string); ok {
		if f, err := strconv.ParseFloat(sa, 64); err == nil {
			fa = f
			okA = true
		}
	} else {
		fa, okA = asFloat64(a)
	}
	if sb, ok := b.(string); ok {
		if f, err := strconv.ParseFloat(sb, 64); err == nil {
			fb = f
			okB = true
		}
	} else {
		fb, okB = asFloat64(b)
	}
	if okA && okB {
		return fa == fb, true
	}
	return false, false
}

// asFloat64 converts numeric types to float64.
func asFloat64(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case float32:
		return float64(n), true
	default:
		return 0, false
	}
}

// matchesJSONSchema validates a value against a JSON schema.
func matchesJSONSchema(value any, schema map[string]any) (bool, error) {
	compiledSchema, err := getCachedSchema(schema)
	if err != nil {
		return false, err
	}

	valueLoader := gojsonschema.NewGoLoader(value)
	result, err := compiledSchema.Validate(valueLoader)
	if err != nil {
		return false, err
	}
	return result.Valid(), nil
}
