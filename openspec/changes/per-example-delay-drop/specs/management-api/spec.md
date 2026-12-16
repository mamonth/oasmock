# Spec Delta

## MODIFIED Requirements

### Requirement: Strict example target validation
`POST /_mock/examples` SHALL validate target and trigger, returning HTTP 400 for violations. OpenAPI requires `path`; AsyncAPI requires `channel` (optional `protocol`); `interval` is AsyncAPI-only while `delay` is valid for both sync and async targets. Condition operand form is not a validation error; invalid trigger combinations, HTTP connection contexts, out-of-range `response.code` (100..599 on AsyncAPI), templated `{$event.name}` identities, invalid intervals/delays/drops, and `match` are rejected; `response.code` is required.

#### Scenario RS.MAPI.27: Mixing sync and async targeting
- **WHEN** a POST request includes both `path` and `channel`
- **THEN** the server responds with HTTP 400

#### Scenario RS.MAPI.28: match or interval on an OpenAPI target
- **WHEN** a POST request includes `path` with `interval` (not `delay`) but no AsyncAPI target
- **THEN** the server responds with HTTP 400

#### Scenario RS.MAPI.29: Dual or invalid triggers
- **WHEN** a POST request includes both `interval` and any `conditions`, or an `interval` that is not a positive integer
- **THEN** the server responds with HTTP 400

#### Scenario RS.MAPI.35: Non-event match on an async target
- **WHEN** a POST request includes an AsyncAPI target and `conditions` referencing only `{$connection.*}` (or literal values) with no closed `{$event.*}` or reply-context template, including unclosed `{$` template-like literal text
- **THEN** the server responds with HTTP 400 and registers nothing (a runtime example needs a trigger; a connection-only/literal-only match has none)

#### Scenario RS.MAPI.37: Legacy match field rejected
- **WHEN** a POST request to `/_mock/examples` includes a `match` field
- **THEN** the server responds with HTTP 400 and registers nothing (the `match` field is removed; use `conditions`)

#### Scenario RS.MAPI.63: Mixed event and reply contexts rejected
- **WHEN** a POST request includes an AsyncAPI target and `conditions` mixing `{$event.name}` with `{$message.payload.*}` (or another reply context)
- **THEN** the server responds with HTTP 400 and registers nothing

#### Scenario RS.MAPI.64: Interval with reply conditions rejected
- **WHEN** a POST request includes an AsyncAPI target, `interval > 0`, and `conditions` referencing the reply context
- **THEN** the server responds with HTTP 400 and registers nothing (periodic emission is single-trigger)

#### Scenario RS.MAPI.76: Invalid AsyncAPI response code rejected
- **WHEN** a POST request targets an AsyncAPI channel and declares `response.code` outside 100..599 (e.g. `-1`, `99`, `600`, `1000`)
- **THEN** the server responds with HTTP 400 and registers nothing

#### Scenario RS.MAPI.77: Connection condition on HTTP target rejected
- **WHEN** a POST request targets an HTTP AsyncAPI channel and any condition references `{$connection.*}` (alone, with event conditions, or with reply conditions)
- **THEN** the server responds with HTTP 400 and registers nothing (HTTP has no persistent connection context)

#### Scenario RS.MAPI.82: Invalid delay rejected
- **WHEN** a POST request declares a negative, fractional, unparseable, or greater-than-24h `delay` (number or duration string), or a spec declares an equivalent invalid `x-mock-delay`
- **THEN** the server rejects the request/spec with a clear error instead of overflowing or queuing an unbounded timer

#### Scenario RS.MAPI.84: Templated event identity rejected
- **WHEN** a POST request targets an AsyncAPI channel with an event condition `'{$event.name}': 'order-{$state.tenant}'` (or any other template-containing identity value)
- **THEN** the server responds with HTTP 400 and registers nothing instead of subscribing under the literal template text or a wildcard

#### Scenario RS.MAPI.85: Unclosed template text is literal for classification
- **WHEN** a POST request includes an AsyncAPI target and a literal condition map whose only template-like text is unclosed, e.g. `{"kind":"echo {$message.payload.kind"}`
- **THEN** the server treats it as literal-only, responds with HTTP 400, and registers nothing instead of classifying it as a reply

#### Scenario RS.MAPI.86: Delay is accepted on an OpenAPI sync target
- **WHEN** a POST request targets an OpenAPI path and includes a valid top-level `delay`
- **THEN** the server registers the dynamic example and applies that delay to matching HTTP responses

#### Scenario RS.MAPI.87: Duration string and drop validation
- **WHEN** a POST request includes `delay` as a duration string such as `"1500ms"`/`"2s"` (rounded to whole ms) or includes top-level `drop` equal to `reset`/`close`
- **THEN** the server accepts valid values and rejects unknown `drop` values or invalid duration strings with HTTP 400

#### Scenario RS.MAPI.88: Drop on an emission target rejected
- **WHEN** a POST request combines `drop` with an event-driven or periodic AsyncAPI example
- **THEN** the server responds with HTTP 400 and registers nothing

## ADDED Requirements

### Requirement: Request history delay and dropped response
Request history items SHALL include the effective delay in milliseconds when a delay was applied, and a dropped exchange SHALL record `responseCode: 0` because no response was written. History SHALL NOT add `durationMs`, `responseWritten`, or `drop` fields, and request-stream changes remain out of scope.

#### Scenario RS.MAPI.89: History records effective delay
- **WHEN** a mocked response or push is delivered with an effective delay greater than zero
- **THEN** the recorded history item exposes that delay in milliseconds

#### Scenario RS.MAPI.90: Dropped exchange records zero response code
- **WHEN** a matched HTTP, WS, SignalR, or RPC example drops the transport instead of writing a response
- **THEN** the history item records `responseCode: 0` and exposes no written response body/status

### Requirement: Synchronous management endpoints ignore global delay
Management endpoints SHALL never inherit the server-wide `--delay` setting. Requests to synchronous `/_mock/*` endpoints SHALL complete without adding the global delay.

#### Scenario RS.MAPI.91: Management request not delayed by global delay
- **WHEN** the server runs with a non-zero `--delay` and a client calls `GET /_mock/requests` or `POST /_mock/examples`
- **THEN** the management response is returned without waiting for the global delay
