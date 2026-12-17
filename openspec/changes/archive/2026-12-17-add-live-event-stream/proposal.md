# Proposal

## Why

Tests currently poll `GET /_mock/requests` to observe what the mock server received, which adds latency, misses intermediate states, and cannot observe connection lifecycle or example selection at all. The server already exposes a notifications-only `/_mock/stream` WebSocket, but it does not report request/response lifecycles or example selection, and live observation needs an unambiguous ordering and subscription boundary.

## What Changes

- Extend the existing `GET /_mock/stream` WebSocket with live request lifecycle events:
  - `request.accepted` when a mock exchange reaches the server;
  - `response.sent` when its response is emitted/terminated;
  - `example.picked` for every selected example (including one-shot consumption metadata).
- Use the existing envelope style (`type` + nested payload with `action`) and add one global monotonic `seq` to all domain envelopes.
- Add a `subscribed` control frame as the first frame on a new subscription so live-only tests can establish a deterministic subscription boundary.
- Add plural, multi-value filters (`types`, `methods`, `paths`, `protocols`, `response_codes`, etc.), keeping existing `events`/`channels` filters intact.
- Expand `consumer.connected`/`consumer.disconnected` envelopes with full connection metadata and close details, and correct the protocol reported on disconnect.
- `**BREAKING**` Request-history `seq` becomes sourced from the global event sequence and is anchored to `request.accepted`; values in `GET /_mock/requests` are therefore sparse and ordered by acceptance rather than completion. The REST endpoint and response shape otherwise remain unchanged.
- Enforce bounded per-subscriber queues so slow subscribers cannot block request processing; overflowing subscribers are disconnected with an explicit close code.
- Keep the `GET /_mock/requests` endpoint as the authoritative request-history snapshot; the live stream provides no replay.

## Capabilities

### New Capabilities

- None.

### Modified Capabilities

- `asyncapi-management`: Extend the management WebSocket stream with request/response/example events, global `seq`, subscription acknowledgement, plural filters, full consumer lifecycle details, and backpressure semantics.
- `management-api`: Request-history `seq` is sourced from the live event sequence anchored at request acceptance; document that request-stream lifecycle observation is now supported while the REST history snapshot keeps its existing recording semantics.

## Impact

- Server: `internal/server/manage_ws.go` (or extracted stream/event modules), request-history middleware, protocol adapters (HTTP/AsyncAPI HTTP/WS/SignalR), example selection and registry, consumer lifecycle hooks, history store wrapper.
- History: `internal/history` and `internal/server/wrappers.go` must preserve preassigned `seq` values.
- API/docs: `api/openapi.yaml`, `api/asyncapi.yaml`, management/stream docs, OpenSpec specs for `asyncapi-management` and `management-api`.
- Tests: new unit and integration coverage for live stream events, filtering, sequencing, acknowledgements, slow subscribers, and updated history `seq` expectations.
