package extensions

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"math"

	"github.com/getkin/kin-openapi/openapi3"
)

// ExampleValue abstracts a message example (OpenAPI or AsyncAPI) so extension
// extraction and selection behave identically across both sources (design D5).
type ExampleValue interface {
	// Get retrieves a spec extension by name.
	Get(key string) (any, bool)
	// Payload returns the example's payload value.
	Payload() any
	// Headers returns the example's declared headers.
	Headers() map[string]any
}

// OpenAPIExampleValue adapts an *openapi3.Example to the ExampleValue contract.
func OpenAPIExampleValue(ex *openapi3.Example) ExampleValue {
	if ex == nil {
		return nil
	}
	return openAPIExampleValue{ex: ex}
}

type openAPIExampleValue struct {
	ex *openapi3.Example
}

func (v openAPIExampleValue) Get(key string) (any, bool) {
	if v.ex.Extensions == nil {
		return nil, false
	}
	val, ok := v.ex.Extensions[key]
	return val, ok
}

func (v openAPIExampleValue) Payload() any { return v.ex.Value }

func (v openAPIExampleValue) Headers() map[string]any {
	if v.ex.Extensions == nil {
		return nil
	}
	h, _ := v.ex.Extensions["x-mock-headers"].(map[string]any)
	return h
}

// NewExampleValue builds an ExampleValue from a payload, headers map and
// pre-captured extensions (used for AsyncAPI message examples).
func NewExampleValue(payload any, headers map[string]any, extensions map[string]any) ExampleValue {
	return mapExampleValue{
		payload: payload,
		hdrs:    headers,
		ext:     extensions,
	}
}

// mapExampleValue is a map-backed ExampleValue for AsyncAPI message examples.
type mapExampleValue struct {
	payload any
	hdrs    map[string]any
	ext     map[string]any
}

func (m mapExampleValue) Get(key string) (any, bool) {
	if m.ext == nil {
		return nil, false
	}
	v, ok := m.ext[key]
	return v, ok
}

func (m mapExampleValue) Payload() any { return m.payload }

func (m mapExampleValue) Headers() map[string]any {
	if len(m.hdrs) > 0 {
		return m.hdrs
	}
	if m.ext == nil {
		return nil
	}
	h, _ := m.ext["x-mock-headers"].(map[string]any)
	return h
}

// ValueMatch returns the active params-match condition for an example value.
// When both x-mock-match and x-mock-params-match are present, x-mock-match
// wins and the legacy x-mock-params-match alias is deprecated; a warning is
// written to stderr mirroring ExtractParamsMatch.
func ValueMatch(ev ExampleValue) (map[string]any, bool) {
	if ev == nil {
		return nil, false
	}
	_, hasMatch := ev.Get("x-mock-match")
	_, hasParamsMatch := ev.Get("x-mock-params-match")
	var key string
	switch {
	case hasParamsMatch && hasMatch:
		slog.Warn("Example has both x-mock-match and x-mock-params-match. Ignoring deprecated x-mock-params-match; using x-mock-match.")
		key = "x-mock-match"
	case hasParamsMatch:
		key = "x-mock-params-match"
	case hasMatch:
		key = "x-mock-match"
	default:
		return nil, false
	}
	return asMap(ev, key)
}

// ValueSkip reports whether the example is marked x-mock-skip.
func ValueSkip(ev ExampleValue) bool {
	if ev == nil {
		return false
	}
	v, ok := ev.Get("x-mock-skip")
	return ok && v == true
}

// ValueOnce reports whether the example is marked x-mock-once.
func ValueOnce(ev ExampleValue) bool {
	if ev == nil {
		return false
	}
	v, ok := ev.Get("x-mock-once")
	return ok && v == true
}

// ValueSetState extracts x-mock-set-state from an example value.
func ValueSetState(ev ExampleValue) (map[string]any, bool) {
	if ev == nil {
		return nil, false
	}
	return asMap(ev, "x-mock-set-state")
}

// ValueHeaders extracts x-mock-headers from an example value.
func ValueHeaders(ev ExampleValue) (map[string]any, bool) {
	if ev == nil {
		return nil, false
	}
	h := ev.Headers()
	return h, h != nil
}

// ValueInterval parses the x-mock-interval timing extension (positive
// millisecond cadence marking a periodically driven example, RS.EXT.22).
// Absent, zero, negative or non-numeric values report "not present".
func ValueInterval(ev ExampleValue) (int, bool) {
	ms, ok := asPositiveMs(ev, "x-mock-interval")
	if !ok || ms <= 0 {
		return 0, false
	}
	return ms, true
}

// ValueDelay parses the x-mock-delay timing extension (integer milliseconds or
// a Go duration string, defaulting to zero when absent, RS.EXT.23, RS.EXT.47).
// It returns (0, false, nil) when absent, (ms, true, nil) when valid (explicit
// zero included), and (0, true, err) when declared but invalid.
func ValueDelay(ev ExampleValue) (int, bool, error) {
	if ev == nil {
		return 0, false, nil
	}
	v, ok := ev.Get("x-mock-delay")
	if !ok {
		return 0, false, nil
	}
	ms, err := ParseDelay(v)
	if err != nil {
		return 0, true, fmt.Errorf("x-mock-delay: %w", err)
	}
	return ms, true, nil
}

// asPositiveMs extracts a numeric millisecond extension that must be positive.
func asPositiveMs(ev ExampleValue, key string) (int, bool) {
	if ev == nil {
		return 0, false
	}
	v, ok := ev.Get(key)
	if !ok {
		return 0, false
	}
	return AsMilliseconds(v)
}

// AsMilliseconds converts a JSON number to an integer millisecond value. A
// fractional number is rejected rather than truncated, so every caller treats
// a value like 2.5ms as an error (RS.EXT.22-23).
func AsMilliseconds(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		if n != math.Trunc(n) {
			return 0, false
		}
		return int(n), true
	case float32:
		if float64(n) != math.Trunc(float64(n)) {
			return 0, false
		}
		return int(n), true
	case int:
		return n, true
	case int64:
		return int(n), true
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			return 0, false
		}
		return int(i), true
	default:
		return 0, false
	}
}

func asMap(ev ExampleValue, key string) (map[string]any, bool) {
	v, ok := ev.Get(key)
	if !ok {
		return nil, false
	}
	m, ok := v.(map[string]any)
	return m, ok
}
