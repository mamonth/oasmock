# Spec Delta

## MODIFIED Requirements

### Requirement: State and history integration for AsyncAPI traffic
Message handling SHALL record request/response history records for every AsyncAPI transport and use the same state store as OpenAPI traffic, keeping each AsyncAPI schema isolated in its own namespace.

#### Scenario RS.ATM.15: Recording AsyncAPI message exchanges in history
- **WHEN** a message is processed against an AsyncAPI channel over HTTP, WebSocket, or SignalR
- **THEN** the exchange is recorded exactly once with channel/address, headers, payload, timestamp, protocol, direction, and resolved path

#### Scenario RS.ATM.16: AsyncAPI state namespace isolation
- **WHEN** multiple AsyncAPI schemas are served
- **THEN** each schema's `x-mock-set-state` writes go to its own isolated state namespace

#### Scenario RS.ATM.19: Inbound exchange metadata
- **WHEN** an inbound AsyncAPI message is recorded
- **THEN** the record carries `protocol` (`http`, `ws`, or `signalr`), `direction="in"`, and the concrete `resolvedPath`

#### Scenario RS.ATM.20: Outbound push metadata
- **WHEN** a server-initiated message is delivered to WebSocket or SignalR consumers
- **THEN** a record is added with `direction="out"`, the consumer's protocol, the channel address, and the pushed payload

#### Scenario RS.ATM.21: AsyncAPI HTTP exchange is recorded once
- **WHEN** an AsyncAPI HTTP channel is invoked
- **THEN** exactly one history record is produced, with no separate HTTP-middleware record

#### Scenario RS.ATM.22: SignalR invocation recorded
- **WHEN** a SignalR hub invocation or stream item is processed
- **THEN** the exchange is recorded with `protocol="signalr"`
