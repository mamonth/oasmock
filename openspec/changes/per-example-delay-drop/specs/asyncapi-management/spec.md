# Spec Delta

## ADDED Requirements

### Requirement: Async management endpoints ignore global delay
Asynchronous management endpoints (`POST /_mock/async/messages`, `POST /_mock/events`, consumer/stream operations) SHALL NOT inherit the server-wide `--delay`. An explicit `delay` field supplied in a management request SHALL keep its own request-scoped semantics and SHALL NOT be overridden or supplemented by the global delay.

#### Scenario RS.AMG.33: Global delay does not affect async management push or fire-event
- **WHEN** the server runs with a non-zero `--delay` and a client posts to `/_mock/async/messages` or `/_mock/events` without an explicit `delay`
- **THEN** the management request is accepted and its delivery uses no global delay; when the request carries an explicit `delay`, that explicit value is honored instead

#### Scenario RS.AMG.34: Management stream and consumer operations are not delayed
- **WHEN** the server runs with a non-zero `--delay` and a client connects to `/_mock/stream` or calls consumer discovery/disconnect endpoints
- **THEN** those management operations proceed without the global delay
