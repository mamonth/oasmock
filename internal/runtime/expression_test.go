package runtime

import (
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newMockDataSourceFromMap creates a MockDataSource that returns values from a map.
func newMockDataSourceFromMap(ctrl *gomock.Controller, data map[string]any) *MockDataSource {
	mock := NewMockDataSource(ctrl)
	for path, val := range data {
		mock.EXPECT().Get(path).Return(val, true).AnyTimes()
	}
	// Default expectation for any other path
	mock.EXPECT().Get(gomock.Any()).Return(nil, false).AnyTimes()
	return mock
}

/*
Scenario: Splitting escaped dot‑notation path into components
Given a dot‑separated string with optional backslash‑escaped dots
When splitEscapedPath is called
Then it returns correct components, treating backslash‑escaped dots as literal dots

Related spec scenarios: RS.EXT.17
*/
func TestSplitEscapedPath(t *testing.T) {
	t.Parallel()

	tests := []struct {
		input    string
		expected []string
	}{
		{"a.b.c", []string{"a", "b", "c"}},
		{"a\\.b.c", []string{"a.b", "c"}},
		{"a.b\\.c", []string{"a", "b.c"}},
		{"a\\.b\\.c", []string{"a.b.c"}},
		{"", []string{}},
		{"simple", []string{"simple"}},
		{"a\\.b\\.c.d.e\\.f", []string{"a.b.c", "d", "e.f"}},
		{"\\..\\.", []string{".", "."}}, // edge case
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.input, func(t *testing.T) {
			t.Parallel()
			result := splitEscapedPath(tt.input)
			assert.Equal(t, tt.expected, result, "splitEscapedPath(%q)", tt.input)
		})
	}
}

/*
Scenario: Getting values from request source by dot‑notation path
Given a request source with path, query, header, body, and cookie data
When Get is called with a dot‑notation path
Then it returns the appropriate value and found flag, handling nested structures and missing keys

Related spec scenarios: RS.MSC.13, RS.MSC.14, RS.MSC.15, RS.MSC.16, RS.MSC.17
*/
func TestRequestSourceGet(t *testing.T) {
	t.Parallel()

	src := &RequestSource{
		PathParams: map[string]string{
			"id":   "123",
			"name": "test",
		},
		QueryParams: map[string][]string{
			"page":  {"1"},
			"sort":  {"name", "desc"},
			"empty": {},
		},
		Headers: map[string][]string{
			"content-type": {"application/json"},
			"x-custom":     {"value1", "value2"},
		},
		Body: map[string]any{
			"user": map[string]any{
				"name": "Alice",
				"age":  30,
			},
		},
		Cookies: map[string]string{
			"session": "abc123",
			"token":   "xyz",
		},
	}

	tests := []struct {
		path     string
		expected any
		found    bool
	}{
		{"path.id", "123", true},
		{"path.name", "test", true},
		{"path.missing", nil, false},
		{"query.page", "1", true},
		{"query.sort", []string{"name", "desc"}, true},
		{"query.empty", nil, false},
		{"header.content-type", "application/json", true},
		{"header.X-Custom", []string{"value1", "value2"}, true},
		{"body.user.name", "Alice", true},
		{"body.user.age", 30, true},
		{"body.user.missing", nil, false},
		{"cookie.session", "abc123", true},
		{"cookie.token", "xyz", true},
		// Escaped dot
		{"cookie.dot\\.key", nil, false}, // no such cookie
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.path, func(t *testing.T) {
			t.Parallel()
			val, found := src.Get(tt.path)
			assert.Equal(t, tt.found, found, "Get(%q) found mismatch", tt.path)
			if tt.found {
				assert.Equal(t, tt.expected, val, "Get(%q) value mismatch", tt.path)
			}
		})
	}
}

/*
Scenario: Evaluating expression templates with multiple data sources
Given an evaluator with request, state, and environment sources
When Evaluate is called with expression containing variables and modifiers
Then it returns evaluated result or error for invalid expressions

Related spec scenarios: RS.MSC.13, RS.MSC.14, RS.MSC.15, RS.MSC.16, RS.MSC.17, RS.MSC.18, RS.MSC.19, RS.EXT.14, RS.EXT.15, RS.EXT.16
*/
func TestEvaluator(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	eval := NewEvaluator()

	// Setup mock request source
	reqSrc := newMockDataSourceFromMap(ctrl, map[string]any{
		"path.userId":    "42",
		"query.mode":     "test",
		"header.accept":  "application/json",
		"body.data":      "value",
		"cookie.session": "s123",
	})
	eval.AddSource("request", reqSrc)

	// Setup mock state source
	stateSrc := newMockDataSourceFromMap(ctrl, map[string]any{
		"counter":           5,
		"user.profile.name": "Bob",
		"user.profile":      map[string]any{"name": "Bob"},
	})
	eval.AddSource("state", stateSrc)

	// Setup mock env source
	envSrc := newMockDataSourceFromMap(ctrl, map[string]any{
		"PORT": "8080",
		"MODE": "development",
	})
	eval.AddSource("env", envSrc)

	tests := []struct {
		expr     string
		expected any
		wantErr  bool
	}{
		// Basic expressions
		{"{$request.path.userId}", "42", false},
		{"{$request.query.mode}", "test", false},
		{"{$request.header.accept}", "application/json", false},
		{"{$request.body.data}", "value", false},
		{"{$request.cookie.session}", "s123", false},
		{"{$state.counter}", 5, false},
		{"{$env.PORT}", "8080", false},
		// Nested path
		{"{$state.user.profile.name}", "Bob", false},
		// Modifiers
		{"{$request.path.missing|default:unknown}", "unknown", false},
		{"{$state.user.profile.name|default:anonymous}", "Bob", false}, // value exists, default ignored
		{"{$state.user.profile|getByPath:name}", "Bob", false},
		// A value-independent modifier still works on a missing base.
		{"{$state.someObject|toJWT}", "[JWT stub]", false},
		// A present base with an absent sub-path is still an error.
		{"{$state.user.profile|getByPath:missing}", nil, true},
		// Errors
		{"invalid", nil, true},
		{"{$missing.source}", nil, true},
		// Missing path returns nil, not error
		{"{$request.missing}", nil, false},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.expr, func(t *testing.T) {
			t.Parallel()
			result, err := eval.Evaluate(tt.expr)
			if tt.wantErr {
				require.Error(t, err, "Evaluate(%q) expected error", tt.expr)
				return
			}
			require.NoError(t, err, "Evaluate(%q) unexpected error", tt.expr)
			assert.Equal(t, tt.expected, result, "Evaluate(%q)", tt.expr)
		})
	}
}

// newNestedEval builds an evaluator with request and state sources for nested
// dynamic-path tests.
func newNestedEval() Evaluator {
	e := NewEvaluator()
	e.AddSource(SourceRequest, &RequestSource{
		PathParams:  map[string]string{"accountId": "account-1", "dotted": "a.b", "src": "orders", "field": "name"},
		QueryParams: map[string][]string{"id": {"account-1"}},
	})
	e.AddSource(SourceState, &StateSource{Data: map[string]any{
		"orders": map[string]any{"account-1": []any{"x"}, "a.b": "dotted-value"},
		"byId":   map[string]any{"account-1": "found"},
		"obj":    map[string]any{"k": "v"},
		"name":   "nested-name",
		"key":    "account-1",
	}})
	return e
}

/*
Scenario: Reading state through a nested dynamic path
Given request and state sources
When an expression nests {$...} inside its path, an id contains a dot, a nested value is absent, or the nested expression returns an object
Then the nested value addresses one escaped path segment, missing resolves to null, and an object cannot be a path segment

Related spec scenarios: RS.MSC.61, RS.MSC.62
*/
func TestEvaluateNestedDynamicPaths(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		expr    string
		want    any
		wantNil bool
		wantErr bool
	}{
		{name: "nested state path", expr: `{$state.orders.{$request.path.accountId}}`, want: []any{"x"}},
		{name: "nested query value", expr: `{$state.orders.{$request.query.id}}`, want: []any{"x"}},
		{name: "nested state value selects a segment", expr: `{$state.orders.{$state.key}}`, want: []any{"x"}},
		{name: "nested value containing a dot", expr: `{$state.orders.{$request.path.dotted}}`, want: "dotted-value"},
		{name: "nested selects the source path", expr: `{$state.{$request.path.src}.account-1}`, want: []any{"x"}},
		{name: "nested value resolves nothing", expr: `{$state.orders.{$request.query.absent}}`, wantNil: true},
		{name: "nested value yields absent path", expr: `{$state.orders.{$request.path.unknown}}`, wantNil: true},
		{name: "missing nested with getByPath modifier resolves to null", expr: `{$state.orders.{$request.query.absent}|getByPath:x}`, wantNil: true},
		{name: "missing source with getByPath modifier resolves to null", expr: `{$state.missing|getByPath:x}`, wantNil: true},
		{name: "nested inside a modifier argument", expr: `{$state.byId|getByPath:{$request.path.accountId}}`, want: "found"},
		{name: "object cannot be a path segment", expr: `{$state.orders.{$state.obj}}`, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := newNestedEval().Evaluate(tt.expr)
			if tt.wantErr {
				require.Error(t, err, "Evaluate(%q)", tt.expr)
				return
			}
			require.NoError(t, err, "Evaluate(%q)", tt.expr)
			if tt.wantNil {
				assert.Nil(t, got, "Evaluate(%q) should resolve to nil", tt.expr)
				return
			}
			assert.Equal(t, tt.want, got, "Evaluate(%q)", tt.expr)
		})
	}
}

/*
Scenario: Rejecting malformed and over-deep nested expressions
Given an evaluator
When an expression has an unbalanced nested brace or nesting exceeds the depth guard
Then Evaluate returns an error instead of panicking

Related spec scenarios: RS.MSC.61
*/
func TestEvaluateNestedErrors(t *testing.T) {
	t.Parallel()

	eval := newNestedEval()

	_, err := eval.Evaluate(`{$state.orders.{$request.path.accountId}`)
	require.Error(t, err, "unbalanced nested braces must error")

	_, err = eval.Evaluate(`{$state.orders`)
	require.Error(t, err, "missing closing brace must error")

	guarded := eval.(*evaluator)
	_, err = guarded.evaluate("{$request.path.accountId}", maxExpressionDepth+1)
	require.Error(t, err, "depth guard must stop runaway nesting")
}

// newAddEval builds an evaluator with numeric and non-numeric state fixtures.
func newAddEval() Evaluator {
	e := NewEvaluator()
	e.AddSource(SourceState, &StateSource{Data: map[string]any{
		"seq": 41.0,
		"depth": map[string]any{
			"TONUSDT": map[string]any{"lastUpdateId": 1000.0},
		},
		"numericString": "100",
		"badString":     "abc",
		"boolValue":     true,
		"objectValue":   map[string]any{"a": 1.0},
	}})
	return e
}

/*
Scenario: Adding numeric values with the add modifier
Given state holding numeric and numeric-string values
When expressions use add with positive, negative, decimal, exponent, and whitespace arguments
Then the result is the JSON number base plus argument

Related spec scenarios: RS.EXT.63, RS.EXT.64, RS.EXT.65, RS.EXT.66
*/
func TestEvaluatorAddModifier(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		expr string
		want float64
	}{
		{name: "positive integer", expr: "{$state.seq|add:1}", want: 42},
		{name: "negative integer", expr: "{$state.depth.TONUSDT.lastUpdateId|add:-1}", want: 999},
		{name: "signed decimal", expr: "{$state.seq|add:-1.5}", want: 39.5},
		{name: "exponent notation", expr: "{$state.seq|add:1e2}", want: 141},
		{name: "surrounding whitespace", expr: "{$state.seq|add: 2}", want: 43},
		{name: "numeric string base", expr: "{$state.numericString|add:2.5}", want: 102.5},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := newAddEval().Evaluate(tt.expr)
			require.NoError(t, err, "Evaluate(%q)", tt.expr)
			assert.Equal(t, tt.want, got, "Evaluate(%q)", tt.expr)
		})
	}
}

/*
Scenario: Rejecting invalid add modifier bases and arguments
Given an evaluator with missing and non-numeric bases
When add is evaluated with a missing/non-numeric base or an invalid/non-finite argument
Then evaluation returns an error

Related spec scenarios: RS.EXT.67, RS.EXT.68
*/
func TestEvaluatorAddModifierErrors(t *testing.T) {
	t.Parallel()

	exprs := []string{
		"{$state.missing|add:1}",
		"{$state.badString|add:1}",
		"{$state.boolValue|add:1}",
		"{$state.objectValue|add:1}",
		"{$state.seq|add:}",
		"{$state.seq|add:abc}",
		"{$state.seq|add:NaN}",
		"{$state.seq|add:Inf}",
		"{$state.seq|add:-Inf}",
	}

	for _, expr := range exprs {
		t.Run(expr, func(t *testing.T) {
			t.Parallel()
			_, err := newAddEval().Evaluate(expr)
			require.Error(t, err, "Evaluate(%q) should return an error", expr)
		})
	}
}
