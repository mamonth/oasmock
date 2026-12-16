# Spec Delta

## ADDED Requirements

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
