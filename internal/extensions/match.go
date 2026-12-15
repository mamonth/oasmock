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
//nolint:gocyclo // per-condition grammar branches (pre-eval, eval, compare)
func EvaluateParamsMatch(pm ParamsMatch, eval runtime.Evaluator, verbose ...bool) (bool, error) {
	keepVerbose := len(verbose) > 0 && verbose[0]
	for expr, condition := range pm {
		// Pre-evaluate a condition value that is itself a full runtime
		// expression for every context (design D11): a condition like
		// '{$connection.id}': '{$event.connectionId}' compares resolved values,
		// and a reply condition "type": "{$message.payload.type}" compares the
		// evaluated payload value rather than the literal expression text.
		if str, ok := condition.(string); ok && isFullExpression(str) {
			resolved, err := eval.Evaluate(str)
			if err != nil || resolved == nil {
				logMatchEvalFailure(keepVerbose, "EvaluateParamsMatch: condition expression evaluation failed", "expr", expr, "condition", str, "err", err)
				return false, nil
			}
			condition = resolved
		}

		// Evaluate the runtime expression
		value, err := eval.Evaluate(expr)
		if err != nil || value == nil {
			// An unavailable source or missing path fails closed (RS.EXT.29).
			logMatchEvalFailure(keepVerbose, "EvaluateParamsMatch: expression evaluation failed", "expr", expr, "value", value, "err", err)
			return false, nil
		}
		slog.Debug("EvaluateParamsMatch: expression evaluated", "expr", expr, "value", value, "condition", condition)

		// Check condition based on its type
		switch cond := condition.(type) {
		case map[string]any:
			// JSON schema condition
			matched, err := matchesJSONSchema(value, cond)
			if err != nil {
				return false, fmt.Errorf("schema validation error for %q: %w", expr, err)
			}
			if !matched {
				return false, nil
			}
		default:
			// Literal equality (JSON types)
			if !equalJSON(value, cond) {
				return false, nil
			}
		}
	}
	return true, nil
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

// referencesContext reports whether a condition key or its string value matches
// any of the given context-reference patterns.
func referencesContext(expr string, condition any, patterns ...*regexp.Regexp) bool {
	s, _ := condition.(string)
	for _, p := range patterns {
		if p.MatchString(expr) || p.MatchString(s) {
			return true
		}
	}
	return false
}

// isFullExpression reports whether a string is a single complete runtime
// expression (e.g. "{$event.connectionId}").
func isFullExpression(s string) bool {
	return strings.HasPrefix(s, "{$") && strings.HasSuffix(s, "}") && strings.Count(s, "{$") == 1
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
