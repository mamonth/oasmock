package state

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

/*
Scenario: Creating a new state manager
Given no prior state
When a new manager is created
Then it should not be nil and have empty state

Related spec scenarios: RS.MSC.20
*/
func TestNewManager(t *testing.T) {
	t.Parallel()

	m := NewManager()
	require.NotNil(t, m, "NewManager returned nil")

	// Initial state should be empty
	all := m.GetAll()
	assert.Empty(t, all, "GetAll() on new manager should be empty")
}

/*
Scenario: Setting and retrieving values from state manager
Given a new state manager
When values are set in namespaces
Then they can be retrieved correctly, non-existent keys return false

Related spec scenarios: RS.MSC.20
*/
func TestManagerSetAndGet(t *testing.T) {
	t.Parallel()

	m := NewManager()

	// Set a value
	m.Set("ns1", "key1", "value1")

	// Get it back
	val, ok := m.Get("ns1", "key1")
	assert.True(t, ok, "Get() should return true for existing key")
	assert.Equal(t, "value1", val, "Get() should return correct value")

	// Get non-existent key
	val, ok = m.Get("ns1", "key2")
	assert.False(t, ok, "Get() for non-existent key should return false")
	assert.Nil(t, val, "Get() for non-existent key should return nil")

	// Get non-existent namespace
	_, ok = m.Get("ns2", "key1")
	assert.False(t, ok, "Get() for non-existent namespace should return false")

	// Set another value in same namespace
	m.Set("ns1", "key2", 42)
	val, ok = m.Get("ns1", "key2")
	assert.True(t, ok, "Get() should return true for existing key")
	assert.Equal(t, 42, val, "Get() should return correct value")

	// Overwrite existing key
	m.Set("ns1", "key1", "updated")
	val, ok = m.Get("ns1", "key1")
	assert.True(t, ok, "Get() should return true for existing key")
	assert.Equal(t, "updated", val, "Get() should return updated value")
}

/*
Scenario: Incrementing numeric values in state manager
Given a state manager with various numeric and non-numeric values
When increment operation is called with positive, negative, or zero delta
Then values are updated correctly, non-numeric values reset to delta

Related spec scenarios: RS.MSC.21, RS.MSC.22, RS.MSC.23, RS.MSC.24
*/
func TestManagerIncrement(t *testing.T) {
	t.Parallel()

	m := NewManager()

	// Increment non-existent key
	newVal, err := m.Increment("ns1", "counter", 1.0)
	assert.NoError(t, err, "Increment() should not error")
	assert.Equal(t, 1.0, newVal, "Increment() should return correct value")

	// Increment existing float64
	newVal, err = m.Increment("ns1", "counter", 2.5)
	assert.NoError(t, err, "Increment() should not error")
	assert.Equal(t, 3.5, newVal, "Increment() should return correct value")

	// Verify value stored
	val, ok := m.Get("ns1", "counter")
	assert.True(t, ok, "Get() should return true for existing key")
	assert.Equal(t, 3.5, val, "Get() should return correct value")

	// Increment with int value stored (via Set)
	m.Set("ns2", "count", 10)
	newVal, err = m.Increment("ns2", "count", 5)
	assert.NoError(t, err, "Increment() on int should not error")
	assert.Equal(t, 15.0, newVal, "Increment() on int should return correct value")

	// Increment with non-numeric value (should reset to delta)
	m.Set("ns3", "notnumber", "string")
	newVal, err = m.Increment("ns3", "notnumber", 100.0)
	assert.NoError(t, err, "Increment() on non-numeric should not error")
	assert.Equal(t, 100.0, newVal, "Increment() on non-numeric should return delta")

	// Negative delta
	m.Set("ns4", "balance", 50.0)
	newVal, err = m.Increment("ns4", "balance", -30.0)
	assert.NoError(t, err, "Increment() with negative delta should not error")
	assert.Equal(t, 20.0, newVal, "Increment() with negative delta should return correct value")
}

/*
Scenario: Deleting keys from state manager
Given a state manager with multiple keys across namespaces
When keys are deleted
Then they are removed, empty namespaces are cleaned up, and non‑existent deletions are no‑ops

Related spec scenarios: RS.MSC.25
*/
func TestManagerDelete(t *testing.T) {
	t.Parallel()

	m := NewManager()

	// Set up state
	m.Set("ns1", "key1", "val1")
	m.Set("ns1", "key2", "val2")
	m.Set("ns2", "key1", "val3")

	// Delete key
	m.Delete("ns1", "key1")

	// Verify deleted
	val, ok := m.Get("ns1", "key1")
	assert.False(t, ok, "Get() after Delete should return false")
	assert.Nil(t, val, "Get() after Delete should return nil")

	// Verify other keys still exist
	val, ok = m.Get("ns1", "key2")
	assert.True(t, ok, "Other key should still exist")
	assert.Equal(t, "val2", val, "Other key should have correct value")

	// Delete last key in namespace - namespace should be removed
	m.Delete("ns1", "key2")
	_, ok = m.Get("ns1", "key2")
	assert.False(t, ok, "Namespace should be empty after deleting last key")

	// Delete non-existent key - should be no-op
	m.Delete("ns3", "nonexistent")

	// Delete non-existent namespace - should be no-op
	m.Delete("ns3", "key1")
}

/*
Scenario: Clearing entire namespace from state manager
Given a state manager with multiple namespaces
When a namespace is cleared
Then all keys in that namespace are removed, other namespaces remain unchanged

Related spec scenarios: RS.MSC.25
*/
func TestManagerClearNamespace(t *testing.T) {
	t.Parallel()

	m := NewManager()

	// Set up state
	m.Set("ns1", "key1", "val1")
	m.Set("ns1", "key2", "val2")
	m.Set("ns2", "key1", "val3")

	// Clear namespace
	m.ClearNamespace("ns1")

	// Verify namespace cleared
	val, ok := m.Get("ns1", "key1") //nolint:ineffassign,staticcheck
	assert.False(t, ok, "Get() after ClearNamespace should return false")
	_, ok = m.Get("ns1", "key2")
	assert.False(t, ok, "Get() after ClearNamespace should return false")

	// Verify other namespace intact
	val, ok = m.Get("ns2", "key1")
	assert.True(t, ok, "Other namespace should still exist")
	assert.Equal(t, "val3", val, "Other namespace should have correct value")

	// Clear non-existent namespace - should be no-op
	m.ClearNamespace("ns3")
}

/*
Scenario: Retrieving a copy of a namespace from state manager
Given a state manager with populated namespaces
When a namespace copy is requested
Then a deep copy is returned and modifications to the copy do not affect the manager

Related spec scenarios: RS.MSC.20
*/
func TestManagerGetNamespace(t *testing.T) {
	t.Parallel()

	m := NewManager()

	// Empty namespace
	ns := m.GetNamespace("ns1")
	assert.Nil(t, ns, "GetNamespace() on empty namespace should return nil")

	// Populate namespace
	m.Set("ns1", "key1", "val1")
	m.Set("ns1", "key2", 42)
	m.Set("ns2", "key3", "other")

	// Get namespace copy
	ns = m.GetNamespace("ns1")
	require.NotNil(t, ns, "GetNamespace() should not return nil")
	assert.Len(t, ns, 2, "GetNamespace() should return map with 2 keys")
	assert.Equal(t, "val1", ns["key1"], "Namespace should contain correct value")
	assert.Equal(t, 42, ns["key2"], "Namespace should contain correct value")

	// Modification to copy should not affect manager
	ns["key1"] = "modified"
	val, ok := m.Get("ns1", "key1")
	assert.True(t, ok, "Get() should return true for existing key")
	assert.Equal(t, "val1", val, "Modifying copy should not affect manager")
}

/*
Scenario: GetNamespace returns a deep copy, not a shallow one
Given state containing a nested map value under a key
When GetNamespace is called and the nested value is mutated
Then live state is unchanged (deep copy), not aliased

Related spec scenarios: RS.MSC.20
*/
func TestManagerGetNamespace_DeepCopy(t *testing.T) {
	t.Parallel()

	m := NewManager()
	m.Set("ns1", "user", map[string]any{"name": "alice", "tags": []any{"a", "b"}})

	// Nested mutation on the returned copy must not reach live state.
	ns := m.GetNamespace("ns1")
	user, ok := ns["user"].(map[string]any)
	require.True(t, ok)
	user["name"] = "eve"
	user["tags"].([]any)[0] = "hacked"

	liveUser, _ := m.Get("ns1", "user")
	live, ok := liveUser.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "alice", live["name"], "nested mutation must not affect live state")
	assert.Equal(t, "a", live["tags"].([]any)[0], "nested slice mutation must not affect live state")
}

/*
Scenario: Retrieving a copy of all state from manager
Given a state manager with multiple namespaces and keys
When a copy of all state is requested
Then a deep copy is returned and modifications to the copy do not affect the manager

Related spec scenarios: RS.MSC.20
*/
func TestManagerGetAll(t *testing.T) {
	t.Parallel()

	m := NewManager()

	// Empty
	all := m.GetAll()
	assert.Empty(t, all, "GetAll() on empty manager should be empty")

	// Add some state
	m.Set("ns1", "a", 1)
	m.Set("ns1", "b", 2)
	m.Set("ns2", "c", "three")

	all = m.GetAll()
	assert.Len(t, all, 2, "GetAll() should return 2 namespaces")
	assert.Len(t, all["ns1"], 2, "Namespace ns1 should have 2 keys")
	assert.Equal(t, 1, all["ns1"]["a"], "Namespace should contain correct value")
	assert.Equal(t, "three", all["ns2"]["c"], "Namespace should contain correct value")

	// Modification to copy should not affect manager
	all["ns1"]["a"] = 999
	val, ok := m.Get("ns1", "a")
	assert.True(t, ok, "Get() should return true for existing key")
	assert.Equal(t, 1, val, "Modifying GetAll() copy should not affect manager")
}

/*
Scenario: Concurrent access to state manager
Given a state manager accessed by multiple goroutines
When concurrent Set, Get, Increment, and GetAll operations occur
Then the manager remains internally consistent and final state matches expectations

Related spec scenarios: RS.MSC.20
*/
func TestManagerConcurrentAccess(t *testing.T) {
	t.Parallel()

	m := NewManager()
	done := make(chan bool)

	// Start goroutines that modify state
	for i := 0; i < 10; i++ {
		go func(id int) {
			for j := 0; j < 100; j++ {
				m.Set("ns1", string(rune('A'+id)), j)
				m.Get("ns1", string(rune('A'+id)))
				_, _ = m.Increment("ns2", "counter", 1.0)
				m.GetAll()
			}
			done <- true
		}(i)
	}

	// Wait for all goroutines
	for i := 0; i < 10; i++ {
		<-done
	}

	// Final state should be consistent
	count, _ := m.Increment("ns2", "counter", 0.0)
	// Expect 1000 increments (10 goroutines × 100 each)
	assert.Equal(t, 1000.0, count, "Final counter should be 1000.0")
}

/*
Scenario: State isolation across prefixes
Given a state manager with two different prefixes (namespaces)
When values are set in each prefix
Then values are isolated and not visible across prefixes

Related spec scenarios: RS.MSC.26
*/
func TestManagerStateIsolationAcrossPrefixes(t *testing.T) {
	t.Parallel()

	m := NewManager()

	// Set values in different namespaces (representing different prefixes)
	m.Set("prefix1", "key", "value1")
	m.Set("prefix2", "key", "value2")

	// Verify isolation
	val1, ok1 := m.Get("prefix1", "key")
	assert.True(t, ok1, "key should exist in prefix1")
	assert.Equal(t, "value1", val1, "value should match in prefix1")

	val2, ok2 := m.Get("prefix2", "key")
	assert.True(t, ok2, "key should exist in prefix2")
	assert.Equal(t, "value2", val2, "value should match in prefix2")

	// Ensure no cross-contamination
	// Getting key from prefix1 should not return prefix2's value
	assert.NotEqual(t, val1, val2, "values should be isolated")
}

/*
Scenario: Path-aware set, get, delete and increment
Given a state manager
When values are written and read through dotted paths with escaped literals
Then nested maps are created, escaped dots stay literal, and deletes/increments address the nested leaf

Related spec scenarios: RS.EXT.42, RS.EXT.43, RS.MSC.61
*/
func TestManagerNestedPaths(t *testing.T) {
	t.Parallel()

	m := NewManager()

	m.Set("ns", "orders.account-1", []any{"item"})
	val, ok := m.Get("ns", "orders.account-1")
	require.True(t, ok, "nested get should find the created leaf")
	assert.Equal(t, []any{"item"}, val)

	m.Set("ns", `orders\.literal`, "flat")
	val, ok = m.Get("ns", `orders\.literal`)
	require.True(t, ok)
	assert.Equal(t, "flat", val, "escaped dot stored as a single literal key")

	newVal, err := m.Increment("ns", "orders.account-1.count", 3)
	require.NoError(t, err)
	assert.Equal(t, 3.0, newVal, "increment creates and stores at the nested path")

	m.Delete("ns", "orders.account-1")
	_, ok = m.Get("ns", "orders.account-1")
	assert.False(t, ok, "nested leaf deleted")
	_, ok = m.Get("ns", `orders\.literal`)
	assert.True(t, ok, "sibling escaped key preserved")
}

/*
Scenario: Mutating state atomically with append and merge
Given a state manager with an existing array and object
When Mutate is called with append and merge transforms
Then items are appended, objects are shallow-merged, and absent targets are created

Related spec scenarios: RS.EXT.38, RS.EXT.39, RS.EXT.40, RS.MSC.63
*/
func TestManagerMutateAppendMerge(t *testing.T) {
	t.Parallel()

	m := NewManager()
	appendFn := func(current any, _ bool) (any, error) {
		arr, _ := current.([]any)
		return append(arr, "new"), nil
	}

	// Missing target is created as an array.
	_, err := m.Mutate("ns", "list", appendFn)
	require.NoError(t, err)
	val, _ := m.Get("ns", "list")
	assert.Equal(t, []any{"new"}, val, "append to absent target creates the array")

	// Existing array gains the item.
	_, err = m.Mutate("ns", "list", appendFn)
	require.NoError(t, err)
	val, _ = m.Get("ns", "list")
	assert.Equal(t, []any{"new", "new"}, val, "append extends the existing array")

	// Shallow merge keeps unrelated keys and overwrites top-level ones.
	m.Set("ns", "order", map[string]any{"a": 1.0, "nested": map[string]any{"x": 1.0}})
	_, err = m.Mutate("ns", "order", func(current any, _ bool) (any, error) {
		obj := current.(map[string]any)
		obj["b"] = 2.0
		obj["nested"] = map[string]any{"y": 2.0}
		return obj, nil
	})
	require.NoError(t, err)
	val, _ = m.Get("ns", "order")
	assert.Equal(t, map[string]any{"a": 1.0, "b": 2.0, "nested": map[string]any{"y": 2.0}}, val,
		"merge is shallow and the payload replaces nested objects")
}

/*
Scenario: Type conflicts and transform errors leave state unchanged
Given a state manager with a scalar value
When Mutate's transform returns an error
Then the state is left unchanged

Related spec scenarios: RS.EXT.44
*/
func TestManagerMutateErrorLeavesStateUnchanged(t *testing.T) {
	t.Parallel()

	m := NewManager()
	m.Set("ns", "scalar", 5.0)

	_, err := m.Mutate("ns", "scalar", func(any, bool) (any, error) {
		return nil, assert.AnError
	})
	require.Error(t, err)
	val, _ := m.Get("ns", "scalar")
	assert.Equal(t, 5.0, val, "state must be unchanged after a transform error")

	// Mutating an absent path that errors must not create a namespace.
	_, err = m.Mutate("other", "missing", func(any, bool) (any, error) { return nil, assert.AnError })
	require.Error(t, err)
	assert.NotContains(t, m.GetAll(), "other", "no namespace created on error")
}

/*
Scenario: Mutate distinguishes an absent path from an explicit null value
Given a state manager with an absent key and a key explicitly set to null
When Mutate runs at each path
Then exists is false for the absent path and true for the null-valued path

Related spec scenarios: RS.EXT.44
*/
func TestManagerMutateExistsFlag(t *testing.T) {
	t.Parallel()

	m := NewManager()
	m.Set("ns", "explicit-null", nil)

	var absentExists, nullExists bool
	_, err := m.Mutate("ns", "absent", func(current any, exists bool) (any, error) {
		absentExists = exists
		assert.Nil(t, current)
		return "created", nil
	})
	require.NoError(t, err)
	assert.False(t, absentExists, "absent path reports exists=false")

	_, err = m.Mutate("ns", "explicit-null", func(current any, exists bool) (any, error) {
		nullExists = exists
		assert.Nil(t, current)
		return "replaced", nil
	})
	require.NoError(t, err)
	assert.True(t, nullExists, "explicit null reports exists=true")
}

/*
Scenario: Clearing all state
Given a state manager with multiple namespaces
When ClearAll is called
Then every namespace and key is removed

Related spec scenarios: RS.MAPI.60
*/
func TestManagerClearAll(t *testing.T) {
	t.Parallel()

	m := NewManager()
	m.Set("ns1", "a", 1)
	m.Set("ns2", "b", 2)

	m.ClearAll()

	assert.Empty(t, m.GetAll(), "ClearAll removes every namespace")
}

/*
Scenario: Concurrent appends preserve every item
Given a shared state array
When many goroutines append concurrently via Mutate
Then every appended item is present in the final array

Related spec scenarios: RS.MSC.63
*/
func TestManagerMutateConcurrentAppends(t *testing.T) {
	t.Parallel()

	m := NewManager()
	const goroutines, perGoroutine = 25, 20

	var wg sync.WaitGroup
	for range goroutines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range perGoroutine {
				_, _ = m.Mutate("ns", "items", func(current any, _ bool) (any, error) {
					arr, _ := current.([]any)
					return append(arr, 1.0), nil
				})
			}
		}()
	}
	wg.Wait()

	val, ok := m.Get("ns", "items")
	require.True(t, ok)
	assert.Len(t, val.([]any), goroutines*perGoroutine, "no lost appends under concurrency")
}
