# asyncapi-management Specification

## Purpose
Management API endpoints for driving AsyncAPI mocking: delayed/targeted/broadcast push, consumer discovery, management WebSocket event stream, fire-event, and connection lifecycle control.

## Requirements

### Requirement: Delayed example push to consumer
The mock server SHALL expose `POST /_mock/async/messages` (formerly `POST /_mock/async/push`) to deliver a message to consumers of an AsyncAPI channel, accepting an optional `delay` (milliseconds) before the push is delivered.

#### Scenario RS.AMG.1: Pushing with a delay
- **WHEN** a management request posts a message to `/_mock/async/messages` for an AsyncAPI channel with `delay: 500`
- **THEN** the message is delivered to the channel's connected consumers 500 ms after the request (and the push is accepted immediately)

#### Scenario RS.AMG.2: Pushing without a delay
- **WHEN** a management request posts a message to `/_mock/async/messages` without a `delay`
- **THEN** the message is delivered to connected consumers immediately

#### Scenario RS.AMG.3: Negative or zero delay validation
- **WHEN** a management request includes a negative `delay`
- **THEN** the server responds with HTTP 400; `delay: 0` is allowed and means immediate

#### Scenario RS.AMG.4: Pushing to a channel with no consumers
- **WHEN** a management request posts a message to a valid AsyncAPI channel that has no connected consumers
- **THEN** the server accepts the request without error and no message is delivered

### Requirement: Targeted and broadcast push
The pushed message SHALL be deliverable to a single consumer connection or broadcast to all consumers of the channel. The payload SHALL be any JSON value — object, array, or scalar — delivered verbatim to the target consumer(s) as the channel message / SignalR stream `item`; the server SHALL NOT reject non-object payloads.

#### Scenario RS.AMG.5: Pushing to a specific consumer
- **WHEN** a management request includes a `connectionId` for an active consumer
- **THEN** only that consumer receives the message

#### Scenario RS.AMG.6: Broadcasting to all consumers
- **WHEN** a management request omits `connectionId`
- **THEN** all consumers currently connected to the channel receive the message

#### Scenario RS.AMG.31: Pushing an array payload
- **WHEN** a management request posts an array payload (e.g. `[{"orderId": "grid-1"}]`) to `/_mock/async/messages`
- **THEN** the array is delivered verbatim to the channel's consumers (as the message body / SignalR stream `item`) instead of being rejected

#### Scenario RS.AMG.7: Unknown consumer reference
- **WHEN** a management request includes a `connectionId` that has no active connection
- **THEN** the server responds with HTTP 404

### Requirement: Connected consumer discovery
The mock server SHALL expose the currently connected consumers per AsyncAPI channel, including open SignalR streams. The `channel` query parameter SHALL be optional: when omitted, the server SHALL return consumers across all channels; when present, it SHALL return only consumers of that channel. Each consumer record SHALL carry enough identity to target a push — for SignalR connections this includes the upgrade path (with any captured path parameters such as a per-account `accountId` segment) in addition to the connection id and channel address.

#### Scenario RS.AMG.8: Listing connected consumers
- **WHEN** a management request queries consumers for an AsyncAPI channel with active connections
- **THEN** the server returns the consumer list with connection IDs, channel/address details, the consumer's `protocol` (`ws` for raw WebSocket or `signalr` for SignalR), open streams (for SignalR hubs), and — for a SignalR connection on a parameterized hub path — the concrete upgrade path / path-parameter values

#### Scenario RS.AMG.32: Consumer path metadata for per-account targeting
- **WHEN** two SignalR consumers on the same hub channel connect over different per-account paths and a management request queries the channel's consumers
- **THEN** each consumer record exposes the path value that distinguishes them (e.g. `accountId`), allowing a targeted push to select one account's connection

#### Scenario RS.AMG.9: Listing consumers for a channel with no connections
- **WHEN** a management request queries consumers for an AsyncAPI channel with no active connections
- **THEN** the server returns an empty list

#### Scenario RS.AMG.22: Listing all consumers without a channel filter
- **WHEN** a management request queries consumers without a `channel` parameter and consumers are connected on multiple channels
- **THEN** the server returns a single flat list of consumers across all channels (raw ws and SignalR, each tagged with its `protocol`), and an empty list when none are connected

### Requirement: Templated push payloads
Pushed message payloads SHALL support runtime expressions ({$state.*}, {$env.*}) evaluated at delivery time, using the schema's state namespace.

#### Scenario RS.AMG.10: Pushing a templated payload
- **WHEN** a management request pushes a payload containing `{$state.counter}` or `{$env.X}`
- **THEN** the expression is evaluated against the schema's state/ environment before delivery

#### Scenario RS.AMG.11: Invalid expression in pushed payload
- **WHEN** a management request pushes a payload containing an unresolvable or malformed expression
- **THEN** the server rejects the request with HTTP 400

### Requirement: Connection lifecycle control
The mock server SHALL allow a management request to terminate a connected consumer's connection via `DELETE /_mock/async/consumers/{connectionId}`, with optional close `reason`/`code` query parameters, or an `abrupt` flag to simulate an abrupt client-side drop.

#### Scenario RS.AMG.14: Force disconnecting a consumer
- **WHEN** a `DELETE /_mock/async/consumers/{connectionId}` request targets an active consumer without extra parameters
- **THEN** the server closes that consumer's connection with a normal close frame

#### Scenario RS.AMG.15: Disconnect with a close reason
- **WHEN** a management request force-disconnects a consumer via `DELETE /_mock/async/consumers/{connectionId}` with `code` and `reason` query parameters
- **THEN** the server closes the connection delivering that reason/code to the peer

#### Scenario RS.AMG.16: Disconnect of an unknown consumer
- **WHEN** a management request force-disconnects a `connectionId` that has no active connection
- **THEN** the server responds with HTTP 404

#### Scenario RS.AMG.17: Simulating an abrupt client drop
- **WHEN** a management request simulates a drop via `DELETE /_mock/async/consumers/{connectionId}` with an `abrupt=true` query parameter
- **THEN** the server aborts the connection without a normal close frame, mimicking a network-level loss

### Requirement: Fire an event on the event bus
The mock server SHALL expose a management endpoint to fire a named event ad-hoc, reusing the event broker and its delay semantics (per `event-driver`).

#### Scenario RS.AMG.20: Firing an event via management API
- **WHEN** a management request fires a named event with a payload and optional delay
- **THEN** the server delivers it like a spec-triggered event (immediately or after the delay)

#### Scenario RS.AMG.21: Fire-event payload templating
- **WHEN** an ad-hoc fired event payload contains `{$state.*}` or `{$env.*}` expressions
- **THEN** they are evaluated against the schema's isolated state namespace and environment before delivery

#### Scenario RS.AMG.29: Management stream reaps idle subscribers
- **WHEN** a connected `/_mock/stream` subscriber stops sending frames past the read-idle bound
- **THEN** the subscriber is removed from the stream registry and its handler goroutine returns

#### Scenario RS.AMG.30: Shutdown cancels pending delayed deliveries
- **WHEN** the server shuts down with in-flight delayed pushes/events pending
- **THEN** no delayed delivery occurs after shutdown (pending timers are cancelled)

### Requirement: Management WebSocket event stream
The mock server SHALL expose a live management WebSocket stream at `GET /_mock/stream` (upgrade). After upgrade the server SHALL send a `subscribed` control frame as the first frame, then push live JSON envelopes to subscribers. A new subscriber SHALL receive only events occurring after subscription; there is no replay. A non-upgrade request SHALL be rejected with HTTP 405. Existing `events` and `channels` filters SHALL remain supported alongside the plural filters below.

#### Scenario RS.AMG.23: Subscribing with event and channel filters
- **WHEN** a client connects to `/_mock/stream` with `?events=orderCreated&channels=/alerts`
- **THEN** the client receives envelopes only for matching events and channels; an omitted filter matches everything

#### Scenario RS.AMG.24: Receiving an event-fired envelope
- **WHEN** a named event fires (spec-triggered or via the management API) and a subscribed client is connected
- **THEN** the client receives an envelope of type `event` with the event name, payload, schema scope, and global flag

#### Scenario RS.AMG.25: Receiving a push envelope
- **WHEN** a management push delivers a message to a channel
- **THEN** a subscribed client receives an envelope of type `push` with the channel, target connection (when targeted), and payload

#### Scenario RS.AMG.26: Receiving consumer lifecycle envelopes
- **WHEN** a consumer connects to or disconnects from a channel (raw ws or SignalR)
- **THEN** a subscribed client receives an envelope of type `consumer` with a `connected`/`disconnected` action, connection ID, channel, and the consumer's `protocol`

#### Scenario RS.AMG.27: Receiving schedule start/stop envelopes
- **WHEN** a periodic message example is registered with `interval` via `POST /_mock/examples` (or spec `x-mock-interval`) or removed via `DELETE /_mock/examples/{exampleId}`
- **THEN** a subscribed client receives an envelope of type `schedule` with a `started`/`stopped` action, example ID, channel, and interval

#### Scenario RS.AMG.28: Non-upgrade request to the stream endpoint
- **WHEN** a plain HTTP (non-WebSocket) request is sent to `/_mock/stream`
- **THEN** the server responds with HTTP 405

### Requirement: Async management endpoints ignore global delay
Asynchronous management endpoints (`POST /_mock/async/messages`, `POST /_mock/events`, consumer/stream operations) SHALL NOT inherit the server-wide `--delay`. An explicit `delay` field supplied in a management request SHALL keep its own request-scoped semantics and SHALL NOT be overridden or supplemented by the global delay.

#### Scenario RS.AMG.33: Global delay does not affect async management push or fire-event
- **WHEN** the server runs with a non-zero `--delay` and a client posts to `/_mock/async/messages` or `/_mock/events` without an explicit `delay`
- **THEN** the management request is accepted and its delivery uses no global delay; when the request carries an explicit `delay`, that explicit value is honored instead

#### Scenario RS.AMG.34: Management stream and consumer operations are not delayed
- **WHEN** the server runs with a non-zero `--delay` and a client connects to `/_mock/stream` or calls consumer discovery/disconnect endpoints
- **THEN** those management operations proceed without the global delay

### Requirement: Live request accepted event
For every inbound mock exchange accepted by a configured mock route (HTTP, AsyncAPI HTTP, raw WS frame, SignalR invocation, RPC), the server SHALL emit `request.accepted` when the exchange reaches the mock and before response delay or handler completion. The event SHALL carry a unique `requestId`, protocol, method/path/resolvedPath, query, headers, parsed body and raw body where present, plus `connectionId` for connection-bound transports. Management routes under `/_mock/` SHALL NOT emit it.

#### Scenario RS.AMG.37: Accepted event precedes handling and response delay
- **WHEN** a mock route is called and its response is delayed or slow to produce
- **THEN** a subscriber receives `request.accepted` with the request metadata and a `requestId` before the response is produced

#### Scenario RS.AMG.38: Accepted event covers async, connection-bound, and management boundaries
- **WHEN** requests arrive over AsyncAPI HTTP, raw WebSocket frames, SignalR invocations, RPC, and `/_mock/*` management endpoints
- **THEN** each non-management exchange emits `request.accepted` with its protocol and `connectionId` where applicable, while management requests emit no request lifecycle event

### Requirement: Live response sent event
When a response for an accepted mock exchange is written to its transport, the server SHALL emit `response.sent` carrying the same `requestId` and only response-phase data: status code where applicable, response headers/body/raw body, duration and effective delay. It SHALL NOT repeat request fields. Exchanges that drop, cancel, or disconnect without writing a response SHALL NOT emit `response.sent`.

#### Scenario RS.AMG.39: Sent event carries response data only
- **WHEN** a mocked HTTP request receives a response
- **THEN** the subscriber receives `response.sent` with the matching `requestId`, status code, response headers/body, and timing without duplicated request fields

#### Scenario RS.AMG.40: Sent event follows actual transport emission
- **WHEN** an AsyncAPI HTTP, raw WS, or SignalR reply is delayed or dynamically rendered before being written
- **THEN** `response.sent` is emitted when the reply/ack/error is written to the transport, not when history was recorded

#### Scenario RS.AMG.41: No sent event when no response is written
- **WHEN** an exchange is dropped or cancelled before a response can be written
- **THEN** no `response.sent` event is emitted for that request

### Requirement: Live example picked event
The server SHALL emit `example.picked` for every selected static or dynamic OpenAPI/AsyncAPI example, including non-once examples. The event SHALL carry a stable public `exampleId`, route/channel and protocol, `once` and `consumed` flags, and `requestId` (or `connectionId` when no request context exists) when available. Selection SHALL publish at most once per consumption after the registry lock is released.

#### Scenario RS.AMG.42: Every selected example is reported
- **WHEN** normal, one-shot, static, dynamic, and async examples are selected
- **THEN** each selection emits `example.picked` with its example ID, route/protocol, `once`/`consumed` flags, and correlation ID

#### Scenario RS.AMG.43: Concurrent one-shot selection reports only the winner
- **WHEN** concurrent exchanges compete for the same one-shot example
- **THEN** exactly one `example.picked` reports the consumed one-shot example and only after the selection lock is released; other selections report their next selected example or none

### Requirement: Full consumer lifecycle events
`consumer.connected` and `consumer.disconnected` envelopes SHALL include the consumer's full captured metadata: connectionId, channel, protocol (`ws` or `signalr`), path, query, headers and open streams. Disconnect SHALL report the consumer's actual protocol and, when known, close code and reason. The server SHALL NOT synthesize a separate reconnect event; reconnect is observed as disconnected followed by connected.

#### Scenario RS.AMG.44: Connected event carries full consumer metadata
- **WHEN** a raw ws or SignalR consumer connects
- **THEN** `consumer.connected` contains its connectionId, channel, actual protocol, path, query, headers, and open streams

#### Scenario RS.AMG.45: Disconnect reports actual protocol and close details
- **WHEN** a raw ws or SignalR consumer disconnects through normal close, abrupt close, or management disconnect
- **THEN** `consumer.disconnected` carries full identity metadata, the actual consumer protocol, and close code/reason when known

#### Scenario RS.AMG.46: Reconnect is observed as a lifecycle pair
- **WHEN** a client disconnects and reconnects to the same channel
- **THEN** the stream emits `consumer.disconnected` for the old connectionId followed by `consumer.connected` for the new connectionId with no synthesized reconnect event

### Requirement: Stream subscription acknowledgement and backpressure
After registering a subscriber, the server SHALL send a `subscribed` control frame as the first frame; it SHALL carry no `seq` and SHALL not count as a domain event. Each subscriber SHALL have a bounded queue drained by a dedicated writer; publishing SHALL never block request handling. When a subscriber queue overflows, the server SHALL close that subscriber connection with close code 1013.

#### Scenario RS.AMG.35: Subscribed acknowledgement is first and unsequenced
- **WHEN** a client upgrades to `/_mock/stream`
- **THEN** the first frame is `{"type":"subscribed"}` with no `seq`, and events occurring after registration are delivered after it

#### Scenario RS.AMG.36: No replay for late subscribers
- **WHEN** a mock request, example selection, or connection lifecycle event occurred before a client subscribed
- **THEN** that client receives no historical event for it

#### Scenario RS.AMG.47: Slow subscriber is closed without blocking requests
- **WHEN** a subscriber's bounded queue overflows while mock requests continue
- **THEN** the server closes that subscriber's socket with close code 1013, other subscribers continue receiving, and request processing does not block on the slow subscriber

### Requirement: Plural multi-value stream filters
`GET /_mock/stream` SHALL accept plural multi-value filters `types`, `methods`, `paths`, `path_globs`, `path_prefixes`, `protocols`, `response_codes`, and `body.<field>`/`query.<field>`. Values within one filter SHALL be ORed and different filters ANDed; comma-separated values and repeated query keys SHALL be supported. `types` SHALL match canonical event names (`type.action` or `type`) and globs. Existing `events` and `channels` filters SHALL retain their semantics.

#### Scenario RS.AMG.48: Multi-value filters combine by OR within and AND across filters
- **WHEN** a client subscribes with `methods=POST,GET&paths=/orders,/users&protocols=http`
- **THEN** it receives matching events for either method across either path over HTTP, and no event violating another active filter

#### Scenario RS.AMG.49: Types filter selects canonical event families and globs
- **WHEN** a client subscribes with `types=request.accepted,response.sent` or `types=consumer.*`
- **THEN** only the selected canonical event names or matching glob families are delivered while existing `events`/`channels` filters still apply where relevant

#### Scenario RS.AMG.50: Invalid filter parameters are rejected before upgrade
- **WHEN** an upgrade request to `/_mock/stream` contains an invalid filter value
- **THEN** the server responds with HTTP 400 without upgrading, while a valid non-upgrade request still receives HTTP 405

### Requirement: Request filter semantics for live events
Request filters SHALL also gate `response.sent` and request-correlated `example.picked` using the server-captured request context, without duplicating request fields in those envelopes. `response_codes` SHALL gate only `response.sent` and SHALL NOT suppress `request.accepted`. A filter whose field is inapplicable to an envelope SHALL not exclude it; `types` selects event families.

#### Scenario RS.AMG.51: Request filters apply to later phases by captured context
- **WHEN** a client subscribes with `paths=/orders&methods=POST&body.kind=retry`
- **THEN** matching `request.accepted`, its `response.sent`, and request-correlated `example.picked` are delivered, and non-matching exchanges are excluded even though later envelopes omit request fields

#### Scenario RS.AMG.52: Response code filter applies only to response events
- **WHEN** a client subscribes with `response_codes=500` and a request accepted with any method/path completes with 500
- **THEN** `request.accepted` for that request is not suppressed by the response-code filter and matching `response.sent` events are delivered while non-matching responses are excluded

### Requirement: Global stream sequence
Every domain envelope on `/_mock/stream` SHALL carry one global monotonically increasing `seq` assigned atomically with subscriber enqueue so delivery order matches `seq`. The sequence SHALL be allocated once per domain event even when no subscriber is connected. Control frames such as `subscribed` SHALL omit `seq`; `seq` SHALL be comparable and ordered across all event types.

#### Scenario RS.AMG.53: All domain envelope types share one increasing sequence
- **WHEN** event, push, consumer, schedule, request, response, and example envelopes are emitted
- **THEN** each carries a unique globally increasing `seq` and subscribers receive them in that order

#### Scenario RS.AMG.54: Concurrent publication preserves sequence order
- **WHEN** multiple goroutines publish domain events concurrently to the same subscriber
- **THEN** the subscriber's delivered order matches the assigned `seq` order with no duplicate or reordered sequence values
