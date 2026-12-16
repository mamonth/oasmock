package extensions

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

/*
Scenario: Delay values accept duration strings and round to milliseconds
Given delay values expressed as Go duration strings or integer milliseconds
When they are parsed
Then valid values resolve to rounded whole milliseconds

Related spec scenarios: RS.EXT.47, RS.EXT.48, RS.EXT.50
*/
func TestParseDelay_DurationStringsAndRounding(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		value any
		want  int
	}{
		{name: "milliseconds string", value: "1500ms", want: 1500},
		{name: "seconds string", value: "2s", want: 2000},
		{name: "minutes string", value: "1m", want: 60000},
		{name: "rounds up fractional milliseconds", value: "1.6ms", want: 2},
		{name: "rounds down fractional milliseconds", value: "0.4ms", want: 0},
		{name: "integer number ms", value: float64(150), want: 150},
		{name: "integer type ms", value: 200, want: 200},
		{name: "zero", value: 0, want: 0},
		{name: "zero duration", value: "0ms", want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := ParseDelay(tt.value)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}

	ev := NewExampleValue(map[string]any{}, nil, map[string]any{"x-mock-delay": "2s"})
	got, ok, err := ValueDelay(ev)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, 2000, got)

	zeroEv := NewExampleValue(map[string]any{}, nil, map[string]any{"x-mock-delay": 0})
	got, ok, err = ValueDelay(zeroEv)
	require.NoError(t, err)
	require.True(t, ok, "explicit zero must be reported as present")
	assert.Zero(t, got)

	absentEv := NewExampleValue(map[string]any{}, nil, map[string]any{})
	_, ok, err = ValueDelay(absentEv)
	require.NoError(t, err)
	assert.False(t, ok)
}

/*
Scenario: Invalid delay values are rejected
Given negative, fractional-number, unparseable, or over-bound delay values
When ParseDelay is called
Then it returns a clear error

Related spec scenarios: RS.EXT.49, RS.MAPI.82
*/
func TestParseDelay_InvalidRejected(t *testing.T) {
	t.Parallel()

	for _, value := range []any{-1, float64(1.5), "soon", "-5s", "25h", 86400001, true} {
		_, err := ParseDelay(value)
		require.Error(t, err, "value=%v", value)
	}
}

/*
Scenario: Drop extension accepts reset/close and rejects invalid values
Given examples declaring valid, absent, unknown, or non-string x-mock-drop
When ValueDrop is called
Then reset/close parse, absence is reported, and invalid values error

Related spec scenarios: RS.EXT.51, RS.EXT.52
*/
func TestValueDrop_ValidAndInvalid(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		raw  any
		want DropMode
	}{
		{raw: "reset", want: DropReset},
		{raw: "close", want: DropClose},
	} {
		ev := NewExampleValue(map[string]any{}, nil, map[string]any{"x-mock-drop": tc.raw})
		got, present, err := ValueDrop(ev)
		require.NoError(t, err)
		assert.True(t, present)
		assert.Equal(t, tc.want, got)
	}

	ev := NewExampleValue(map[string]any{}, nil, map[string]any{})
	_, present, err := ValueDrop(ev)
	require.NoError(t, err)
	assert.False(t, present)

	for _, raw := range []any{"hang", "abort", 5} {
		bad := NewExampleValue(map[string]any{}, nil, map[string]any{"x-mock-drop": raw})
		_, present, err := ValueDrop(bad)
		require.Error(t, err, "raw=%v", raw)
		assert.True(t, present)
	}
}

/*
Scenario: Drop is allowed only on reply examples
Given event-driven and periodic examples declaring x-mock-drop
When ClassifyTrigger is called
Then the example is rejected as an emission drop declaration

Related spec scenarios: RS.EXT.53, RS.EXT.54
*/
func TestClassifyTrigger_DropOnEmissionRejected(t *testing.T) {
	t.Parallel()

	events := []map[string]any{
		{
			"x-mock-match": map[string]any{"{$event.name}": "connect"},
			"x-mock-drop":  "reset",
		},
		{
			"x-mock-interval": float64(1000),
			"x-mock-drop":     "close",
		},
	}
	for _, ext := range events {
		ev := NewExampleValue(map[string]any{}, nil, ext)
		_, err := ClassifyTrigger(ev)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "x-mock-drop")
	}

	reply := NewExampleValue(map[string]any{}, nil, map[string]any{
		"x-mock-delay": "150ms",
		"x-mock-drop":  "reset",
	})
	trig, err := ClassifyTrigger(reply)
	require.NoError(t, err)
	assert.Equal(t, TriggerReply, trig.Kind)
	assert.Equal(t, DropReset, trig.Drop)
	assert.Equal(t, 150, trig.Delay)
	assert.True(t, trig.HasDelay)
}

/*
Scenario: Duration strings and drop are validated for OpenAPI examples at load
Given OpenAPI example extensions with valid duration/drop or invalid values
When ValidateExampleTimingAndDrop runs
Then valid values pass and invalid values return a clear error

Related spec scenarios: RS.EXT.47, RS.EXT.49, RS.EXT.51, RS.EXT.52
*/
func TestValidateExampleTimingAndDrop(t *testing.T) {
	t.Parallel()

	valid := NewExampleValue(map[string]any{}, nil, map[string]any{
		"x-mock-delay": "1500ms",
		"x-mock-drop":  "close",
	})
	require.NoError(t, ValidateExampleTimingAndDrop(valid))

	badDelay := NewExampleValue(map[string]any{}, nil, map[string]any{"x-mock-delay": "soon"})
	require.Error(t, ValidateExampleTimingAndDrop(badDelay))

	badDrop := NewExampleValue(map[string]any{}, nil, map[string]any{"x-mock-drop": "hang"})
	require.Error(t, ValidateExampleTimingAndDrop(badDrop))
}
