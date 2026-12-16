package runtime

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

/*
Scenario: Parsing string templates into literal and expression tokens
Given strings with literal text, embedded expressions, multiple expressions,
nested braces, and unmatched braces
When ParseTemplate runs
Then closed {$...} tokens are expression parts, surrounding text is literal,
and unmatched braces stay literal

Related spec scenarios: RS.EXT.50, RS.EXT.52
*/
func TestParseTemplate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want []TemplatePart
	}{
		{
			name: "plain literal",
			in:   "plain text",
			want: []TemplatePart{{Literal: "plain text"}},
		},
		{
			name: "whole expression",
			in:   "{$message.payload.kind}",
			want: []TemplatePart{{Expr: "{$message.payload.kind}"}},
		},
		{
			name: "embedded expression",
			in:   "order-{$message.payload.id}-done",
			want: []TemplatePart{
				{Literal: "order-"},
				{Expr: "{$message.payload.id}"},
				{Literal: "-done"},
			},
		},
		{
			name: "multiple expressions",
			in:   "{$request.query.a}/{$request.query.b}",
			want: []TemplatePart{
				{Expr: "{$request.query.a}"},
				{Literal: "/"},
				{Expr: "{$request.query.b}"},
			},
		},
		{
			name: "nested braces stay one token",
			in:   "{$request.{$request.nested}}",
			want: []TemplatePart{{Expr: "{$request.{$request.nested}}"}},
		},
		{
			name: "unmatched braces remain literal",
			in:   "prefix-{$request.id",
			want: []TemplatePart{{Literal: "prefix-{$request.id"}},
		},
		{
			name: "unmatched braces after valid token remain literal",
			in:   "{$request.id}-tail-{$request.other",
			want: []TemplatePart{
				{Expr: "{$request.id}"},
				{Literal: "-tail-{$request.other"},
			},
		},
		{
			name: "empty string",
			in:   "",
			want: nil,
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, ParseTemplate(tt.in))
		})
	}
}

/*
Scenario: Formatting evaluated template values as strings
Given evaluated values of string, number, boolean, object, and null types
When FormatTemplateValue runs
Then strings are returned verbatim and other values are JSON-encoded

Related spec scenarios: RS.EXT.50, RS.EXT.51
*/
func TestFormatTemplateValue(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   any
		want string
	}{
		{name: "string", in: "abc", want: "abc"},
		{name: "number", in: float64(42), want: "42"},
		{name: "boolean", in: true, want: "true"},
		{name: "object", in: map[string]any{"a": 1}, want: `{"a":1}`},
		{name: "null", in: nil, want: "null"},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := FormatTemplateValue(tt.in)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
