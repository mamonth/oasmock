package runtime

//go:generate mockgen -destination=../../mock/runtime/expression_mock.go -package=mock_runtime . DataSource,Evaluator
//go:generate mockgen -destination=expression_mock_test.go -package=runtime . DataSource,Evaluator

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/mamonth/oasmock/internal/statepath"
)

// Data source names used in runtime expressions (e.g. {$request.path.id}).
// They are the single source of truth for the scriptable expression namespaces;
// the server registers sources with these names and the evaluator resolves them.
const (
	SourceRequest    = "request"
	SourceState      = "state"
	SourceEnv        = "env"
	SourceEvent      = "event"
	SourceConnection = "connection"
	SourceMessage    = "message"
	SourceChannel    = "channel"
)

// splitEscapedPath splits a path by dots, respecting escaped dots (\.).
// Returns the parts with escapes removed. It delegates to the shared statepath
// rules so reads resolve exactly what writes store.
func splitEscapedPath(path string) []string {
	return statepath.Split(path)
}

// getNested retrieves a value from a nested map using path parts.
func getNested(obj any, parts []string) (any, bool) {
	return statepath.GetParts(obj, parts)
}

// DataSource represents a source of data for runtime expressions.
type DataSource interface {
	// Get retrieves a value from the data source by path.
	// Path is a dot-separated string (e.g., "path.id", "query.page").
	// Returns the value and true if found, nil and false otherwise.
	Get(path string) (any, bool)
}

// RequestSource provides access to request data.
type RequestSource struct {
	PathParams  map[string]string
	QueryParams map[string][]string
	Headers     map[string][]string
	Body        any
	Cookies     map[string]string
}

func (r *RequestSource) Get(path string) (any, bool) {
	parts := splitEscapedPath(path)
	if len(parts) < 2 {
		return nil, false
	}

	category := parts[0]
	// Re-join remaining parts with dots for the key (if there were escaped dots)
	key := strings.Join(parts[1:], ".")

	switch category {
	case "path":
		return stringLookup(r.PathParams, key)
	case "query":
		return sliceLookup(r.QueryParams, key)
	case "header":
		return sliceLookup(r.Headers, strings.ToLower(key))
	case "body":
		return nestedLookup(r.Body, parts[1:])
	case "cookie":
		return stringLookup(r.Cookies, key)
	}

	return nil, false
}

// stringLookup returns the value of a flat map entry.
func stringLookup(m map[string]string, key string) (any, bool) {
	val, ok := m[key]
	return val, ok
}

// sliceLookup returns a single value when a key has one entry and the full
// slice when it has several.
func sliceLookup(m map[string][]string, key string) (any, bool) {
	vals, ok := m[key]
	if !ok || len(vals) == 0 {
		return nil, false
	}
	if len(vals) == 1 {
		return vals[0], true
	}
	return vals, true
}

// nestedLookup traverses a nested body value by path parts.
func nestedLookup(obj any, parts []string) (any, bool) {
	if obj == nil || len(parts) == 0 {
		return nil, false
	}
	return getNested(obj, parts)
}

// StateSource provides access to server state.
type StateSource struct {
	Data map[string]any
}

func (s *StateSource) Get(path string) (any, bool) {
	return statepath.Get(s.Data, path)
}

// ConnectionSource provides access to a consumer connection's context via
// {$connection.*} for per-connection recipient matching (RS.EXT.27). Metadata
// is captured at upgrade time.
type ConnectionSource struct {
	ID      string
	Channel string
	Query   map[string][]string
	Headers map[string][]string
	// Path is the concrete upgrade path of a SignalR connection, including
	// any path-parameter values (e.g. a per-account {accountId} segment), for
	// per-account recipient matching (RS.SHR.26).
	Path string
}

func (c *ConnectionSource) Get(path string) (any, bool) {
	parts := splitEscapedPath(path)
	if len(parts) == 0 {
		return nil, false
	}
	switch parts[0] {
	case "id":
		if c.ID == "" {
			return nil, false
		}
		return c.ID, true
	case "channel":
		if c.Channel == "" {
			return nil, false
		}
		return c.Channel, true
	case "path":
		if c.Path == "" {
			return nil, false
		}
		return c.Path, true
	case "query":
		return multiValueLookup(c.Query, parts[1:])
	case "header":
		return multiValueHeaderLookup(c.Headers, parts[1:])
	}
	return nil, false
}

// multiValueHeaderLookup resolves a lower-cased connection header lookup.
func multiValueHeaderLookup(m map[string][]string, keys []string) (any, bool) {
	if len(keys) != 1 {
		return nil, false
	}
	return multiValueLookup(m, []string{strings.ToLower(keys[0])})
}

// multiValueLookup returns a single value when a key has one entry, the
// full slice when it has several, and false when the key or category is
// absent.
func multiValueLookup(m map[string][]string, keys []string) (any, bool) {
	if len(keys) != 1 {
		return nil, false
	}
	vals, ok := m[keys[0]]
	if !ok || len(vals) == 0 {
		return nil, false
	}
	if len(vals) == 1 {
		return vals[0], true
	}
	return vals, true
}

// EnvSource provides access to environment variables.
type EnvSource struct {
	Env map[string]string
}

// EventSource provides access to the payload of the currently fired event via
// {$event.*} (design D3). Name is the event identity (named-event name or
// built-in kind); Data is the event payload. name and data are reserved
// accessor names: {$event.name} returns the identity, {$event.data} the whole
// payload, and any other path resolves within the payload fields.
type EventSource struct {
	Name string
	Data map[string]any
}

func (e *EventSource) Get(path string) (any, bool) {
	switch path {
	case "name":
		return e.Name, e.Name != ""
	case "data":
		return e.Data, e.Data != nil
	default:
		return getMapNested(e.Data, path)
	}
}

// MessageSource provides access to an AsyncAPI message via {$message.*}
// (payload and headers) (RS.ATM.1, RS.ATM.5).
type MessageSource struct {
	Payload any
	Headers map[string]string
}

func (m *MessageSource) Get(path string) (any, bool) {
	parts := splitEscapedPath(path)
	if len(parts) < 2 {
		return nil, false
	}
	switch parts[0] {
	case "payload":
		if len(parts) == 2 {
			obj, ok := m.Payload.(map[string]any)
			if !ok {
				return nil, false
			}
			v, ok := obj[parts[1]]
			return v, ok
		}
		return getNested(m.Payload, parts[1:])
	case "headers":
		if len(parts) == 2 {
			if v, ok := m.Headers[parts[1]]; ok {
				return v, true
			}
			v, ok := m.Headers[strings.ToLower(parts[1])]
			return v, ok
		}
	}
	return nil, false
}

// ChannelSource provides access to channel address parameters via
// {$channel.*} (RS.ATM.3).
type ChannelSource struct {
	Params map[string]string
}

func (c *ChannelSource) Get(path string) (any, bool) {
	parts := splitEscapedPath(path)
	if len(parts) != 1 {
		return nil, false
	}
	v, ok := c.Params[parts[0]]
	return v, ok
}

// getMapNested retrieves a value from a flat or nested map by dot path.
func getMapNested(data map[string]any, path string) (any, bool) {
	return statepath.Get(data, path)
}

func (e *EnvSource) Get(path string) (any, bool) {
	// Environment variables are flat
	parts := splitEscapedPath(path)
	if len(parts) != 1 {
		return nil, false
	}
	key := parts[0]
	if val, ok := e.Env[key]; ok {
		return val, true
	}
	return nil, false
}

// Evaluator evaluates runtime expressions using available data sources.
type Evaluator interface {
	AddSource(name string, source DataSource)
	Evaluate(expr string) (any, error)
}

// evaluator implements the Evaluator interface.
type evaluator struct {
	sources map[string]DataSource
}

func NewEvaluator() Evaluator {
	return &evaluator{
		sources: make(map[string]DataSource),
	}
}

// AddSource registers a data source with a name (e.g., "request", "state", "env").
func (e *evaluator) AddSource(name string, source DataSource) {
	e.sources[name] = source
}

// maxExpressionDepth bounds nested {$...} recursion so a pathological
// expression cannot overflow the stack.
const maxExpressionDepth = 16

// Evaluate evaluates a runtime expression like "{$request.path.id}".
// Nested {$...} sub-expressions inside the path are resolved first, so a value
// derived at runtime can address a state entry (e.g.
// {$state.orders.{$request.path.accountId}}). It then branches on the
// expression grammar: format, modifier, source lookup, missing-path defaulting
// and modifier dispatch.
func (e *evaluator) Evaluate(expr string) (any, error) {
	return e.evaluate(expr, 0)
}

//nolint:gocyclo // expression-grammar branches
func (e *evaluator) evaluate(expr string, depth int) (any, error) {
	if depth > maxExpressionDepth {
		return nil, fmt.Errorf("expression nesting exceeds maximum depth of %d", maxExpressionDepth)
	}
	if !strings.HasPrefix(expr, "{$") || !strings.HasSuffix(expr, "}") {
		return nil, fmt.Errorf("invalid expression format: %s", expr)
	}

	// Extract inner expression: {$request.path.id} -> request.path.id
	inner := strings.TrimSuffix(strings.TrimPrefix(expr, "{$"), "}")

	// Resolve nested {$...} sub-expressions before splitting the modifier so a
	// nested expression also works inside a modifier argument.
	inner, missing, err := e.resolveNested(inner, depth)
	if err != nil {
		return nil, err
	}

	// Check for modifier
	var modifier string
	if before, after, found := strings.Cut(inner, "|"); found {
		modifier = strings.TrimSpace(after)
		inner = strings.TrimSpace(before)
	}

	// Parse source and path
	parts := strings.SplitN(inner, ".", 2)
	if len(parts) != 2 {
		return nil, fmt.Errorf("invalid expression syntax: %s", inner)
	}

	sourceName := parts[0]
	path := parts[1]

	source, ok := e.sources[sourceName]
	if !ok {
		return nil, fmt.Errorf("unknown data source: %s", sourceName)
	}

	// A nested expression that resolved to nothing makes the whole path
	// unresolved: apply the missing-path behavior rather than reading a
	// half-built path.
	if missing {
		return e.missingValue(modifier)
	}

	value, found := source.Get(path)
	if !found {
		return e.missingValue(modifier)
	}

	// Apply modifier if any
	if modifier != "" {
		return e.applyModifier(value, modifier)
	}

	return value, nil
}

// missingValue applies the not-found behavior: a default modifier wins, any
// other modifier is applied to nil (so value-independent modifiers such as
// toJWT still work, and getByPath resolves to nil), and otherwise the result is
// nil (not an error) so the request is not failed.
func (e *evaluator) missingValue(modifier string) (any, error) {
	if strings.HasPrefix(modifier, "default:") {
		return strings.TrimPrefix(modifier, "default:"), nil
	}
	if modifier != "" {
		return e.applyModifier(nil, modifier)
	}
	return nil, nil
}

// resolveNested replaces every nested {$...} sub-expression in inner with its
// resolved, path-escaped value. It reports missing=true when any nested
// expression resolved to nothing.
func (e *evaluator) resolveNested(inner string, depth int) (resolved string, missing bool, err error) {
	if !strings.Contains(inner, "{$") {
		return inner, false, nil
	}

	var b strings.Builder
	for i := 0; i < len(inner); {
		rel := strings.Index(inner[i:], "{$")
		if rel == -1 {
			b.WriteString(inner[i:])
			break
		}
		start := i + rel
		b.WriteString(inner[i:start])

		end, ok := matchBraces(inner, start)
		if !ok {
			return "", false, fmt.Errorf("invalid expression syntax: %s", inner)
		}

		value, evalErr := e.evaluate(inner[start:end+1], depth+1)
		if evalErr != nil {
			return "", false, evalErr
		}
		segment, nestedMissing, segErr := pathSegment(value)
		if segErr != nil {
			return "", false, segErr
		}
		if nestedMissing {
			missing = true
		}
		b.WriteString(segment)
		i = end + 1
	}
	return b.String(), missing, nil
}

// matchBraces returns the index of the '}' matching the '{$' at start,
// counting nested '{$' delimiters.
func matchBraces(s string, start int) (int, bool) {
	depth := 0
	for j := start; j < len(s); j++ {
		if s[j] == '{' && j+1 < len(s) && s[j+1] == '$' {
			depth++
			j++
			continue
		}
		if s[j] == '}' {
			depth--
			if depth == 0 {
				return j, true
			}
		}
	}
	return -1, false
}

// pathSegment converts a resolved nested value into a single path segment.
// It delegates to the shared rule so reads and state-key writes agree.
func pathSegment(value any) (segment string, missing bool, err error) {
	return statepath.Segment(value)
}

func (e *evaluator) applyModifier(value any, modifier string) (any, error) {
	// Check for modifier with argument (e.g., "default:value", "getByPath:path")
	if name, arg, found := strings.Cut(modifier, ":"); found {
		switch name {
		case "default":
			// Should have been handled earlier when value not found
			// If we reach here, value exists, so return it
			return value, nil
		case "getByPath":
			// A missing base cannot be navigated; resolve to nil rather than
			// failing the request (RS.MSC.62).
			if value == nil {
				return nil, nil
			}
			// value should be an object (map), arg is a dot-separated path
			pathParts := splitEscapedPath(arg)
			if len(pathParts) == 0 {
				return nil, fmt.Errorf("empty path for getByPath modifier")
			}
			result, ok := getNested(value, pathParts)
			if !ok {
				return nil, fmt.Errorf("path %s not found in object", arg)
			}
			return result, nil
		case "add":
			return applyAddModifier(value, arg)
		default:
			return nil, fmt.Errorf("unknown modifier: %s", name)
		}
	}

	// Modifier without argument
	switch modifier {
	case "toJWT":
		// Stub implementation
		return "[JWT stub]", nil
	default:
		return nil, fmt.Errorf("unknown modifier: %s", modifier)
	}
}

// applyAddModifier coerces a numeric or numeric-string base and adds a finite
// numeric literal argument (RS.EXT.63-68). Non-finite values are rejected so
// the result remains JSON-serializable.
func applyAddModifier(base any, rawArg string) (float64, error) {
	argText := strings.TrimSpace(rawArg)
	if argText == "" {
		return 0, fmt.Errorf("add modifier requires a numeric argument")
	}
	arg, err := strconv.ParseFloat(argText, 64)
	if err != nil {
		return 0, fmt.Errorf("add modifier argument is not a number: %s", rawArg)
	}
	if !isFiniteAddNumber(arg) {
		return 0, fmt.Errorf("add modifier argument must be finite: %s", rawArg)
	}
	baseNum, err := coerceAddBase(base)
	if err != nil {
		return 0, err
	}
	result := baseNum + arg
	if !isFiniteAddNumber(result) {
		return 0, fmt.Errorf("add modifier result is not a finite number")
	}
	return result, nil
}

// coerceAddBase converts a JSON-number or numeric-string base to float64.
func coerceAddBase(base any) (float64, error) {
	var num float64
	switch v := base.(type) {
	case float64:
		num = v
	case float32:
		num = float64(v)
	case int:
		num = float64(v)
	case int64:
		num = float64(v)
	case string:
		parsed, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return 0, fmt.Errorf("add modifier base is not numeric: %s", v)
		}
		num = parsed
	default:
		return 0, fmt.Errorf("add modifier base must be numeric, got %T", base)
	}
	if !isFiniteAddNumber(num) {
		return 0, fmt.Errorf("add modifier base must be finite")
	}
	return num, nil
}

func isFiniteAddNumber(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}
