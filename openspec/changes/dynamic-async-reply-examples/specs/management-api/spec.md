# Spec Delta

## MODIFIED Requirements

### Requirement: Adding a runtime async-driven example
`POST /_mock/examples` SHALL accept AsyncAPI `conditions`, `interval`, `delay`, and `response`, selecting one plane: emission (closed `{$event.*}` template or `interval`) or reply (closed reply-context templates or no conditions). Condition operand form is never rejected by itself; only trigger/plane violations and templated `{$event.name}` identities reject. Mixed contexts, `interval` with conditions, connection-only/literal-only conditions, and HTTP connection conditions return 400.

#### Scenario RS.MAPI.24: Registering a named-event runtime example
- **WHEN** a POST request is sent to `/_mock/examples` with an AsyncAPI target, `response.body`, and `conditions: {'{$event.name}': orderCreated}`
- **THEN** the server registers the message as a live subscription, responds with success and an example ID, and delivers the message when the `orderCreated` event fires

#### Scenario RS.MAPI.25: Scheduling repeated delivery via interval
- **WHEN** a POST request includes `interval: 1000` for an AsyncAPI target
- **THEN** the message is delivered repeatedly at the 1000 ms interval until removed (or the server shuts down)

#### Scenario RS.MAPI.26: Subscribing to the connect and receive built-ins
- **WHEN** a POST request includes `conditions: {'{$event.name}': connect}` or `{'{$event.name}': receive}`
- **THEN** the message is delivered to a consumer when it connects to the channel, or when the channel receives a client message (with the inbound message payload available to templates), respectively

#### Scenario RS.MAPI.33: Targeting delivery by connection
- **WHEN** a POST request includes `conditions` with a `{$connection.*}` condition alongside an event condition on a WS or SignalR target
- **THEN** the registered message is delivered only to the channel's consumers satisfying that connection condition when the event fires

#### Scenario RS.MAPI.36: Async conditions are honored
- **WHEN** a POST request targets an AsyncAPI channel and carries `conditions` referencing the reply context (`{$request.*}`/`{$message.*}`/`{$channel.*}`) with no event condition and no interval
- **THEN** the example is registered as a dynamic reply, not a live event subscription, and is selected on matching inbound messages/requests by the shared reply pipeline (not rejected or silently ignored)

### Requirement: Strict example target validation
`POST /_mock/examples` SHALL validate target and trigger, returning HTTP 400 for violations. OpenAPI requires `path`; AsyncAPI requires `channel` (optional `protocol`); `interval`/`delay` are AsyncAPI-only. Condition operand form is not a validation error; invalid trigger combinations, HTTP connection contexts, out-of-range `response.code` (100..599), templated `{$event.name}` identities, invalid intervals/delays, and `match` are rejected; `response.code` is required.

#### Scenario RS.MAPI.27: Mixing sync and async targeting
- **WHEN** a POST request includes both `path` and `channel`
- **THEN** the server responds with HTTP 400

#### Scenario RS.MAPI.28: match or interval on an OpenAPI target
- **WHEN** a POST request includes `path` with `interval` (or `delay`) but no AsyncAPI target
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

#### Scenario RS.MAPI.82: Invalid reply delay rejected
- **WHEN** a POST request declares a negative, fractional, or greater-than-24h `delay` (or a spec declares an equivalent `x-mock-delay` on a reply example)
- **THEN** the server rejects the request/spec with a clear error instead of overflowing or queuing an unbounded timer

#### Scenario RS.MAPI.84: Templated event identity rejected
- **WHEN** a POST request targets an AsyncAPI channel with an event condition `'{$event.name}': 'order-{$state.tenant}'` (or any other template-containing identity value)
- **THEN** the server responds with HTTP 400 and registers nothing instead of subscribing under the literal template text or a wildcard

#### Scenario RS.MAPI.85: Unclosed template text is literal for classification
- **WHEN** a POST request includes an AsyncAPI target and a literal condition map whose only template-like text is unclosed, e.g. `{"kind":"echo {$message.payload.kind"}`
- **THEN** the server treats it as literal-only, responds with HTTP 400, and registers nothing instead of classifying it as a reply

## ADDED Requirements

### Requirement: Dynamic async reply examples
Dynamic async replies SHALL register for reply-context templates (optionally `{$connection.*}` on WS/SignalR) or no conditions, keyed by protocol/channel, and are selected before static examples in registration order. Conditioned replies skip WS receive snapshots. `once` is atomic/global at match, `ttl` runs from registration, `delay` delays only writes, condition string templates compare exactly, and HTTP applies status/headers (user `Content-Type` wins) while WS/SignalR ignore them.

#### Scenario RS.MAPI.65: Reply-context conditions select a dynamic reply
- **WHEN** a dynamic async reply is registered with conditions on `{$message.payload.*}`, `{$message.headers.*}` (where the transport supplies headers), `{$channel.*}`, `{$request.*}` (where the transport supplies request data), or `{$connection.*}` (WS/SignalR), and a matching inbound message/request arrives
- **THEN** the server selects that example and returns its rendered `response.body`; a non-matching inbound message falls through to the next example without consuming a one-shot example

#### Scenario RS.MAPI.66: First registered dynamic reply wins
- **WHEN** two dynamic reply examples are registered for the same protocol/channel and both match an inbound message, and a static spec reply example also matches
- **THEN** the first registered matching dynamic example is used and the static spec example is not selected

#### Scenario RS.MAPI.67: One-shot error reply falls through to success
- **WHEN** a dynamic reply with `once: true` returns an application-level error payload for a matching request, and a later request matches the same conditions
- **THEN** the first request receives the error payload, the one-shot example is atomically consumed, and the second request selects the next matching dynamic or static reply

#### Scenario RS.MAPI.68: TTL and deletion remove a dynamic reply
- **WHEN** a dynamic reply's TTL elapses or `DELETE /_mock/examples/{id}` is called for it
- **THEN** the example is no longer selected for subsequent inbound messages, and its once marker is removed

#### Scenario RS.MAPI.69: Dynamic reply is isolated by protocol and channel
- **WHEN** a dynamic reply is registered for one AsyncAPI channel/protocol
- **THEN** inbound messages on other channels or protocols (including raw HTTP/WS routes and SignalR hub routes with similar paths) do not select that example; parameterized channel addresses can be narrowed further through `{$channel.*}` conditions

#### Scenario RS.MAPI.70: HTTP async dynamic reply honors status and headers
- **WHEN** a dynamic reply targeting an AsyncAPI `http` channel declares `response.code` in 100..599 and `response.headers`
- **THEN** the HTTP response uses that status code and those rendered headers with the rendered `response.body`; a user-supplied `Content-Type` overrides the adapter default and a missing one defaults to `application/json`

#### Scenario RS.MAPI.71: WebSocket async dynamic reply uses the body payload
- **WHEN** a dynamic reply targeting an AsyncAPI `ws` channel declares `response.code` or `response.headers`
- **THEN** the server writes the rendered `response.body` as the ws frame and ignores `response.code` and `response.headers` (application errors are expressed inside the payload)

#### Scenario RS.MAPI.72: Receive-channel inbound message receives dynamic reply
- **WHEN** an AsyncAPI WS channel is declared with `action: receive`, a dynamic reply is registered with `{$message.payload.kind}: subscribe` returning `{ack: true}`, and a client sends `{"kind":"subscribe"}` to that channel
- **THEN** the server selects and returns `{"ack":true}` for that inbound frame (the receive action does not disable reply processing)

#### Scenario RS.MAPI.73: Conditioned reply does not override receive connect snapshot
- **WHEN** a dynamic reply with reply conditions is registered on a WS `receive` channel and a client connects
- **THEN** the connect-time snapshot still uses the normal receive emission/static example and is not replaced by the conditioned dynamic reply; an unconditional dynamic example (no conditions) retains its existing legacy override of the connect snapshot

#### Scenario RS.MAPI.74: Connection conditions work on WS/SignalR reply path
- **WHEN** a dynamic reply with `{$connection.*}` plus reply-context conditions is registered on a WS or SignalR channel, and an inbound message arrives on a connection satisfying the connection condition
- **THEN** the example matches for that connection only and does not match for a connection with different metadata

#### Scenario RS.MAPI.75: Reply condition string templates are evaluated
- **WHEN** a reply condition has a string template on either side, such as `"type": "{$message.payload.type}"` with inbound payload `{"type":"type"}`, `"{$message.payload.type}": "subscribe"` with payload `{"type":"subscribe"}`, or `"pre-{$message.payload.kind}": "pre-1"` with payload `{"kind":"1"}`
- **THEN** every closed `{$...}` template is interpolated into surrounding literal text, rendered string operands compare with exact string equality, literal strings without `{$...}` are compared as-is, and the condition matches accordingly

#### Scenario RS.MAPI.83: Embedded-template reply condition registers and matches
- **WHEN** a POST request registers a dynamic reply with an embedded-template condition such as `{"pre-{$message.payload.kind}": "pre-{$request.body.type}"}` on an HTTP async channel
- **THEN** the server responds with success, classifies the example as a reply, and selects it for an inbound request whose rendered template sides are equal

#### Scenario RS.MAPI.78: Consumed one-shot survives render error, cancel, and disconnect
- **WHEN** an `once: true` reply is selected and then payload rendering fails, an HTTP client cancels during delay, or a WS/SignalR connection closes before the delayed write
- **THEN** the example remains consumed, no fallback reply is automatically selected after selection, and a later request does not reuse it

#### Scenario RS.MAPI.80: Concurrent one-shot selection is atomic
- **WHEN** concurrent requests/connections match the same `once: true` dynamic reply or static spec reply at the same time
- **THEN** exactly one consumer selects the example and the others fall through to the next matching example; no race allows duplicate selection

#### Scenario RS.MAPI.81: Dynamic HTTP headers are rendered fresh per request
- **WHEN** a dynamic HTTP reply declares a templated header and is matched by two requests with different payload values
- **THEN** each response uses the value rendered from its own match-time payload and the stored example is not mutated or leaked between requests

### Requirement: Async request history recording
Request history SHALL remain inbound-oriented: an AsyncAPI exchange record is created while processing the incoming request, before reply delay or transport write. It is not delayed by reply scheduling and is not updated after actual write, dynamic status/header application, cancellation, or connection close. History response metadata is a recording-time snapshot, not the delayed/dynamic transport reply.

#### Scenario RS.MAPI.79: History records inbound request during reply delay
- **WHEN** a matching AsyncAPI reply has a `delay` and the incoming request has been processed
- **THEN** `GET /_mock/requests` already contains the inbound exchange record while the delayed reply is still pending, and after cancellation or connection close the history record is not rewritten or duplicated
