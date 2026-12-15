# Spec Delta

## MODIFIED Requirements

### Requirement: Fail-closed match evaluation
An `x-mock-match` condition that references an expression source unavailable in the evaluation context SHALL fail closed (the example does not match) and, in verbose mode, SHALL log a warning. `{$connection.*}` is available on WS/SignalR reply contexts and rejected for HTTP reply registrations before evaluation; raw WS frames do not supply `{$message.headers.*}`. A failed/unavailable condition does not consume a one-shot example.

#### Scenario RS.EXT.29: Event context unavailable in reply path
- **WHEN** a sync example references `{$event.*}` or a reply-path example references a source unavailable for its transport (e.g. `{$message.headers.*}` on a raw WS frame)
- **THEN** the condition never matches and the server logs a verbose-mode warning rather than erroring; a `once` example is not consumed by that failed match

#### Scenario RS.EXT.40: Reply connection context availability
- **WHEN** a WS or SignalR reply example references `{$connection.id}`, `{$connection.channel}`, `{$connection.path}`, `{$connection.query.<key>}`, or `{$connection.header.<key>}`
- **THEN** those values resolve from the connection metadata captured at upgrade; an HTTP target with any `{$connection.*}` condition is rejected at registration with HTTP 400 instead of being evaluated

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
`x-mock-delay` (integer ms, default 0) SHALL delay event emission or a send-reply write after its match. It is not an event identity. Fractional, negative, or reply delays above 86,400,000 ms (24h) are rejected at load. Reply rendering happens at match time; only the write is delayed. Reply condition values that are full runtime expressions are evaluated before comparison.

#### Scenario RS.EXT.36: Rejecting a fractional x-mock-delay
- **WHEN** an async example declares `x-mock-delay: 2.5`
- **THEN** the server rejects the spec at load with a clear error instead of silently dropping the delay

#### Scenario RS.EXT.23: Delayed event emission
- **WHEN** an async-driven example declares `x-mock-delay: 150` and its event fires
- **THEN** the server emits the message 150 ms after the fire

#### Scenario RS.EXT.30: Reply-path condition values are evaluated
- **WHEN** a reply-path `x-mock-match` condition key references the reply context (`{$request.*}`/`{$message.*}`/`{$channel.*}`) and its value is a full runtime-expression string (e.g. `"type": "{$message.payload.type}"`)
- **THEN** the value expression is evaluated and compared against the evaluated key/context value (not treated as the literal expression string); an evaluation failure fails closed and logs in verbose mode

#### Scenario RS.EXT.38: Delayed send-reply write
- **WHEN** a static async send-reply example declares `x-mock-delay: 150` and matches an inbound message
- **THEN** the server renders the payload and response headers at match time and writes the reply 150 ms after the match

#### Scenario RS.EXT.39: Rejecting an out-of-range reply delay
- **WHEN** a send-reply example declares `x-mock-delay` greater than 86,400,000 ms (or a management request declares an equivalent `delay`)
- **THEN** the server rejects the spec/request with a clear error (load error / HTTP 400)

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

**Reason**: The original timing requirement mixed periodic emission and delay; reply delivery now requires split timing semantics including reply-delay bounds, match-time rendering, and expression-valued reply conditions.

**Migration**: No spec author migration is required; existing `x-mock-interval` and `x-mock-delay` declarations keep their behavior except out-of-range reply delays and expression-valued reply conditions now follow the new rules.
