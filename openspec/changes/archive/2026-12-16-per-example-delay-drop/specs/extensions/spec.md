# Spec Delta

## ADDED Requirements

### Requirement: Delay value formats and sync response delay
`x-mock-delay` SHALL accept an integer number of milliseconds or a Go duration string (`1500ms`, `2s`, `1m`); duration strings SHALL be rounded to the nearest whole millisecond. It SHALL apply to OpenAPI sync HTTP responses, RPC calls, and existing event/reply paths. Negative, unparseable, or over-bound values SHALL be rejected at load; fractional JSON numbers remain rejected. An explicit zero is a declared local delay.

#### Scenario RS.EXT.55: Duration string accepted for delay
- **WHEN** a spec example declares `x-mock-delay: "1500ms"`, `x-mock-delay: "2s"`, or `x-mock-delay: "1m"`
- **THEN** the server treats the delay as 1500, 2000, or 60000 milliseconds respectively

#### Scenario RS.EXT.56: Duration string is rounded to whole milliseconds
- **WHEN** a spec example declares a duration string with a fractional millisecond component, such as `x-mock-delay: "1.6ms"`
- **THEN** the server rounds it to the nearest whole millisecond (2 ms) instead of rejecting it or keeping sub-millisecond precision

#### Scenario RS.EXT.57: Invalid or out-of-range delay rejected
- **WHEN** a spec example declares a negative, unparseable duration, or delay above 86,400,000 ms (24h)
- **THEN** the server rejects the spec at load with a clear error

#### Scenario RS.EXT.58: OpenAPI sync response delay is effective
- **WHEN** an OpenAPI example selected for an HTTP request declares `x-mock-delay`
- **THEN** the server waits that delay before writing the HTTP response body/status

### Requirement: Drop extension x-mock-drop
`x-mock-drop` SHALL accept `reset` or `close` on OpenAPI and AsyncAPI reply/response examples. Unknown values SHALL be rejected at load. Drop SHALL be rejected on emission examples (`{$event.*}` or `x-mock-interval`). Drop suppresses response status, headers, and body; a declared `delay` SHALL run before the drop. `reset` means an abrupt close without a close frame; `close` means a clean close (including a WS close frame).

#### Scenario RS.EXT.59: Valid drop values accepted
- **WHEN** a reply/response example declares `x-mock-drop: reset` or `x-mock-drop: close`
- **THEN** the example is accepted and the transport performs the declared drop action when it matches

#### Scenario RS.EXT.60: Unknown drop value rejected
- **WHEN** a spec example declares an unknown `x-mock-drop` value such as `hang` or `abort`
- **THEN** the server rejects the spec at load with a clear error

#### Scenario RS.EXT.61: Drop on emission example rejected
- **WHEN** an example declares `x-mock-drop` together with an event-driven or periodic trigger
- **THEN** the server rejects the spec/registration because there is no request-response transport to drop

#### Scenario RS.EXT.62: Drop takes precedence and delay runs first
- **WHEN** a matched example declares both `x-mock-delay` and `x-mock-drop`
- **THEN** the server waits the delay and then drops the connection without sending the declared status, headers, or body
