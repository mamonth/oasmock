## Purpose

HTTP management API for runtime control of the OASMock server, allowing dynamic addition of mock examples (OpenAPI and AsyncAPI targets with match/interval/delay), retrieval of request history, and a type-discriminated event resource to fire events.

## Requirements

### Requirement: Management API availability
The mock server SHALL provide an HTTP API for runtime management under the `/_mock` path prefix according to [openapi](../../../../openapi.yaml) spec

#### Scenario RS.MAPI.1: Accessing management endpoints
- **WHEN** the mock server is running
- **THEN** endpoints `/_mock/examples` and `/_mock/requests` are accessible

#### Scenario RS.MAPI.92: Removed legacy management aliases return 404
- **WHEN** a request is sent to a removed legacy management path such as `/_mock/ws/*` or `/_mock/events/fire`
- **THEN** the server responds with HTTP 404

### Requirement: Add example endpoint
The mock server SHALL provide `POST /_mock/examples` to add a custom mock example.

#### Scenario RS.MAPI.2: Adding a simple example
- **WHEN** a POST request is sent to `/_mock/examples` with a valid `AddExampleRequest` JSON body
- **THEN** the server stores the example and responds with `AddExampleResponse` containing success and an example ID

#### Scenario RS.MAPI.3: Adding a conditional example
- **WHEN** the request includes `conditions` object with runtime expressions
- **THEN** the server stores the example and will match it only when conditions are satisfied

#### Scenario RS.MAPI.4: Adding a one-time example
- **WHEN** the request includes `once: true`
- **THEN** the server stores the example as one-time (disposed after first match)

#### Scenario RS.MAPI.5: Adding an example with validation disabled
- **WHEN** the request includes `validate: false`
- **THEN** the server does not validate the example data against the OpenAPI schema

#### Scenario RS.MAPI.34: Response body validation default
- **WHEN** `validate` is omitted (defaults to true) and the response body does not match the route's OpenAPI schema
- **THEN** the server responds with HTTP 400

#### Scenario RS.MAPI.6: Invalid request body
- **WHEN** the request body is missing required fields or malformed
- **THEN** the server responds with HTTP 400

### Requirement: Add example with TTL
The `AddExampleRequest` SHALL accept an optional `ttl` field (integer seconds).

#### Scenario RS.MAPI.16: Adding an example with TTL
- **WHEN** a POST request is sent to `/_mock/examples` with `ttl: 1`
- **THEN** the server accepts the request and stores the TTL value alongside the example

#### Scenario RS.MAPI.17: TTL field validation — negative value
- **WHEN** a POST request is sent to `/_mock/examples` with `ttl: -1`
- **THEN** the server responds with HTTP 400

#### Scenario RS.MAPI.18: TTL field is optional (omitted)
- **WHEN** a POST request is sent to `/_mock/examples` without a `ttl` field
- **THEN** the server accepts the request and the example has no expiration

### Requirement: Request history endpoint
The mock server SHALL provide `GET /_mock/requests` to retrieve request history, filtered, ordered by sequence, and paginated.

#### Scenario RS.MAPI.7: Retrieving all requests
- **WHEN** a GET request is sent to `/_mock/requests` without query parameters
- **THEN** the server responds with up to 1000 most recent requests, newest first

#### Scenario RS.MAPI.8: Filtering by path
- **WHEN** a `path` query parameter is provided
- **THEN** the server returns only requests matching that path exactly

#### Scenario RS.MAPI.9: Filtering by method
- **WHEN** a `method` query parameter is provided (an HTTP method or `async`)
- **THEN** the server returns only requests with that method

#### Scenario RS.MAPI.10: Pagination with limit and offset
- **WHEN** `limit` and `offset` query parameters are provided
- **THEN** the server returns at most `limit` requests starting from `offset` in the requested order

#### Scenario RS.MAPI.11: Filtering by time range
- **WHEN** `time_from` and/or `time_till` query parameters are provided (milliseconds since epoch, inclusive)
- **THEN** the server returns only requests within the specified time range

#### Scenario RS.MAPI.12: Limit exceeding maximum
- **WHEN** `limit` is greater than 1000
- **THEN** the server caps the limit to 1000

### Requirement: Request history data format
The request history SHALL include timestamp, URL, method, headers, parsed body, sequence, protocol, direction, resolved path (omitted when equal to the route path), and response code.

#### Scenario RS.MAPI.13: Request history item structure
- **WHEN** a request is processed by the mock server
- **THEN** an entry is added to history containing `ts`, `url`, `method`, `headers`, and `body` fields

#### Scenario RS.MAPI.51: Request history item metadata
- **WHEN** a request history item is returned by `/_mock/requests`
- **THEN** it also contains `seq`, `protocol`, `direction`, and `responseCode`, plus `resolvedPath` when it differs from the route path

### Requirement: Example response format
The `AddExampleRequest` and `AddExampleResponse` SHALL follow the schemas defined in openapi.yaml.

#### Scenario RS.MAPI.14: AddExampleRequest validation
- **WHEN** a request includes `path` (string) and `response` (ExampleResponse) fields
- **AND** optional fields `method`, `once`, `validate`, `conditions`
- **THEN** the request is considered valid

#### Scenario RS.MAPI.15: ExampleResponse structure
- **WHEN** an example response is provided
- **THEN** it includes `code` (integer), `headers` (object), and `body` (any JSON value)

### Requirement: Add example targeting an AsyncAPI route
The mock server SHALL accept a route identifier that resolves to an AsyncAPI channel/operation (protocol + address, and HTTP method/action when applicable) in `POST /_mock/examples`, with the same storage, matching, once/TTL, conditions, and validation semantics as OpenAPI routes. The AsyncAPI target vocabulary SHALL also cover channels served by a SignalR hub: an example may target a hub channel address (e.g. `/qoden/OpenOrders`) with an event/interval/condition trigger, and the server SHALL deliver into that hub's open streams when the trigger fires.

#### Scenario RS.MAPI.19: Adding a dynamic example for an AsyncAPI channel
- **WHEN** a POST request is sent to `/_mock/examples` with an AsyncAPI route identifier (protocol `ws`/`http` and a channel address)
- **THEN** the server stores the example for that channel and responds with `AddExampleResponse` containing success and an example ID

#### Scenario RS.MAPI.38: Adding a dynamic example for a SignalR hub channel
- **WHEN** a POST request is sent to `/_mock/examples` targeting a channel served by a SignalR hub (e.g. `/qoden/OpenOrders`) with an event/interval/condition trigger
- **THEN** the server resolves the target to the hub channel, registers the example, responds with success and an example ID, and delivers into the hub channel's open streams when the trigger fires (matching raw-ws delivery semantics)

#### Scenario RS.MAPI.20: Dynamic example used by AsyncAPI traffic
- **WHEN** a ws/http message arrives for an AsyncAPI channel that has a dynamic example with matching conditions
- **THEN** the server selects the dynamic example using the same selection pipeline as spec examples

#### Scenario RS.MAPI.21: No matching AsyncAPI route
- **WHEN** a POST request is sent to `/_mock/examples` with an AsyncAPI route identifier that does not match any loaded channel (raw ws/http or SignalR hub)
- **THEN** the server responds with HTTP 400 (no matching route)

### Requirement: SignalR hub consumers are addressable by path
For a hub served at a parameterized path (e.g. `x-signalr.path: /frontoffice/ws/account/{accountId}`), the management API consumer surface SHALL let a caller discover the concrete upgrade path (including path-parameter values such as a per-account `accountId`) of each SignalR connection, so a targeted async push can select the connections of one logical account on a shared hub channel.

#### Scenario RS.MAPI.39: Discovery exposes the hub path value
- **WHEN** a management request lists consumers of a hub channel and multiple SignalR consumers are connected over distinct per-account paths
- **THEN** each consumer record includes the path-parameter value identifying its account, enabling a targeted push to exactly one account's stream

### Requirement: Fire an event on the event bus
The management API SHALL expose `POST /_mock/events` to fire a named event ad-hoc. The request SHALL carry a required `name` identity (the `{$event.name}` matched by event-driven examples), along with optional `payload`, `delay`, and `global` fields, reusing the event broker and its delay semantics (per `event-driver`). The success response SHALL carry `success` and the fired event `name`. A request missing `name` SHALL be rejected with HTTP 400.

#### Scenario RS.MAPI.22: Firing an event via management API
- **WHEN** a `POST /_mock/events` request fires a named event with `name`, a payload, and an optional delay
- **THEN** the server delivers it like a spec-triggered event (immediately or after the delay) to matching event-driven message examples

#### Scenario RS.MAPI.23: Fire-event payload templating
- **WHEN** an ad-hoc fired event payload contains `{$state.*}` or `{$env.*}` expressions
- **THEN** they are evaluated against the schema's isolated state namespace and environment before delivery

#### Scenario RS.MAPI.32: Invalid event type
- **WHEN** a `POST /_mock/events` request omits the required `name` identity
- **THEN** the server responds with HTTP 400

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

### Requirement: Removing a dynamic example
The mock server SHALL provide `DELETE /_mock/examples/{exampleId}` to remove a dynamically added example and cancel any recurring delivery registered under that example ID.

#### Scenario RS.MAPI.30: Removing a dynamic example
- **WHEN** a DELETE request is sent to `/_mock/examples/{exampleId}` for an existing example
- **THEN** the server removes the example, stops any recurring delivery, and responds with success

#### Scenario RS.MAPI.31: Removing an unknown example
- **WHEN** a DELETE request is sent to `/_mock/examples/{unknownId}` that does not exist
- **THEN** the server responds with HTTP 404

### Requirement: Parsed and raw request bodies in history
The request history item SHALL expose the parsed request body under `body` and the original body text under `rawBody`. For `application/x-www-form-urlencoded` requests `body` SHALL be a map of decoded fields; for JSON requests `body` SHALL remain the JSON value. `rawBody` SHALL be omitted when the request has no body.

#### Scenario RS.MAPI.40: Parsed form body and raw body in history
- **WHEN** a form-urlencoded request is processed
- **THEN** the history item `body` contains the parsed fields such as `newClientOrderId` and `quantity`
- **AND** `rawBody` contains the original encoded body text

#### Scenario RS.MAPI.41: JSON request history is unchanged
- **WHEN** a JSON request is processed
- **THEN** the history item `body` remains the JSON value
- **AND** `rawBody` contains the original JSON text

#### Scenario RS.MAPI.42: Body-less request history
- **WHEN** a request with no body is processed
- **THEN** the history item `body` is null
- **AND** `rawBody` is omitted

### Requirement: Request history ordering and cursor
History results SHALL be ordered by the monotonic `seq` sourced from the same global sequence as the live management stream and anchored to the exchange's `request.accepted` event. Because other live events share the sequence, history `seq` values SHALL be treated as sparse and opaque. `from_seq` SHALL be an exclusive direction-aware cursor.

#### Scenario RS.MAPI.53: Default ordering returns newest first
- **WHEN** `order` is omitted
- **THEN** results are returned in descending `seq` order (newest first)

#### Scenario RS.MAPI.54: Explicit ascending order
- **WHEN** `order=asc`
- **THEN** results are returned in ascending `seq` order (oldest first)

#### Scenario RS.MAPI.48: Cursor paging with from_seq
- **WHEN** `from_seq` is provided
- **THEN** `order=asc` returns records with `seq > from_seq` and `order=desc` returns records with `seq < from_seq`, without losing or duplicating records that share a millisecond timestamp

#### Scenario RS.MAPI.106: History seq comes from the accepted live event
- **WHEN** a mock request is accepted with stream sequence `N`, other stream events consume later sequence values, and the exchange later completes
- **THEN** the stored history record has `seq: N`, and `GET /_mock/requests` orders records by these sparse accepted sequence values while `from_seq` continues to page without loss or duplication

#### Scenario RS.MAPI.107: History order follows acceptance order
- **WHEN** request A is accepted before request B but B completes before A
- **THEN** ascending history order lists A before B because each record carries its acceptance sequence

### Requirement: Request history path filters
History SHALL support glob and prefix path filters matching the resolved request path.

#### Scenario RS.MAPI.55: Filtering by path glob
- **WHEN** a `path_glob` query parameter is provided
- **THEN** the server returns only records whose resolved path matches the glob, where `*` matches any characters including `/`

#### Scenario RS.MAPI.43: Filtering by path prefix
- **WHEN** a `path_prefix` query parameter is provided
- **THEN** the server returns only records whose resolved path starts with that prefix

### Requirement: Request history field filters
History SHALL support filtering on protocol, response code, body fields, and query fields.

#### Scenario RS.MAPI.44: Filtering by protocol
- **WHEN** a `protocol` query parameter is provided (`http`, `ws`, or `signalr`)
- **THEN** the server returns only records recorded for that protocol

#### Scenario RS.MAPI.45: Filtering by response code
- **WHEN** a `response_code` query parameter is provided
- **THEN** the server returns only records whose response status code equals that value

#### Scenario RS.MAPI.46: Filtering by JSON body field
- **WHEN** a `body.<field>` query parameter is provided and the record body is JSON
- **THEN** the server returns only records whose value at the dotted field path equals the parameter value

#### Scenario RS.MAPI.47: Filtering by form body field
- **WHEN** a `body.<field>` query parameter is provided and the record body is `application/x-www-form-urlencoded`
- **THEN** the server returns only records whose form field named by the literal remainder of the parameter equals the value

#### Scenario RS.MAPI.52: Filtering by query field
- **WHEN** a `query.<field>` query parameter is provided
- **THEN** the server returns only records whose raw query contains that field with the value

### Requirement: Request history query validation
Malformed request-history query parameters SHALL be rejected with HTTP 400.

#### Scenario RS.MAPI.49: Invalid query parameter
- **WHEN** a request-history parameter has an invalid value (for example non-numeric `time_from`, `from_seq`, `offset`, `limit`, or `response_code`, or an unknown `order` or `protocol`)
- **THEN** the server responds with HTTP 400 and returns no history page

### Requirement: Management traffic excluded from request history
The server SHALL NOT record requests to management endpoints under `/_mock/` in request history.

#### Scenario RS.MAPI.50: Management request not recorded
- **WHEN** a client calls any `/_mock/*` management endpoint
- **THEN** that call does not appear in `GET /_mock/requests`

### Requirement: State management endpoints

The management API SHALL expose state read/write/clear endpoints under the
`/_mock` prefix. The namespace SHALL be the schema prefix; the empty prefix
SHALL be the empty namespace (no sentinel token). State keys SHALL be path-aware
in the same way as `x-mock-set-state` keys.

#### Scenario RS.MAPI.56: Listing all state

- **WHEN** a GET request is sent to `/_mock/state`
- **THEN** the server returns an object keyed by the namespaces that currently
  exist, serializing the empty prefix under the `""` key when the empty
  namespace holds values (no sentinel token is introduced)

#### Scenario RS.MAPI.57: Reading one namespace

- **WHEN** a GET request is sent to `/_mock/state/{namespace}`
- **THEN** the server returns that namespace's key-value state (empty object
  when the namespace has no values)

#### Scenario RS.MAPI.58: Setting a state key

- **WHEN** a POST request is sent to `/_mock/state/{namespace}` with
  `{"values": {"orders.account-1": [...]}}`
- **THEN** the server stores the value at the nested path `orders` →
  `account-1` and responds with `{"success": true}`

#### Scenario RS.MAPI.59: Clearing one namespace

- **WHEN** a DELETE request is sent to `/_mock/state/{namespace}`
- **THEN** every key in that namespace is removed

#### Scenario RS.MAPI.60: Clearing all state

- **WHEN** a DELETE request is sent to `/_mock/state`
- **THEN** every namespace and key is removed

### Requirement: State value size limit

A state write request SHALL be limited to 1 MiB. An oversized write SHALL be
rejected with HTTP 413 and SHALL NOT mutate state. Malformed JSON, a missing or
empty `values` map, or a blank key SHALL be rejected with HTTP 400.

#### Scenario RS.MAPI.61: Rejecting an oversized state value

- **WHEN** a management state write request body exceeds 1 MiB
- **THEN** the server responds with HTTP 413 and leaves state unchanged

#### Scenario RS.MAPI.62: Rejecting an invalid state write

- **WHEN** a management state write has malformed JSON, omits `values`, has an
  empty `values` map, or contains a blank key
- **THEN** the server responds with HTTP 400

### Requirement: Empty namespace state write route alias

The empty-namespace state write endpoint SHALL be addressable at both `POST
/_mock/state` and `POST /_mock/state/`, while `GET` and `DELETE /_mock/state`
retain collection-wide semantics.

#### Scenario RS.MAPI.93: Writing the empty namespace with or without trailing slash

- **WHEN** POST requests with a `values` body are sent to `/_mock/state` and
  `/_mock/state/`
- **THEN** both address the empty namespace and store the values there

### Requirement: State write values operations

`values` SHALL map path-aware keys to plain JSON values or operator objects
reusing `x-mock-set-state` semantics: `value` wraps a value, `increment` adds a
numeric delta, `append` appends an array, `merge` shallow-merges an object, and
plain `null` deletes the key. Multiple operator keys SHALL follow the fixed
precedence `append` < `merge` < `increment` < `value` with a warning. A map
without an operator key SHALL be stored as a plain object.

#### Scenario RS.MAPI.94: Applying plain values and explicit value wrappers

- **WHEN** a management state write sends `values` containing a plain value
  under `depth.lastUpdateId` and an explicit `{"value": {...}}` under
  `depth.TONUSDT`
- **THEN** each key is stored at its nested path and the server responds with
  success

#### Scenario RS.MAPI.95: Incrementing a key through values

- **WHEN** `values` sends `{"depth.counter": {"increment": 1}}` and that key
  holds numeric value 41
- **THEN** the server stores 42 for that key

#### Scenario RS.MAPI.96: Applying append and merge operators

- **WHEN** `values` applies `append` to an existing array and `merge` to an
  existing object
- **THEN** the array receives the appended items, the object shallow-merges the
  payload, and missing targets are created with the payload's type

#### Scenario RS.MAPI.97: Distinguishing plain null deletion from explicit null

- **WHEN** `values` sends a plain `null` for one key and `{"value": null}` for
  another key
- **THEN** the plain `null` deletes its key while the explicit `value: null`
  stores JSON `null`

#### Scenario RS.MAPI.98: Multiple operators follow fixed precedence

- **WHEN** one value map contains both `merge` and `increment`
- **THEN** the server applies `increment` (the last in the fixed precedence) and
  logs a warning about the conflicting operators

### Requirement: State write template evaluation

Keys and values of a management state write SHALL evaluate runtime expressions
with the same semantics as `x-mock-set-state`, resolving against a pre-apply
snapshot of the target namespace's state and environment variables only.
Dynamic key segments SHALL be resolved and escaped as a single path segment.
Whole-expression values SHALL yield native JSON values; embedded template
failures SHALL remain literal. Results SHALL be evaluated before any key is
applied.

#### Scenario RS.MAPI.99: Dynamic key resolution and segment escaping

- **WHEN** a state write key contains a nested expression such as
  `depth.{$state.symbol}` and the namespace state holds `symbol: "TON.USDT"`
- **THEN** the value is stored under `depth` → `TON.USDT` as a single path
  segment with the dot escaped

#### Scenario RS.MAPI.100: Templating values and operator payloads

- **WHEN** `values` contains a plain expression such as
  `{$state.depth.TONUSDT.lastUpdateId}` and an operator payload such as
  `{"increment": "{$env.STEP}"}`
- **THEN** templates resolve from the target namespace state snapshot and
  environment variables, and the resolved values are applied

#### Scenario RS.MAPI.101: Templates resolve against the pre-apply snapshot

- **WHEN** one write both updates `counter` and reads `{$state.counter}` in
  another entry
- **THEN** the read resolves to the pre-apply value regardless of key
  iteration order and does not observe the write from the same request

#### Scenario RS.MAPI.102: Embedded template failures remain lenient

- **WHEN** a state write value contains an embedded template whose expression
  fails evaluation alongside literal text
- **THEN** the failed template token remains verbatim while valid expressions
  resolve

### Requirement: State write validation

All keys, templates, and resolved operator payloads SHALL be validated before
any mutation. Whole-expression or key-resolution failures, a legacy `{key,value}`
body, or malformed operator payloads (`append` not an array, `merge` not an
object, `increment` not a finite number or numeric string) SHALL be rejected
with HTTP 400 and leave state unchanged.

#### Scenario RS.MAPI.103: Rejecting an invalid write before any mutation

- **WHEN** a state write contains a valid key alongside a failing template or a
  malformed operator payload such as a non-array `append`
- **THEN** the server responds with HTTP 400 and mutates no key from that
  request

#### Scenario RS.MAPI.104: Rejecting the legacy single-key body

- **WHEN** a POST state write sends the legacy `{"key": "k", "value": 1}` body
  without `values`
- **THEN** the server responds with HTTP 400 and leaves state unchanged

### Requirement: State write non-atomic application

Keys SHALL be applied independently under per-key locks in unspecified order; a
target-type conflict SHALL skip that key with a warning and leave other keys
applied. No cross-key transaction or state-plus-emission atomicity is provided.

#### Scenario RS.MAPI.105: Target conflicts apply partially without ordering guarantees

- **WHEN** a write targets several keys and one key has a target-type conflict,
  such as `append` targeting an existing object
- **THEN** the conflicting key is skipped with a warning, other keys are applied,
  and cross-key ordering or all-or-nothing application is not guaranteed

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

### Requirement: Request history delay and dropped response
Request history items SHALL include the effective delay in milliseconds when a delay was applied, and a dropped exchange SHALL record `responseCode: 0` because no response was written. History SHALL NOT add `durationMs`, `responseWritten`, or `drop` fields. Live request lifecycle events are emitted independently on `/_mock/stream` and do not alter history recording semantics.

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

### Requirement: History remains independent of the live stream
The server SHALL retain request history for `GET /_mock/requests` regardless of whether anyone is subscribed to `/_mock/stream`. Live stream filtering, missing subscribers, subscriber disconnects, or subscriber backpressure overflow SHALL NOT alter history recording, retention, or REST pagination.

#### Scenario RS.MAPI.108: History works without or despite stream subscribers
- **WHEN** mock requests are processed with no stream subscriber, with normal subscribers, and while a slow subscriber is disconnected for queue overflow
- **THEN** `GET /_mock/requests` still returns the recorded exchanges with their history fields and sequence ordering
