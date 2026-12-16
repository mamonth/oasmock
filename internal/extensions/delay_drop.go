package extensions

import (
	"fmt"
	"time"
)

// DropMode is the transport drop outcome declared by x-mock-drop / management
// drop.
type DropMode string

const (
	DropNone  DropMode = ""
	DropReset DropMode = "reset"
	DropClose DropMode = "close"
)

// ParseDelay parses a delay value given as integer milliseconds or a Go
// duration string. Duration strings are rounded to the nearest whole
// millisecond. Negative, fractional-number, unparseable and over-bound values
// are rejected.
func ParseDelay(v any) (int, error) {
	if s, ok := v.(string); ok {
		d, err := time.ParseDuration(s)
		if err != nil {
			return 0, fmt.Errorf("invalid delay duration %q: %w", s, err)
		}
		if d < 0 {
			return 0, fmt.Errorf("delay cannot be negative")
		}
		ms64 := d.Round(time.Millisecond).Milliseconds()
		if ms64 > MaxReplyDelayMs {
			return 0, fmt.Errorf("delay %d exceeds the maximum delay of %d ms", ms64, MaxReplyDelayMs)
		}
		return int(ms64), nil
	}
	ms, ok := AsMilliseconds(v)
	if !ok {
		return 0, fmt.Errorf("delay must be an integer number of milliseconds or a duration string")
	}
	if ms < 0 {
		return 0, fmt.Errorf("delay cannot be negative")
	}
	if ms > MaxReplyDelayMs {
		return 0, fmt.Errorf("delay %d exceeds the maximum delay of %d ms", ms, MaxReplyDelayMs)
	}
	return ms, nil
}

// ParseDrop parses a drop mode value.
func ParseDrop(v any) (DropMode, error) {
	s, ok := v.(string)
	if !ok {
		return DropNone, fmt.Errorf("drop must be %q or %q", DropReset, DropClose)
	}
	switch DropMode(s) {
	case DropReset, DropClose:
		return DropMode(s), nil
	default:
		return DropNone, fmt.Errorf("unknown drop %q: expected %q or %q", s, DropReset, DropClose)
	}
}

// ValueDrop extracts and validates x-mock-drop from an example value. The bool
// reports whether the extension was declared.
func ValueDrop(ev ExampleValue) (DropMode, bool, error) {
	if ev == nil {
		return DropNone, false, nil
	}
	v, ok := ev.Get("x-mock-drop")
	if !ok {
		return DropNone, false, nil
	}
	mode, err := ParseDrop(v)
	if err != nil {
		return DropNone, true, fmt.Errorf("x-mock-drop: %w", err)
	}
	return mode, true, nil
}

// ValidateExampleTimingAndDrop validates the timing/fault extensions declared
// by an example. It is shared by the AsyncAPI classifier and OpenAPI load-time
// validation.
func ValidateExampleTimingAndDrop(ev ExampleValue) error {
	if ev == nil {
		return nil
	}
	if v, ok := ev.Get("x-mock-delay"); ok {
		if _, err := ParseDelay(v); err != nil {
			return fmt.Errorf("x-mock-delay: %w", err)
		}
	}
	if _, _, err := ValueDrop(ev); err != nil {
		return err
	}
	return nil
}
