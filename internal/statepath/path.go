// Package statepath implements the dot-path rules shared by state writes and
// runtime-expression reads: an unescaped '.' separates nested segments and a
// backslash-escaped dot (`\.`) is a literal dot. Keeping the rules in one place
// guarantees that what a write stores is what a read resolves.
package statepath

import (
	"fmt"
	"strconv"
	"strings"
)

// Split splits a path into segments on unescaped dots. A `\.` sequence denotes
// a literal dot inside a single segment; any other backslash is kept verbatim.
// Interior empty segments are preserved; a trailing empty segment is dropped
// (matching the historical expression-path behavior).
func Split(path string) []string {
	parts := make([]string, 0)
	var current strings.Builder
	escape := false

	for i := 0; i < len(path); i++ {
		ch := path[i]

		if escape {
			current.WriteByte(ch)
			escape = false
			continue
		}

		switch ch {
		case '\\':
			if i+1 < len(path) && path[i+1] == '.' {
				escape = true
			} else {
				current.WriteByte(ch)
			}
		case '.':
			parts = append(parts, current.String())
			current.Reset()
		default:
			current.WriteByte(ch)
		}
	}

	if current.Len() > 0 {
		parts = append(parts, current.String())
	}

	return parts
}

// Get resolves a dotted path against a nested map value. It stops (found=false)
// at a missing key or a non-map intermediate.
func Get(obj any, path string) (any, bool) {
	return GetParts(obj, Split(path))
}

// GetParts resolves pre-split path segments against a nested map value. An
// empty path is treated as unresolved.
func GetParts(obj any, parts []string) (any, bool) {
	if len(parts) == 0 {
		return nil, false
	}
	current := obj
	for _, part := range parts {
		m, ok := current.(map[string]any)
		if !ok {
			return nil, false
		}
		current, ok = m[part]
		if !ok {
			return nil, false
		}
	}
	return current, true
}

// Set stores value at path, creating (or replacing) intermediate objects as
// needed. An empty path is a no-op.
func Set(root map[string]any, path string, value any) {
	parts := Split(path)
	if len(parts) == 0 {
		return
	}
	current := root
	for _, part := range parts[:len(parts)-1] {
		next, ok := current[part].(map[string]any)
		if !ok {
			next = make(map[string]any)
			current[part] = next
		}
		current = next
	}
	current[parts[len(parts)-1]] = value
}

// Delete removes the leaf at path. It reports whether a leaf was removed and
// does not prune intermediate objects.
func Delete(root map[string]any, path string) bool {
	parts := Split(path)
	if len(parts) == 0 {
		return false
	}
	current := root
	for _, part := range parts[:len(parts)-1] {
		next, ok := current[part].(map[string]any)
		if !ok {
			return false
		}
		current = next
	}
	leaf := parts[len(parts)-1]
	if _, ok := current[leaf]; !ok {
		return false
	}
	delete(current, leaf)
	return true
}

// Escape turns an arbitrary string into a single Split segment by escaping
// every dot. Backslashes are preserved because Split only treats a backslash as
// an escape before a dot; escaping dots alone is sufficient and round-trips.
func Escape(segment string) string {
	return strings.ReplaceAll(segment, ".", `\.`)
}

// Segment renders a runtime-resolved value as a single path segment. Strings are
// dot-escaped so a value containing a dot cannot introduce new segments;
// numbers and booleans become their text form; nil is reported as missing
// (unresolved); objects and arrays cannot be a path segment and are an error.
// It is shared by runtime-expression reads and state-key writes so both sides
// interpret a substituted value identically.
func Segment(value any) (segment string, missing bool, err error) {
	switch v := value.(type) {
	case nil:
		return "", true, nil
	case string:
		return Escape(v), false, nil
	case bool:
		return strconv.FormatBool(v), false, nil
	case float64:
		return strconv.FormatFloat(v, 'g', -1, 64), false, nil
	case float32:
		return strconv.FormatFloat(float64(v), 'g', -1, 64), false, nil
	case int:
		return strconv.Itoa(v), false, nil
	case int64:
		return strconv.FormatInt(v, 10), false, nil
	default:
		return "", false, fmt.Errorf("cannot interpolate %T into a path segment", value)
	}
}
