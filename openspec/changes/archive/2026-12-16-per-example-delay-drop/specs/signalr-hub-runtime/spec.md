# Spec Delta

## ADDED Requirements

### Requirement: SignalR reply effective delay
SignalR inbound replies (one-shot `Invocation` completion and initial `StreamInvocation` snapshot) SHALL use the effective delay: local delay including zero overrides the server-wide `--delay`, otherwise the global delay applies. Delayed writes SHALL use the connection's ordered scheduler and pending actions SHALL cancel on disconnect or shutdown.

#### Scenario RS.SHR.36: SignalR reply effective delay
- **WHEN** a SignalR reply has no local delay while the server has a non-zero global `--delay`, or declares a local delay overriding it
- **THEN** the write (or drop) waits the effective delay through the connection's ordered scheduler without other connections being affected

### Requirement: SignalR reply drop
A SignalR inbound reply MAY declare `drop: reset` or `drop: close`; delay runs first and drop suppresses the completion or stream item. `reset` aborts the WebSocket connection without a close frame; `close` sends a WebSocket close frame (code 1000) before closing. Dropped snapshots SHALL not expose an open stream, and drop remains invalid on subsequent stream pushes.

#### Scenario RS.SHR.35: SignalR Invocation or initial snapshot drop
- **WHEN** a matching SignalR `Invocation` or initial `StreamInvocation` snapshot reply example declares `drop: reset` or `drop: close`
- **THEN** no completion/stream item is sent; `reset` aborts the connection without a close frame and `close` sends a WebSocket close frame with code 1000 before closing

#### Scenario RS.SHR.37: Delayed SignalR drop and disconnect cancellation
- **WHEN** a delayed SignalR drop is pending and the connection closes or the server shuts down before the delay elapses
- **THEN** the pending action is cancelled, no completion/stream item or post-shutdown close action is emitted, and any selected `once` example remains consumed
