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
The mock server SHALL expose a general management WebSocket stream at `GET /_mock/stream` (upgrade) through which a client subscribes to runtime notifications. V1 SHALL be notifications-only: the client sets filters at connection time via `events` and `channels` query parameters (comma-separated, `*` wildcard supported), and the server pushes JSON envelopes. A non-upgrade request to `/_mock/stream` SHALL be rejected.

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
