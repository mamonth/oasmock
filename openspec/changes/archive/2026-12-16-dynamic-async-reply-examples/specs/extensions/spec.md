# Spec Delta

## MODIFIED Requirements

### Requirement: Fail-closed match evaluation
An `x-mock-match` condition referencing an unavailable expression source SHALL fail closed (no match) and log a warning in verbose mode; this covers whole-string expressions and embedded `{$...}` templates in keys and string values. A failed condition does not consume a one-shot example. `{$connection.*}` resolves on WS/SignalR replies and is rejected on HTTP registration; raw WS frames supply no `{$message.headers.*}`.

#### Scenario RS.EXT.29: Event context unavailable in reply path
- **WHEN** a sync example references `{$event.*}`, a reply-path example references a source unavailable for its transport (e.g. `{$message.headers.*}` on a raw WS frame), or a condition template (whole or embedded) references an unavailable source
- **THEN** the condition never matches and the server logs a verbose-mode warning rather than erroring; a `once` example is not consumed by that failed match

#### Scenario RS.EXT.54: Reply connection context availability
- **WHEN** a WS or SignalR reply example references `{$connection.id}`, `{$connection.channel}`, `{$connection.path}`, `{$connection.query.<key>}`, or `{$connection.header.<key>}`
- **THEN** those values resolve from the connection metadata captured at upgrade; an HTTP target with any `{$connection.*}` condition is rejected at registration with HTTP 400 instead of being evaluated

### Requirement: Event-driven example classification
The mock server SHALL classify an example as event-driven when `x-mock-match` contains a closed `{$event.*}` template, periodically driven when it declares `x-mock-interval`, and otherwise as a reply. Mixed closed event/reply templates and `x-mock-interval` with any match are load errors. A `{$event.name}` identity value MUST be a template-free literal string; any value containing a closed `{$...}` template (whole or embedded) is rejected at load and runtime registration (HTTP 400).

#### Scenario RS.EXT.20: Rejecting mixed match contexts
- **WHEN** a spec example's `x-mock-match` contains both `{$event.name}` and `{$message.payload.kind}` conditions in the same map
- **THEN** the server rejects the spec at load with a clear error

#### Scenario RS.EXT.28: Rejecting dual triggers
- **WHEN** a spec example declares both `x-mock-interval` and an `{$event.name}` match condition
- **THEN** the server rejects the spec at load with a clear error (any `x-mock-match` alongside `x-mock-interval`, event-driven or not, is a load error)

#### Scenario RS.EXT.33: Rejecting a non-literal event identity
- **WHEN** a spec example has `x-mock-match: {'{$event.name}': '{$state.envName}'}` or `{'{$event.name}': 'order-{$state.tenant}'}`
- **THEN** the server rejects the spec at load with a clear error instead of registering a subscription keyed by the literal template/expression string

#### Scenario RS.EXT.47: Embedded templated event identity is rejected
- **WHEN** an event-driven example declares `x-mock-match: {'{$event.name}': 'order-{$state.tenant}'}`
- **THEN** the server rejects the spec at load and the equivalent runtime registration with a clear identity error instead of subscribing under the literal template string or a wildcard

#### Scenario RS.EXT.34: Wildcard identity without an {$event.name} pin
- **WHEN** an event-driven match references the event context only through condition values (no `{$event.name}` condition), e.g. `'{$connection.id}': '{$event.connectionId}'` or `'{$event.kind}': 'order-{$state.kind}'`
- **THEN** the example is registered as event-driven with a wildcard identity that evaluates against every fired event

## ADDED Requirements

### Requirement: Periodic emission timing extension x-mock-interval
The mock server SHALL support `x-mock-interval` (positive integer milliseconds) on an async example to emit it repeatedly at that cadence. `x-mock-interval` is not an event identity; it marks a periodically driven example. Fractional values and non-positive intervals SHALL be rejected at load rather than silently truncated, and periodic examples SHALL honor `x-mock-skip`.

#### Scenario RS.EXT.22: Interval-driven periodic emission
- **WHEN** an async example declares `x-mock-interval: 1000`
- **THEN** the server emits the message to the channel's consumers roughly every 1000 ms until the example is removed or the server shuts down

#### Scenario RS.EXT.35: Rejecting a fractional x-mock-interval
- **WHEN** an async example declares `x-mock-interval: 2.5` (a fractional millisecond value)
- **THEN** the server rejects the spec at load with a clear error instead of truncating to 2 ms

#### Scenario RS.EXT.37: Skipping a periodically driven example
- **WHEN** a periodically driven example declares `x-mock-skip` and a consumer is connected to its channel
- **THEN** the server never emits the example's message while the skip flag is set

### Requirement: Reply and emission timing extension x-mock-delay
`x-mock-delay` (integer ms, default 0) SHALL delay event emission or a send-reply write after its match. It is not an event identity. Fractional, negative, or reply delays above 86,400,000 ms (24h) are rejected at load. Reply rendering happens at match time; only the write is delayed. Condition keys and string condition values are evaluated as string templates (see `Condition string template evaluation`); event identity values containing any template are rejected.

#### Scenario RS.EXT.36: Rejecting a fractional x-mock-delay
- **WHEN** an async example declares `x-mock-delay: 2.5`
- **THEN** the server rejects the spec at load with a clear error instead of silently dropping the delay

#### Scenario RS.EXT.23: Delayed event emission
- **WHEN** an async-driven example declares `x-mock-delay: 150` and its event fires
- **THEN** the server emits the message 150 ms after the fire

#### Scenario RS.EXT.30: Reply-path condition string templates are evaluated
- **WHEN** a reply-path `x-mock-match` condition contains a string template on either side (e.g. `"pre-{$message.payload.kind}": "pre-1"`, `"type": "{$message.payload.type}"`, or `"{$message.payload.type}": "type"`)
- **THEN** every closed `{$...}` template is interpolated into the surrounding string and rendered string operands are compared as strings; an evaluation failure fails closed and logs in verbose mode

#### Scenario RS.EXT.48: Delayed send-reply write
- **WHEN** a static async send-reply example declares `x-mock-delay: 150` and matches an inbound message
- **THEN** the server renders the payload and response headers at match time and writes the reply 150 ms after the match

#### Scenario RS.EXT.49: Rejecting an out-of-range reply delay
- **WHEN** a send-reply example declares `x-mock-delay` greater than 86,400,000 ms (or a management request declares an equivalent `delay`)
- **THEN** the server rejects the spec/request with a clear error (load error / HTTP 400)

### Requirement: Condition string template evaluation
`x-mock-match` condition keys and string values SHALL be evaluated as string templates: every closed `{$...}` token is interpolated into surrounding literal text; unmatched/unclosed `{$` remains literal. Rendered strings compare with exact string equality, string-vs-number keeps numeric coercion, schema objects keep typed keys. Classification inspects only closed template tokens; missing sources/errors fail closed without consuming `once`.

#### Scenario RS.EXT.50: Embedded templates in condition keys and values
- **WHEN** a condition uses embedded templates on either or both sides, such as `{"pre-{$message.payload.kind}": "pre-1"}` or `{"{$message.payload.kind}-{$message.payload.b}": "1-1"}`
- **THEN** every closed template token is rendered as a string (non-string values JSON-encoded) and the condition matches when the rendered sides are equal

#### Scenario RS.EXT.51: Rendered string operands use exact string equality
- **WHEN** a condition compares rendered strings such as `"042"` and `"42"`, while another condition compares a string `"042"` with the number `42`
- **THEN** the string-vs-string condition does not match, while the string-vs-number comparison keeps existing numeric coercion and matches

#### Scenario RS.EXT.52: Unclosed template-like text remains literal
- **WHEN** a condition contains unmatched/unclosed text such as `"echo {$message.payload.kind"` without a closing brace
- **THEN** it is treated as literal text, is not classified as a reply/event/connection context reference, and does not match by template evaluation

#### Scenario RS.EXT.53: JSON-schema conditions preserve typed keys and render embedded templates
- **WHEN** a JSON-schema condition uses a whole-string expression key such as `{$event.data}` for an object schema, or an embedded-template key such as `pre-{$message.payload.kind}` for a string schema
- **THEN** the whole-string expression key retains its evaluated JSON type for schema validation, while the embedded-template key is rendered as a string and validated against the schema

## REMOVED Requirements

### Requirement: Timing extensions x-mock-interval and x-mock-delay
The mock server SHALL support `x-mock-interval` (positive integer ms) on an async example to emit it repeatedly at that cadence, and `x-mock-delay` (integer ms, default 0) to delay emission after an event fire. Neither is an event identity; `x-mock-interval` marks a periodically driven example. Timing values SHALL be integral milliseconds: a fractional value SHALL be rejected at load rather than silently truncated, and a periodically driven example SHALL honor `x-mock-skip` like every other example.

#### Scenario RS.EXT.22: Interval-driven periodic emission
- **WHEN** an async example declares `x-mock-interval: 1000`
- **THEN** the server emits the message to the channel's consumers roughly every 1000 ms until the example is removed or the server shuts down

#### Scenario RS.EXT.35: Rejecting a fractional x-mock-interval
- **WHEN** an async example declares `x-mock-interval: 2.5` (a fractional millisecond value)
- **THEN** the server rejects the spec at load with a clear error instead of truncating to 2 ms

#### Scenario RS.EXT.36: Rejecting a fractional x-mock-delay
- **WHEN** an async example declares `x-mock-delay: 2.5`
- **THEN** the server rejects the spec at load with a clear error instead of silently dropping the delay

#### Scenario RS.EXT.37: Skipping a periodically driven example
- **WHEN** a periodically driven example declares `x-mock-skip` and a consumer is connected to its channel
- **THEN** the server never emits the example's message while the skip flag is set

#### Scenario RS.EXT.23: Delayed event emission
- **WHEN** an async-driven example declares `x-mock-delay: 150` and its event fires
- **THEN** the server emits the message 150 ms after the fire

#### Scenario RS.EXT.30: Reply-path condition values stay literal
- **WHEN** an `x-mock-match` condition key references the reply context (`{$request.*}`/`{$message.*}`/`{$channel.*}`) and its value is a full runtime-expression string
- **THEN** the value is compared as a literal string, never pre-resolved (only conditions whose key references `{$event.*}` or `{$connection.*}` pre-resolve full-expression values)

**Reason**: The original timing requirement mixed periodic emission and delay; reply delivery now requires split timing semantics including reply-delay bounds, match-time rendering, and templated condition operands with exact string comparison.

**Migration**: No spec author migration is required for `x-mock-interval`/`x-mock-delay` declarations except out-of-range reply delays and templated event identities now fail validation. Conditions with embedded `{$...}` text are now interpolated; string-vs-string comparison is exact, while string-vs-number keeps numeric coercion.
