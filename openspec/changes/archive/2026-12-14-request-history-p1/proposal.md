# Proposal

## Why

The current `GET /_mock/requests` surface cannot answer the questions test harnesses actually ask: it matches `path` exactly (including the schema prefix), has no glob/prefix or body/query/response filters, returns oldest-first so `limit` drops the newest records, orders by millisecond timestamps that collide, and treats async traffic as an opaque `method:"async"` record. The result is lost/duplicated records at millisecond boundaries and no reliable way to assert on HTTP or WebSocket traffic from a test.

## What Changes

- Add a monotonic `seq` (uint64, independent of `ts`) to every history record, assigned once at record-commit time, and expose it in the history item.
- Add `order=asc|desc` with **BREAKING** default `desc` (newest first), matching `RS.MAPI.7` "most recent requests".
- Add direction-aware `from_seq` (exclusive): `order=asc` returns `seq > from_seq`, `order=desc` returns `seq < from_seq`. No `next_cursor`/`since_seq`; clients page by feeding the last item's `seq` back as `from_seq`.
- Add filters: `path_glob` (glob only, `*` crosses `/`), `path_prefix`, `protocol=http|ws|signalr`, `response_code`, `body.<field>=value` (dotted nested for JSON, literal key for form-urlencoded), `query.<field>=value`; keep `path`, `method` (now also `async`), `time_from`/`time_till` (inclusive, unchanged).
- Add `protocol`, `direction` (`in`/`out`), `resolvedPath`, and `responseCode` to the history item; record outbound WS/SignalR pushes as `direction:"out"`.
- **BREAKING**: stop recording management requests (`/_mock/*`) in history.
- Include SignalR exchanges in history and stop double-recording AsyncAPI HTTP (middleware + async record).
- Validate all new query parameters, returning HTTP 400 on malformed input.
- Out of scope (P2): `/_mock/stream` request events and SDK `on('request')`; documented as a follow-up.

## Capabilities

### New Capabilities

<!-- None: this change extends existing request-history behavior. -->

### Modified Capabilities

- `management-api`: request-history endpoint gains ordering, `seq` cursor, glob/prefix/field/protocol filters, 400 validation; history item gains `seq`, `protocol`, `direction`, `resolvedPath`, `responseCode`; management requests are excluded.
- `asyncapi-templating`: history integration for async traffic now records protocol, direction, resolvedPath and outbound pushes for HTTP/WS/SignalR transports.

## Impact

- Code: `internal/history/history.go`, `internal/server/server_requests.go`, `server_http.go`, `server_routes.go`, `async_message.go`, `engine_async.go`, `ws_adapter.go`, `signalr_conn.go`, `message_delivery.go`, `interfaces.go`, `wrappers.go`, generated mocks.
- APIs: `api/openapi.yaml` (`/requests` parameters and `RequestHistoryItem`), `api/asyncapi.yaml` (future stream request event contract).
- Specs: `openspec/specs/management-api/spec.md`, `openspec/specs/asyncapi-templating/spec.md`.
- Tests: unit tests in `internal/server`, integration tests under `test/server-core`.
- Behavior/breaking: default order becomes `desc`; management traffic is no longer recorded; AsyncAPI HTTP no longer produces a duplicate record.
