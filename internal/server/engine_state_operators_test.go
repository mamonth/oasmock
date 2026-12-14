package server

import (
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/golang/mock/gomock"
	mock_runtime "github.com/mamonth/oasmock/mock/runtime"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

/*
Scenario: Appending to a state array
Given a state store whose target is absent, an array, or a non-array
When the append operator is applied
Then a missing target is created, array items are appended, and a non-array target is not mutated

Related spec scenarios: RS.EXT.38, RS.EXT.39, RS.EXT.44
*/
func TestHandleAppendState(t *testing.T) {
	t.Parallel()

	t.Run("creates when absent", func(t *testing.T) {
		t.Parallel()
		server, _, store, _ := newMockedServerWithGeneratedMocks(t, Config{})
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		eval := mock_runtime.NewMockEvaluator(ctrl)

		var got any
		store.EXPECT().Mutate("ns", "orders", gomock.Any()).DoAndReturn(
			func(_ string, _ string, fn func(any, bool) (any, error)) (any, error) {
				got, _ = fn(nil, false)
				return got, nil
			})

		err := server.engine.handleAppendState("ns", "orders", []any{map[string]any{"id": 1.0}}, eval)
		require.NoError(t, err)
		assert.Equal(t, []any{map[string]any{"id": 1.0}}, got, "missing target created as array")
	})

	t.Run("appends to existing array", func(t *testing.T) {
		t.Parallel()
		server, _, store, _ := newMockedServerWithGeneratedMocks(t, Config{})
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		eval := mock_runtime.NewMockEvaluator(ctrl)

		var got any
		store.EXPECT().Mutate("ns", "orders", gomock.Any()).DoAndReturn(
			func(_ string, _ string, fn func(any, bool) (any, error)) (any, error) {
				got, _ = fn([]any{map[string]any{"id": 0.0}}, true)
				return got, nil
			})

		err := server.engine.handleAppendState("ns", "orders", []any{map[string]any{"id": 1.0}}, eval)
		require.NoError(t, err)
		assert.Equal(t, []any{map[string]any{"id": 0.0}, map[string]any{"id": 1.0}}, got, "payload appended")
	})

	t.Run("non-array target is an operator error", func(t *testing.T) {
		t.Parallel()
		server, _, store, _ := newMockedServerWithGeneratedMocks(t, Config{})
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		eval := mock_runtime.NewMockEvaluator(ctrl)

		store.EXPECT().Mutate("ns", "orders", gomock.Any()).DoAndReturn(
			func(_ string, _ string, fn func(any, bool) (any, error)) (any, error) {
				return fn("scalar", true)
			})

		err := server.engine.handleAppendState("ns", "orders", []any{1.0}, eval)
		require.Error(t, err, "append to non-array errors")
	})

	t.Run("explicit null target is an operator error", func(t *testing.T) {
		t.Parallel()
		server, _, store, _ := newMockedServerWithGeneratedMocks(t, Config{})
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		eval := mock_runtime.NewMockEvaluator(ctrl)

		store.EXPECT().Mutate("ns", "orders", gomock.Any()).DoAndReturn(
			func(_ string, _ string, fn func(any, bool) (any, error)) (any, error) {
				return fn(nil, true)
			})

		err := server.engine.handleAppendState("ns", "orders", []any{1.0}, eval)
		require.Error(t, err, "an explicit null target is not an array")
	})
}

/*
Scenario: Shallow-merging a state object
Given a state store whose target is absent, an object, or a non-object
When the merge operator is applied
Then a missing target is created, top-level keys are merged shallowly, and a non-object target is not mutated

Related spec scenarios: RS.EXT.40, RS.EXT.44
*/
func TestHandleMergeState(t *testing.T) {
	t.Parallel()

	t.Run("creates when absent", func(t *testing.T) {
		t.Parallel()
		server, _, store, _ := newMockedServerWithGeneratedMocks(t, Config{})
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		eval := mock_runtime.NewMockEvaluator(ctrl)

		var got any
		store.EXPECT().Mutate("ns", "order", gomock.Any()).DoAndReturn(
			func(_ string, _ string, fn func(any, bool) (any, error)) (any, error) {
				got, _ = fn(nil, false)
				return got, nil
			})

		err := server.engine.handleMergeState("ns", "order", map[string]any{"b": 2.0}, eval)
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"b": 2.0}, got, "missing target created as object")
	})

	t.Run("merges shallowly", func(t *testing.T) {
		t.Parallel()
		server, _, store, _ := newMockedServerWithGeneratedMocks(t, Config{})
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		eval := mock_runtime.NewMockEvaluator(ctrl)

		var got any
		store.EXPECT().Mutate("ns", "order", gomock.Any()).DoAndReturn(
			func(_ string, _ string, fn func(any, bool) (any, error)) (any, error) {
				got, _ = fn(map[string]any{"a": 1.0, "nested": map[string]any{"x": 1.0}}, true)
				return got, nil
			})

		payload := map[string]any{"b": 2.0, "nested": map[string]any{"y": 2.0}}
		err := server.engine.handleMergeState("ns", "order", payload, eval)
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"a": 1.0, "b": 2.0, "nested": map[string]any{"y": 2.0}}, got,
			"merge overwrites top-level keys only")
	})

	t.Run("non-object target is an operator error", func(t *testing.T) {
		t.Parallel()
		server, _, store, _ := newMockedServerWithGeneratedMocks(t, Config{})
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		eval := mock_runtime.NewMockEvaluator(ctrl)

		store.EXPECT().Mutate("ns", "order", gomock.Any()).DoAndReturn(
			func(_ string, _ string, fn func(any, bool) (any, error)) (any, error) {
				return fn([]any{1.0}, true)
			})

		err := server.engine.handleMergeState("ns", "order", map[string]any{"b": 2.0}, eval)
		require.Error(t, err, "merge into non-object errors")
	})

	t.Run("explicit null target is an operator error", func(t *testing.T) {
		t.Parallel()
		server, _, store, _ := newMockedServerWithGeneratedMocks(t, Config{})
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		eval := mock_runtime.NewMockEvaluator(ctrl)

		store.EXPECT().Mutate("ns", "order", gomock.Any()).DoAndReturn(
			func(_ string, _ string, fn func(any, bool) (any, error)) (any, error) {
				return fn(nil, true)
			})

		err := server.engine.handleMergeState("ns", "order", map[string]any{"b": 2.0}, eval)
		require.Error(t, err, "an explicit null target is not an object")
	})
}

/*
Scenario: Applying the last operator in the fixed precedence order
Given a value map carrying several operator keys
When handleMapState is called
Then the last operator in append<merge<increment<value is applied

Related spec scenarios: RS.EXT.41, RS.EXT.46
*/
func TestHandleMapStatePrecedence(t *testing.T) {
	t.Parallel()

	t.Run("increment wins over append", func(t *testing.T) {
		t.Parallel()
		server, _, store, _ := newMockedServerWithGeneratedMocks(t, Config{})
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		eval := mock_runtime.NewMockEvaluator(ctrl)

		store.EXPECT().Increment("ns", "counter", 1.0).Return(1.0, nil)

		handled, err := server.handleMapState("ns", "counter", map[string]any{
			"append":    []any{1.0},
			"increment": 1.0,
		}, eval)
		require.NoError(t, err)
		assert.True(t, handled)
	})

	t.Run("value wins over merge", func(t *testing.T) {
		t.Parallel()
		server, _, store, _ := newMockedServerWithGeneratedMocks(t, Config{})
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		eval := mock_runtime.NewMockEvaluator(ctrl)

		store.EXPECT().Set("ns", "order", "explicit").Return()

		handled, err := server.handleMapState("ns", "order", map[string]any{
			"merge": map[string]any{"a": 1.0},
			"value": "explicit",
		}, eval)
		require.NoError(t, err)
		assert.True(t, handled)
	})
}

// lockedBuffer is a concurrency-safe writer for capturing log output.
type lockedBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

/*
Scenario: Conflicting operators log an ambiguity warning
Given a value map carrying more than one operator key
When handleMapState selects the last operator in precedence
Then the selected operator is applied and a warning about the conflict is logged

Related spec scenarios: RS.EXT.41, RS.EXT.46
*/
func TestHandleMapStateWarnsOnMultipleOperators(t *testing.T) {
	prev := slog.Default()
	buf := &lockedBuffer{}
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	server, _, store, _ := newMockedServerWithGeneratedMocks(t, Config{})
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	eval := mock_runtime.NewMockEvaluator(ctrl)

	store.EXPECT().Increment("ns", "counter", 1.0).Return(1.0, nil)

	handled, err := server.handleMapState("ns", "counter", map[string]any{
		"append":    []any{1.0},
		"increment": 1.0,
	}, eval)
	require.NoError(t, err)
	assert.True(t, handled)
	assert.Contains(t, buf.String(), "Multiple x-mock-set-state operators present",
		"conflicting operators must log a warning")
}

/*
Scenario: Resolving dynamic keys and operator arguments before mutation
Given an evaluator that resolves a key and a nested operator argument
When ApplySetState and append run
Then the resolved key and resolved payload reach the state store

Related spec scenarios: RS.EXT.42, RS.EXT.43, RS.EXT.45
*/
func TestApplySetStateResolvesKeysAndArguments(t *testing.T) {
	t.Parallel()

	server, _, store, _ := newMockedServerWithGeneratedMocks(t, Config{})
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	eval := mock_runtime.NewMockEvaluator(ctrl)

	eval.EXPECT().Evaluate("{$request.path.id}").Return("orders.account-1", nil)
	eval.EXPECT().Evaluate("{$request.body.item}").Return("resolved-item", nil)
	store.EXPECT().Mutate("", `orders\.account-1`, gomock.Any()).DoAndReturn(
		func(_ string, _ string, fn func(any, bool) (any, error)) (any, error) {
			got, err := fn(nil, false)
			assert.Equal(t, []any{"resolved-item"}, got, "operator argument resolved before mutation")
			return got, err
		})

	server.applySetState(map[string]any{
		"{$request.path.id}": map[string]any{"append": []any{"{$request.body.item}"}},
	}, eval, "")
}

/*
Scenario: A dynamic segment containing a dot stays a single path segment
Given x-mock-set-state keys with embedded runtime expressions
When a substituted value contains a dot or cannot be a segment
Then strings are escaped so they do not introduce extra segments, and
non-segment values skip the write

Related spec scenarios: RS.EXT.42, RS.EXT.45
*/
func TestApplySetStateEscapesEmbeddedSegment(t *testing.T) {
	t.Parallel()

	t.Run("embedded value with a dot is one segment", func(t *testing.T) {
		t.Parallel()
		server, _, store, _ := newMockedServerWithGeneratedMocks(t, Config{})
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		eval := mock_runtime.NewMockEvaluator(ctrl)

		eval.EXPECT().Evaluate("{$request.path.accountId}").Return("account.1", nil)
		store.EXPECT().Set("", `orders.account\.1`, []any{"item"}).Return()

		server.applySetState(map[string]any{
			"orders.{$request.path.accountId}": []any{"item"},
		}, eval, "")
	})

	t.Run("multiple embedded segments each escaped", func(t *testing.T) {
		t.Parallel()
		server, _, store, _ := newMockedServerWithGeneratedMocks(t, Config{})
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		eval := mock_runtime.NewMockEvaluator(ctrl)

		eval.EXPECT().Evaluate("{$request.path.a}").Return("a.b", nil)
		eval.EXPECT().Evaluate("{$request.path.b}").Return("c.d", nil)
		store.EXPECT().Set("", `orders.a\.b.items.c\.d`, "v").Return()

		server.applySetState(map[string]any{
			"orders.{$request.path.a}.items.{$request.path.b}": "v",
		}, eval, "")
	})

	t.Run("object segment skips the write", func(t *testing.T) {
		t.Parallel()
		server, _, _, _ := newMockedServerWithGeneratedMocks(t, Config{})
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		eval := mock_runtime.NewMockEvaluator(ctrl)

		eval.EXPECT().Evaluate("{$request.body.obj}").Return(map[string]any{"a": 1.0}, nil)

		// No Set/Mutate expectation: a resolved object cannot be a path segment,
		// so the write must be skipped.
		server.applySetState(map[string]any{
			"orders.{$request.body.obj}": "v",
		}, eval, "")
	})
}

/*
Scenario: A literal escaped dot in a state key stays a single segment
Given an x-mock-set-state key with a backslash-escaped dot
When ApplySetState runs
Then the escaped path reaches the path-aware store unchanged

Related spec scenarios: RS.EXT.43
*/
func TestApplySetStateLiteralEscapedDot(t *testing.T) {
	t.Parallel()

	server, _, store, _ := newMockedServerWithGeneratedMocks(t, Config{})
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	eval := mock_runtime.NewMockEvaluator(ctrl)

	store.EXPECT().Set("", `orders\.account-1`, "v").Return()

	server.applySetState(map[string]any{
		`orders\.account-1`: "v",
	}, eval, "")
}
