package state

import (
	"sync"

	"github.com/mamonth/oasmock/internal/statepath"
)

// Manager manages state per namespace.
type Manager struct {
	mu sync.RWMutex
	// namespace -> key -> value (any JSON-serializable value)
	state map[string]map[string]any
}

// NewManager creates a new state manager.
func NewManager() *Manager {
	return &Manager{
		state: make(map[string]map[string]any),
	}
}

// Get returns the value for the given path in the namespace. An unescaped dot
// is a nested separator; `\.` is a literal dot.
func (m *Manager) Get(namespace, key string) (any, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ns, ok := m.state[namespace]
	if !ok {
		return nil, false
	}
	return statepath.Get(ns, key)
}

// Set sets a value at the given path in the namespace, creating intermediate
// objects as needed.
func (m *Manager) Set(namespace, key string, value any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ns, ok := m.state[namespace]
	if !ok {
		ns = make(map[string]any)
		m.state[namespace] = ns
	}
	statepath.Set(ns, key, value)
}

// Increment increments a numeric value at the given path in the namespace.
// If the path does not exist, it is initialized to delta.
// Returns the new value.
func (m *Manager) Increment(namespace, key string, delta float64) (float64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ns, ok := m.state[namespace]
	if !ok {
		ns = make(map[string]any)
		m.state[namespace] = ns
	}
	old, found := statepath.Get(ns, key)
	if !found {
		statepath.Set(ns, key, delta)
		return delta, nil
	}
	// Try to convert to float64
	var oldNum float64
	switch v := old.(type) {
	case float64:
		oldNum = v
	case int:
		oldNum = float64(v)
	case int64:
		oldNum = float64(v)
	case float32:
		oldNum = float64(v)
	default:
		// If not numeric, treat as delta
		statepath.Set(ns, key, delta)
		return delta, nil
	}
	newVal := oldNum + delta
	statepath.Set(ns, key, newVal)
	return newVal, nil
}

// Delete removes the value at the given path from the namespace. An empty
// namespace is removed from the manager.
func (m *Manager) Delete(namespace, key string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ns, ok := m.state[namespace]
	if !ok {
		return
	}
	statepath.Delete(ns, key)
	if len(ns) == 0 {
		delete(m.state, namespace)
	}
}

// Mutate atomically transforms the value at path under the write lock. fn
// receives a deep copy of the current value and whether the path exists (nil
// with exists=true is an explicit null, not an absent key) and returns the new
// value; when fn returns an error the state is left unchanged. It returns the
// stored value on success.
func (m *Manager) Mutate(namespace, path string, fn func(current any, exists bool) (any, error)) (any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var current any
	var exists bool
	if ns, ok := m.state[namespace]; ok {
		current, exists = statepath.Get(ns, path)
	}
	current = deepCopyValue(current)

	newValue, err := fn(current, exists)
	if err != nil {
		return nil, err
	}

	ns, ok := m.state[namespace]
	if !ok {
		ns = make(map[string]any)
		m.state[namespace] = ns
	}
	statepath.Set(ns, path, newValue)
	return deepCopyValue(newValue), nil
}

// ClearNamespace removes all state for a namespace.
func (m *Manager) ClearNamespace(namespace string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.state, namespace)
}

// ClearAll removes all state across every namespace.
func (m *Manager) ClearAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state = make(map[string]map[string]any)
}

// GetNamespace returns a deep copy of all state for a namespace. Mutating the
// returned map, or any nested map/slice value, never affects live state.
func (m *Manager) GetNamespace(namespace string) map[string]any {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ns, ok := m.state[namespace]
	if !ok {
		return nil
	}
	return deepCopyMap(ns)
}

// GetAll returns a deep copy of all state (for debugging). Mutating the
// returned structure, including nested values, never affects live state.
func (m *Manager) GetAll() map[string]map[string]any {
	m.mu.RLock()
	defer m.mu.RUnlock()
	copy := make(map[string]map[string]any, len(m.state))
	for ns, kv := range m.state {
		copy[ns] = deepCopyMap(kv)
	}
	return copy
}

// deepCopyMap returns a structural deep copy of a JSON-serializable value map.
func deepCopyMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = deepCopyValue(v)
	}
	return out
}

// deepCopyValue recursively copies JSON-serializable values so callers cannot
// alias (and later mutate) maps or slices held in live state.
func deepCopyValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		return deepCopyMap(t)
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = deepCopyValue(e)
		}
		return out
	default:
		return v
	}
}
