# asyncapi-protocols Specification

## Purpose
Mapping of AsyncAPI channels/operations to runnable mock surfaces for ws and http bindings, with deterministic startup errors for unsupported bindings.
## Requirements
### Requirement: Channel to route mapping
The router SHALL convert AsyncAPI channels into mock routes according to their protocol binding. Channels without a recognized protocol binding, or operations referencing a channel with no bindings, SHALL be reported as unsupported.

#### Scenario RS.ASP.1: Mapping an HTTP channel
- **WHEN** an AsyncAPI channel declares an `http` binding with a method and path
- **THEN** the router creates a mock HTTP route matching that method and path

#### Scenario RS.ASP.2: Mapping a WebSocket channel
- **WHEN** an AsyncAPI channel declares a `ws` binding with an address (e.g., `wss://host/socket`)
- **THEN** the server exposes an upgradeable WebSocket endpoint at the corresponding relative path

#### Scenario RS.ASP.3: Declaring a SignalR hub document
- **WHEN** an AsyncAPI document declares a root-level `x-signalr` extension
- **THEN** the server serves the document's ws channels as a SignalR hub (negotiate + framed streams) per `signalr-hub-runtime`

#### Scenario RS.ASP.4: Channel with unknown protocol binding
- **WHEN** an AsyncAPI channel declares a protocol binding other than `http`, `ws`, or `amqp` (e.g., `kafka`)
- **THEN** the server fails to start and reports the unsupported protocol

#### Scenario RS.ASP.5: Channel without binding information
- **WHEN** an AsyncAPI channel has no `bindings` section usable to determine a server protocol
- **THEN** the router reports the channel as invalid with a clear error

### Requirement: Operation handling
AsyncAPI operations SHALL map to mock behaviors: send accepts inbound messages/requests and replies with the selected example; receive emits on connect/schedule/events and supports inbound replies (`action` does not disable reply). Runtime expressions drive replies, not `Operation.Reply`. Matching dynamic replies override static examples; static keeps definition order. Conditioned replies do not replace WS receive connect snapshots; HTTP requests and SignalR inbound invocations use reply path.

#### Scenario RS.ASP.6: Send operation accepts messages
- **WHEN** a client sends a message to a channel whose operation `action` is `send`
- **THEN** the server accepts it and, when a reply message is present, responds with the selected reply message's example

#### Scenario RS.ASP.7: Receive operation emits messages
- **WHEN** a client connects to a channel whose operation `action` is `receive`
- **THEN** the server emits the operation's message example to the client (over ws) or exposes it for polling (over http)

#### Scenario RS.ASP.12: Static spec reply correlates with the request
- **WHEN** a send-operation channel declares a message example matched by `x-mock-match` on `{$message.payload.method}` whose payload templates `id` from `{$message.payload.id}` and a result envelope
- **THEN** the server replies with the example payload containing the same request id and static result fields

#### Scenario RS.ASP.13: Dynamic reply overrides spec reply for a send operation
- **WHEN** a dynamic reply example matches a send-operation inbound message
- **THEN** the server responds with the dynamic example instead of the static spec reply, and falls back to the static spec reply when the dynamic example no longer matches or has been consumed

#### Scenario RS.ASP.18: Receive-channel inbound frame gets a reply
- **WHEN** a client sends a frame to a channel declared with `action: receive`, and a dynamic reply matches the inbound message context
- **THEN** the server returns the dynamic reply payload for that inbound frame; the receive action does not disable reply handling

#### Scenario RS.ASP.19: Conditioned reply does not replace receive connect snapshot
- **WHEN** a WS `receive` channel has a conditioned dynamic reply and a client connects
- **THEN** the initial connect snapshot is rendered from the receive emission/static example (or an unconditional dynamic example under the legacy override), not from the conditioned reply example

### Requirement: Prefix handling for channels
Channel addresses SHALL honor the schema-level prefix used on the command line/config, while repeated-serving of a single channel is a non-goal for this MVP.

#### Scenario RS.ASP.8: Channel address with prefix
- **WHEN** an AsyncAPI schema is loaded with prefix `/v1` and declares channel `user/signedup`
- **THEN** the mock channel is served under the prefixed address `/v1/user/signedup`

### Requirement: Default responses
For a send operation without an explicit reply message, the server SHALL acknowledge the message using a protocol-appropriate default.

#### Scenario RS.ASP.9: Acknowledging a send with no reply
- **WHEN** a client sends a message over ws and the operation has no reply message
- **THEN** the server acknowledges receipt (ws: echo/ack frame) without producing a payload

#### Scenario RS.ASP.10: HTTP send without reply
- **WHEN** an HTTP POST arrives for a send operation that has no reply message
- **THEN** the server responds with HTTP 200 and an empty body

#### Scenario RS.ASP.11: Parameterized channel addresses resolve
- **WHEN** an AsyncAPI ws/http channel address contains a `{param}` placeholder (e.g. `/users/{id}/events`)
- **THEN** the route is registered so chi captures the segment and `{$channel.<param>}` / `addressParams` resolve instead of silently evaluating to nothing

### Requirement: Reply delivery timing, ordering, and bounds
For AsyncAPI replies, payload and HTTP headers SHALL render at match time and reply delay SHALL affect only the transport write. WS/SignalR reply writes SHALL use a per-connection ordered scheduler (including zero-delay replies, acks, and errors) without blocking the read loop; pending writes cancel on close/shutdown. HTTP waits honoring context cancellation. Dynamic HTTP replies apply validated status and headers (user `Content-Type` wins). Delay and queue bounds are enforced.

#### Scenario RS.ASP.14: Delayed ws reply does not block the read loop
- **WHEN** a ws send reply has a delay and the client sends another frame during that delay
- **THEN** the server reads the second frame without waiting for the delayed write, and reply writes preserve match order on the connection

#### Scenario RS.ASP.15: Reply payload is rendered at match time
- **WHEN** a delayed reply's payload or headers reference `{$state.*}` and state changes during the delay
- **THEN** the sent payload and headers reflect the values at match time, not the values at write time

#### Scenario RS.ASP.16: Delayed HTTP reply respects cancellation
- **WHEN** an AsyncAPI http send reply has a delay and the client cancels the request during the delay
- **THEN** the server does not write the response after cancellation, cancels the pending timer, and the selected `once` example remains consumed

#### Scenario RS.ASP.17: HTTP dynamic reply applies status and headers
- **WHEN** a dynamic reply targeting an AsyncAPI http send channel declares valid `response.code` and `response.headers`
- **THEN** the HTTP response carries that status code and rendered headers with the rendered body; a supplied `Content-Type` header is sent unchanged instead of the default `application/json`

#### Scenario RS.ASP.20: Zero-delay reply cannot overtake an earlier delayed reply
- **WHEN** a connection receives a first reply with delay 200 ms followed immediately by a second reply with delay 0 ms
- **THEN** the first reply is written first and the second is written only after the first completes, preserving match order

#### Scenario RS.ASP.21: Ack and error frames stay in reply order
- **WHEN** a delayed write is pending on a connection and the adapter produces an ack `{}` or protocol error frame for a later inbound frame
- **THEN** the ack/error frame is queued behind the pending reply instead of overtaking it

#### Scenario RS.ASP.22: Disconnect and shutdown cancel pending writes
- **WHEN** a WS or SignalR connection closes or the server shuts down while reply writes are pending
- **THEN** pending timers are cancelled and no writes occur; selected `once` examples remain consumed and history is not rewritten

#### Scenario RS.ASP.23: Delay and queue bounds are enforced
- **WHEN** a registration/spec declares a reply delay above 24 hours, or a WS/SignalR connection accumulates more pending reply writes than the per-connection cap
- **THEN** the over-bound delay is rejected at registration/load with HTTP 400/load error; a full pending queue closes the connection with WebSocket close code 1013 and reason `reply queue full`

### Requirement: Reply effective delay
AsyncAPI HTTP and WS replies and connect snapshots SHALL use the effective delay: the example's declared delay (including explicit zero) when present, otherwise the server-wide `--delay`. Pending reply waits SHALL cancel on disconnect or server shutdown without affecting other connections.

#### Scenario RS.ASP.24: Local reply delay overrides global delay
- **WHEN** the server has a global `--delay` and an AsyncAPI HTTP reply example declares its own delay, including explicit `delay: 0`
- **THEN** the reply waits the declared local delay instead of the global amount; when no local delay is declared the global delay is used

#### Scenario RS.ASP.25: WS and SignalR replies honor effective delay
- **WHEN** a WS or SignalR reply has no local delay while the server has a non-zero global `--delay`, or has a local delay overriding it
- **THEN** the reply write waits the effective delay through the connection's ordered scheduler

### Requirement: Reply drop outcomes
A matching AsyncAPI reply example MAY declare `drop: reset` or `drop: close`; delay runs first and drop suppresses payload, status, and headers. HTTP reset aborts the connection and HTTP close sends no response with a clean FIN; raw WS reset aborts without a close frame and WS close sends a close frame (code 1000) before closing. Drop actions SHALL use the per-connection ordered scheduler and cancel on disconnect or shutdown.

#### Scenario RS.ASP.26: AsyncAPI HTTP reply drop
- **WHEN** a matching AsyncAPI HTTP reply example declares `drop: reset` or `drop: close`
- **THEN** the server sends no HTTP response; `reset` aborts the connection and `close` closes it cleanly

#### Scenario RS.ASP.27: Raw WS reply drop reset versus close
- **WHEN** a matching raw WS reply example declares `drop: reset` or `drop: close`
- **THEN** `reset` closes the connection without a close frame, while `close` sends a WebSocket close frame with code 1000 before closing

#### Scenario RS.ASP.28: Drop preserves reply order and cancels pending writes
- **WHEN** a delayed reply is pending before or after a drop action on the same connection, or the connection/server closes during the delay
- **THEN** replies and drop execute in match order, and pending writes/drop actions are cancelled on close or shutdown without delaying other connections
