# Spec Delta

## ADDED Requirements

### Requirement: Dynamic reply examples on hub inbound requests
SignalR hub channels SHALL participate in dynamic replies for inbound requests. A matching dynamic reply overrides the static example for one-shot `Invocation` (`Completion.result`) and initial `StreamInvocation` snapshot (`StreamItem.item`); later items remain emission. Invocation arguments are payload, `{$connection.*}` is available, code/headers are ignored, and shared `once`/`ttl`/`delay` apply. Delayed snapshots register atomically with/after their write so pushes cannot overtake them.

#### Scenario RS.SHR.29: Dynamic reply overrides Invocation completion
- **WHEN** a dynamic reply is registered for a SignalR hub channel and a client sends an `Invocation` (type 1) whose operation maps to that channel with arguments matching the reply conditions
- **THEN** the server returns the rendered dynamic reply payload as the `Completion` (type 3) result instead of the static operation example

#### Scenario RS.SHR.30: Dynamic reply overrides initial StreamInvocation snapshot
- **WHEN** a dynamic reply is registered for a SignalR hub channel and a client sends a `StreamInvocation` (type 4) targeting that channel ID with arguments matching the reply conditions
- **THEN** the server's initial `StreamItem` (type 2) carries the rendered dynamic reply payload instead of the static channel snapshot

#### Scenario RS.SHR.31: Subsequent stream pushes remain emission
- **WHEN** an open SignalR stream receives event/interval-driven pushes after its initial snapshot
- **THEN** those later `StreamItem` messages use the emission path and never select or consume dynamic reply examples

#### Scenario RS.SHR.32: SignalR reply fields, once, and delay
- **WHEN** a SignalR dynamic reply declares `response.code`, `response.headers`, `once`, or `delay`
- **THEN** `response.code` and `response.headers` are ignored (payload becomes `Completion.result`/`StreamItem.item`), `once` is consumed atomically and globally at match time, and `delay` is applied through the SignalR connection's ordered reply scheduler

#### Scenario RS.SHR.33: Delayed snapshot prevents push overtaking
- **WHEN** a `StreamInvocation` initial snapshot has a reply delay and an event push for that channel occurs during the delay
- **THEN** the snapshot is written before the client's stream is registered/visible for pushes (or the push is ordered after it), so the client never receives a push before its snapshot

#### Scenario RS.SHR.34: SignalR reply isolation and connection context
- **WHEN** a dynamic reply is registered for a SignalR hub channel with `{$connection.*}` conditions
- **THEN** it is selected only for matching inbound SignalR invocations on connections satisfying those conditions, and its registry entry is isolated from raw HTTP/WS examples with the same path
