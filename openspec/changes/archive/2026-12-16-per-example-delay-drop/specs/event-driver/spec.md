# Spec Delta

## ADDED Requirements

### Requirement: Effective delay for event and push emissions
Event-driven emissions, connect/receive built-ins, periodic emissions, and server pushes (including AsyncAPI and SignalR pushes) SHALL use the effective delay: the matched example's `x-mock-delay` (including explicit zero) when declared, otherwise the server-wide `--delay`. Management-driven fire-event/push endpoints SHALL NOT add the global delay and keep their explicit request delay semantics. Pending effective delays SHALL be cancelled on server shutdown.

#### Scenario RS.EVT.27: Global delay applies to emission without local delay
- **WHEN** the server has a non-zero global `--delay` and an event-driven or periodic example without `x-mock-delay` emits to consumers
- **THEN** the delivery is delayed by the global amount without blocking other requests or management endpoints

#### Scenario RS.EVT.28: Local x-mock-delay overrides global delay for emissions
- **WHEN** an event-driven or push example declares `x-mock-delay` while the server has a non-zero global `--delay`
- **THEN** the local value replaces the global delay; an explicit `x-mock-delay: 0` emits without waiting for the global delay

#### Scenario RS.EVT.29: Shutdown cancels pending effective emission delay
- **WHEN** the server shuts down while an emission is waiting on a global or local delay
- **THEN** the pending emission is cancelled and no message is delivered after shutdown
