package extensions

import (
	"testing"

	"github.com/mamonth/oasmock/internal/runtime"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

/*
Scenario: Reply-path condition values are evaluated
Given an x-mock-match whose key references the reply context and whose value is
a full runtime expression string
When EvaluateParamsMatch runs on the reply path
Then the value expression is resolved before comparison

Related spec scenarios: RS.EXT.30, RS.ATM.28
*/
func TestEvaluateParamsMatch_ReplyConditionValueEvaluated(t *testing.T) {
	t.Parallel()

	eval := newMatchEvaluator(&runtime.RequestSource{
		QueryParams: map[string][]string{"id": {"abc"}},
	}, nil, nil, map[string]any{"token": "abc"})

	pm := ParamsMatch{"{$request.query.id}": "{$state.token}"}
	ok, err := EvaluateParamsMatch(pm, eval)
	require.NoError(t, err)
	assert.True(t, ok, "a reply-path condition value must be resolved before comparison")
}

/*
Scenario: Reply condition value expression matches message payload field
Given a reply condition whose value is {$message.payload.type} and a message
payload with type subscribe
When EvaluateParamsMatch runs
Then the condition matches using the resolved payload value

Related spec scenarios: RS.ATM.28, RS.MAPI.75
*/
func TestEvaluateParamsMatch_ReplyConditionValueMessagePayload(t *testing.T) {
	t.Parallel()

	eval := runtime.NewEvaluator()
	eval.AddSource(runtime.SourceRequest, &runtime.RequestSource{
		QueryParams: map[string][]string{"type": {"subscribe"}},
	})
	eval.AddSource(runtime.SourceMessage, &runtime.MessageSource{
		Payload: map[string]any{"type": "subscribe"},
	})
	ok, err := EvaluateParamsMatch(ParamsMatch{"{$request.query.type}": "{$message.payload.type}"}, eval)
	require.NoError(t, err)
	assert.True(t, ok, "resolved expression value subscribe must match request query value")
}

/*
Scenario: Literal strings are compared as-is on both sides of a condition
Given reply conditions using a literal key with an expression value and an
expression key with a literal value
When EvaluateParamsMatch runs
Then strings without {$...} are never interpolated or evaluated as expressions

Related spec scenarios: RS.EXT.30, RS.ATM.28, RS.MAPI.75
*/
func TestEvaluateParamsMatch_LiteralAndExpressionSides(t *testing.T) {
	t.Parallel()

	evalFor := func(payloadType string) runtime.Evaluator {
		eval := runtime.NewEvaluator()
		eval.AddSource(runtime.SourceMessage, &runtime.MessageSource{
			Payload: map[string]any{"type": payloadType},
		})
		return eval
	}

	tests := []struct {
		name    string
		payload string
		pm      ParamsMatch
		want    bool
	}{
		{name: "literal key expression value match", payload: "type", pm: ParamsMatch{"type": "{$message.payload.type}"}, want: true},
		{name: "literal key expression value mismatch", payload: "subscribe", pm: ParamsMatch{"type": "{$message.payload.type}"}, want: false},
		{name: "expression key literal value match", payload: "type", pm: ParamsMatch{"{$message.payload.type}": "type"}, want: true},
		{name: "expression key literal value subscribe", payload: "subscribe", pm: ParamsMatch{"{$message.payload.type}": "subscribe"}, want: true},
		{name: "string without braces stays literal", payload: "subscribe", pm: ParamsMatch{"{$message.payload.type}": "$message.payload.type"}, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := EvaluateParamsMatch(tt.pm, evalFor(tt.payload))
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

/*
Scenario: Event-context condition values are pre-resolved
Given an x-mock-match whose key and value both reference the event context
When EvaluateParamsMatch runs against the event context
Then the value expression is resolved before comparison

Related spec scenarios: RS.EXT.18, RS.EXT.19
*/
func TestEvaluateParamsMatch_EventContextValueResolves(t *testing.T) {
	t.Parallel()

	eval := newMatchEvaluator(nil, &runtime.EventSource{
		Name: "orderCreated",
		Data: map[string]any{"accountId": "acc-1", "expectedAccount": "acc-1"},
	}, nil, nil)

	pm := ParamsMatch{"{$event.accountId}": "{$event.expectedAccount}"}
	ok, err := EvaluateParamsMatch(pm, eval)
	require.NoError(t, err)
	assert.True(t, ok)
}

/*
Scenario: Connection-context condition values are pre-resolved
Given an x-mock-match with '{$connection.id}': '{$event.connectionId}'
When EvaluateParamsMatch runs with the matching connection and event contexts
Then the condition matches

Related spec scenarios: RS.EXT.24, RS.EXT.27
*/
func TestEvaluateParamsMatch_ConnectionValueResolves(t *testing.T) {
	t.Parallel()

	eval := newMatchEvaluator(nil, &runtime.EventSource{
		Name: "orderCreated",
		Data: map[string]any{"connectionId": "c1"},
	}, &runtime.ConnectionSource{ID: "c1"}, nil)

	pm := ParamsMatch{"{$connection.id}": "{$event.connectionId}"}
	ok, err := EvaluateParamsMatch(pm, eval)
	require.NoError(t, err)
	assert.True(t, ok)
}

/*
Scenario: Embedded templates in condition keys and values are interpolated
Given reply conditions using embedded {$...} templates on either or both sides
When EvaluateParamsMatch runs against a matching message context
Then every template token is rendered and the condition matches only when both
rendered sides are equal

Related spec scenarios: RS.EXT.50, RS.EXT.30, RS.ATM.31
*/
func TestEvaluateParamsMatch_EmbeddedTemplates(t *testing.T) {
	t.Parallel()

	eval := func() runtime.Evaluator {
		e := runtime.NewEvaluator()
		e.AddSource(runtime.SourceMessage, &runtime.MessageSource{
			Payload: map[string]any{"kind": "1", "b": "1"},
		})
		return e
	}

	tests := []struct {
		name string
		pm   ParamsMatch
		want bool
	}{
		{name: "embedded template key", pm: ParamsMatch{"pre-{$message.payload.kind}": "pre-1"}, want: true},
		{name: "embedded template value", pm: ParamsMatch{"pre-1": "pre-{$message.payload.kind}"}, want: true},
		{name: "embedded templates both sides", pm: ParamsMatch{"pre-{$message.payload.kind}": "pre-{$message.payload.b}"}, want: true},
		{name: "multiple templates in key", pm: ParamsMatch{"{$message.payload.kind}-{$message.payload.b}": "1-1"}, want: true},
		{name: "embedded template mismatch", pm: ParamsMatch{"pre-{$message.payload.kind}": "pre-2"}, want: false},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := EvaluateParamsMatch(tt.pm, eval())
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

/*
Scenario: Rendered string operands compare with exact string equality
Given string condition operands that render to numerically equal but textually
different strings, and non-string condition values
When EvaluateParamsMatch runs
Then string vs string uses exact equality, while string vs number keeps
existing numeric coercion and schema conditions keep typed keys

Related spec scenarios: RS.EXT.51, RS.ATM.31
*/
func TestEvaluateParamsMatch_StringComparisonExact(t *testing.T) {
	t.Parallel()

	eval := func() runtime.Evaluator {
		e := runtime.NewEvaluator()
		e.AddSource(runtime.SourceMessage, &runtime.MessageSource{
			Payload: map[string]any{"pad": "042", "plain": "42", "num": float64(42)},
		})
		return e
	}

	tests := []struct {
		name string
		pm   ParamsMatch
		want bool
	}{
		{name: "equal strings match", pm: ParamsMatch{"{$message.payload.plain}": "42"}, want: true},
		{name: "numeric strings are not string equal", pm: ParamsMatch{"{$message.payload.pad}": "{$message.payload.plain}"}, want: false},
		{name: "string equals number via coercion", pm: ParamsMatch{"042": float64(42)}, want: true},
		{name: "full expression key stringifies number", pm: ParamsMatch{"{$message.payload.num}": "42"}, want: true},
		{name: "string value preserves exact comparison", pm: ParamsMatch{"{$message.payload.pad}": "42"}, want: false},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := EvaluateParamsMatch(tt.pm, eval())
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

/*
Scenario: Embedded template evaluation failures fail closed
Given a condition template referencing a missing message payload path
When EvaluateParamsMatch runs
Then the condition does not match and returns no error

Related spec scenarios: RS.EXT.29, RS.EXT.50
*/
func TestEvaluateParamsMatch_EmbeddedTemplateFailureFailsClosed(t *testing.T) {
	t.Parallel()

	eval := runtime.NewEvaluator()
	eval.AddSource(runtime.SourceMessage, &runtime.MessageSource{
		Payload: map[string]any{"present": "yes"},
	})

	for _, pm := range []ParamsMatch{
		{"pre-{$message.payload.missing}": "pre-value"},
		{"pre-value": "pre-{$message.payload.missing}"},
	} {
		got, err := EvaluateParamsMatch(pm, eval)
		require.NoError(t, err)
		assert.False(t, got, "missing template source must fail closed for %v", pm)
	}
}

/*
Scenario: JSON-schema condition with an embedded-template key
Given a JSON-schema condition value whose key contains an embedded template
When EvaluateParamsMatch runs
Then the rendered key string is validated against the schema

Related spec scenarios: RS.EXT.53, RS.EXT.2
*/
func TestEvaluateParamsMatch_SchemaKeyEmbeddedTemplate(t *testing.T) {
	t.Parallel()

	eval := runtime.NewEvaluator()
	eval.AddSource(runtime.SourceMessage, &runtime.MessageSource{
		Payload: map[string]any{"kind": "abc"},
	})

	pm := ParamsMatch{
		"pre-{$message.payload.kind}": map[string]any{
			"type":    "string",
			"pattern": "^pre-abc$",
		},
	}
	got, err := EvaluateParamsMatch(pm, eval)
	require.NoError(t, err)
	assert.True(t, got)
}

/*
Scenario: Condition matching fails closed on a failing add expression
Given an x-mock-match condition containing an add expression that fails evaluation
When EvaluateParamsMatch runs
Then the condition does not match and returns no error

Related spec scenarios: RS.EXT.70
*/
func TestEvaluateParamsMatch_AddModifierFailureFailsClosed(t *testing.T) {
	t.Parallel()

	eval := runtime.NewEvaluator()
	eval.AddSource(runtime.SourceState, &runtime.StateSource{Data: map[string]any{"seq": 41.0}})

	for _, pm := range []ParamsMatch{
		{"{$state.missing|add:1}": "42"},
		{"{$state.seq|add:not-a-number}": "42"},
	} {
		got, err := EvaluateParamsMatch(pm, eval)
		require.NoError(t, err)
		assert.False(t, got, "failing add expression must fail closed for %v", pm)
	}
}
