package statepath

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

/*
Scenario: Splitting dot paths with escaped literals
Given dot-separated path strings with optional backslash-escaped dots
When Split is called
Then it returns the segments with escaped dots treated as literal dots

Related spec scenarios: RS.EXT.42, RS.EXT.43, RS.MSC.61
*/
func TestSplit(t *testing.T) {
	t.Parallel()

	tests := []struct {
		input    string
		expected []string
	}{
		{"a.b.c", []string{"a", "b", "c"}},
		{`a\.b.c`, []string{"a.b", "c"}},
		{`a.b\.c`, []string{"a", "b.c"}},
		{`a\.b\.c`, []string{"a.b.c"}},
		{"", []string{}},
		{"simple", []string{"simple"}},
		{`\..\.`, []string{".", "."}},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.expected, Split(tt.input), "Split(%q)", tt.input)
		})
	}
}

/*
Scenario: Reading nested and escaped paths
Given a nested map value
When Get is called with a dotted path
Then it resolves nested keys, escaped literal dots, and fails predictably at non-map intermediates

Related spec scenarios: RS.MSC.61, RS.MSC.62
*/
func TestGet(t *testing.T) {
	t.Parallel()

	obj := map[string]any{
		"orders": map[string]any{
			"account-1": map[string]any{"total": 42.0},
		},
		"orders.account-1": "literal",
		"scalar":           1.0,
	}

	tests := []struct {
		name  string
		path  string
		want  any
		found bool
	}{
		{"nested map", "orders.account-1.total", 42.0, true},
		{"escaped literal dot", `orders\.account-1`, "literal", true},
		{"missing leaf", "orders.account-2", nil, false},
		{"non-map intermediate", "scalar.deeper", nil, false},
		{"empty path", "", nil, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, found := Get(obj, tt.path)
			assert.Equal(t, tt.found, found, "Get(%q) found", tt.path)
			if tt.found {
				assert.Equal(t, tt.want, got, "Get(%q) value", tt.path)
			}
		})
	}
}

/*
Scenario: Writing nested paths and creating intermediates
Given an empty root map
When Set is called with a dotted path and then an escaped literal-dot path
Then nested objects are created, escaped dots stay literal, and a non-map intermediate is replaced

Related spec scenarios: RS.EXT.42, RS.EXT.43
*/
func TestSet(t *testing.T) {
	t.Parallel()

	root := map[string]any{}
	Set(root, "orders.account-1", []any{"item"})
	assert.Equal(t, []any{"item"}, root["orders"].(map[string]any)["account-1"], "nested leaf created")

	Set(root, `orders\.literal`, "value")
	assert.Equal(t, "value", root["orders.literal"], "escaped dot stored as a single literal key")
	_, nested := root["orders"].(map[string]any)["literal"]
	assert.False(t, nested, "escaped dot must not create a nested segment")

	// A non-map intermediate is replaced so the write succeeds.
	root["scalar"] = 5.0
	Set(root, "scalar.deep", "x")
	assert.Equal(t, "x", root["scalar"].(map[string]any)["deep"], "non-map intermediate replaced")

	// An empty path is a no-op.
	Set(root, "", "ignored")
	assert.NotContains(t, root, "", "empty path must not write")
}

/*
Scenario: Deleting nested paths
Given a root map with nested values
When Delete is called for a nested leaf and for missing or non-map paths
Then only the leaf is removed and the operation reports success accurately

Related spec scenarios: RS.EXT.42, RS.EXT.43
*/
func TestDelete(t *testing.T) {
	t.Parallel()

	root := map[string]any{
		"orders": map[string]any{"account-1": "v", "keep": "k"},
		"scalar": 1.0,
	}

	assert.True(t, Delete(root, "orders.account-1"), "nested leaf removed")
	assert.NotContains(t, root["orders"].(map[string]any), "account-1", "leaf gone")
	assert.Contains(t, root["orders"].(map[string]any), "keep", "siblings preserved")

	assert.False(t, Delete(root, "orders.account-1"), "already deleted reports false")
	assert.False(t, Delete(root, "scalar.deep"), "non-map intermediate reports false")
	assert.False(t, Delete(root, ""), "empty path reports false")
}

/*
Scenario: Escaping a value into a single path segment
Given a string that may contain dots
When Escape is called and the result is Split
Then the escaped string round-trips to exactly one segment

Related spec scenarios: RS.MSC.61
*/
func TestEscape(t *testing.T) {
	t.Parallel()

	for _, value := range []string{"account-1", "a.b", `a\.b`, `plain\backslash`} {
		assert.Equal(t, []string{value}, Split(Escape(value)), "Escape(%q) must yield one segment", value)
	}
}

/*
Scenario: Rendering a resolved value into a single path segment
Given a runtime-resolved value of various JSON types
When Segment is called
Then strings are dot-escaped, numbers/booleans become text, nil is missing,
and objects/arrays are rejected

Related spec scenarios: RS.EXT.45, RS.MSC.61
*/
func TestSegment(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		value       any
		wantSegment string
		wantMissing bool
		wantErr     bool
	}{
		{name: "plain string", value: "account-1", wantSegment: "account-1"},
		{name: "string with dot is escaped", value: "account.1", wantSegment: `account\.1`},
		{name: "boolean", value: true, wantSegment: "true"},
		{name: "float", value: 3.5, wantSegment: "3.5"},
		{name: "integer", value: 42, wantSegment: "42"},
		{name: "nil is missing", value: nil, wantSegment: "", wantMissing: true},
		{name: "object is rejected", value: map[string]any{"a": 1.0}, wantErr: true},
		{name: "array is rejected", value: []any{1.0}, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			segment, missing, err := Segment(tt.value)
			if tt.wantErr {
				assert.Error(t, err, "Segment must reject non-segment values")
				return
			}
			assert.NoError(t, err)
			assert.Equal(t, tt.wantSegment, segment)
			assert.Equal(t, tt.wantMissing, missing)
		})
	}
}
