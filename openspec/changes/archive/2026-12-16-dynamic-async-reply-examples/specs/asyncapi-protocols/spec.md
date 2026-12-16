# Spec Delta

## MODIFIED Requirements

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

## ADDED Requirements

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
