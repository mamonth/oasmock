# Spec Delta

## MODIFIED Requirements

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

## ADDED Requirements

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
