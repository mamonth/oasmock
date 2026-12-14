# Design

## Context

See `proposal.md` — Why. Current constraints that shape the approach:

- History is an in-memory `history.RingBuffer` behind the `HistoryStore` interface (`internal/history/history.go`, `internal/server/interfaces.go`), shared by HTTP and AsyncAPI traffic.
- Recording is split across a global HTTP middleware (`server_http.go:295`) and the async pipeline (`async_message.go`, `engine_async.go`). AsyncAPI HTTP is recorded twice today; SignalR is not recorded at all; management endpoints are recorded.
- `RequestRecord` carries `Timestamp`, `Method`, `Path` (the full route pattern for async), `Query`, `Body`, `Response`.
- Filtering/pagination live in `server_requests.go` as hardcoded matches over an oldest-first slice.

## Goals / Non-Goals

**Goals:**
- One monotonic, timestamp-independent ordering key (`seq`) that supports lossless/duplicate-free paging at millisecond boundaries.
- A single, declarative filter pipeline shared by `GET /_mock/requests` (and later the management stream).
- Consistent async metadata (protocol, direction, resolved path) across HTTP, WebSocket, and SignalR.
- Keep `path`, `time_from`, `time_till`, `offset`, and existing response fields backward compatible.

**Non-Goals:**
- Persisting history or changing the ring-buffer capacity model.
- Regex path matching (`path_glob` is glob-only).
- `/_mock/stream` request events and SDK `on('request')` (P2; contract documented only).
- Changing state or example-selection semantics.

## Decisions

### D1. `seq` is assigned by the store, not the producer

Add `Seq uint64` to `RequestRecord`. `RingBuffer.Add` assigns it under its write lock from a counter that is monotonic for the buffer's lifetime and is **not** reset by `Clear` (so a cursor can never silently alias an older record). `Add` returns the assigned `Seq` so the caller can publish it (future stream events) .

- Why: a single source of truth eliminates the current two ID schemes (`nextRequestID` for HTTP, `UnixNano` for async) and guarantees uniqueness/ordering at commit time.
- Consequence: for HTTP, `seq` reflects **completion/commit** order (record is added after the handler returns), while `ts` is request start. Ordering and cursors are defined by `seq`; this is documented.
- Alternative rejected: per-producer atomic counters — would allow gaps/races between HTTP and async producers.

`HistoryStore.Add` changes to `Add(record RequestRecord) uint64`; generated mocks and wrappers are updated.

### D2. Record ownership: one producer per request

Remove the global `requestHistoryMiddleware` from `setupRouter`. Apply it only where a single sync record is wanted:

- Sync OpenAPI mock routes (`registerMockRoutes`, `mapping.Protocol == ""`) and RPC gateway routes.
- Management routes (`/_mock/*`) are registered without it → management traffic is never recorded.
- Async protocol adapters are registered without it; the async pipeline owns their record.

This simultaneously fixes three defects: management pollution, AsyncAPI HTTP double-recording, and opaque WS-upgrade GET records. Alternative rejected: a context flag to skip the middleware — more moving parts and still requires route awareness.

### D3. Async metadata and `resolvedPath`

Extend `InboundMessage` (or the recording call) with the transport `protocol`. `recordAsyncExchange` records `protocol` (`http`/`ws`/`signalr`), `direction="in"`, and a concrete `resolvedPath`:

- Async HTTP: the actual request path.
- WS: `mapping.Path` with `PathParams` substituted.
- SignalR: the hub/connection path with params substituted.

`path` is left unchanged (route pattern for async) for compatibility. `path_glob`/`path_prefix` match `resolvedPath` when non-empty, otherwise `path`.

SignalR currently bypasses `recordAsyncExchange`; the hub is given a narrow `ExchangeRecorder` hook (implemented by the server/engine) and calls it for invocations and stream items. Outbound deliveries are recorded centrally in `messageDelivery` (`WSBroadcast`, `SignalRPush`, `PushTo`) with `direction="out"` and the candidate's protocol. Inbound replies stay in the inbound record's `Response`; they are not duplicated as `out`.

### D4. Declarative, validated filter pipeline

A query parser resolves `url.Values` into a `requestQuery` value; it builds `[]recordPredicate` (AND). Each predicate is a small, independently testable function. This keeps cognitive complexity low and mirrors existing data-driven patterns.

Filters:
- `path` (exact), `path_glob` (reuse `globMatch`), `path_prefix`.
- `method` (HTTP method or `async`), `protocol` (`http`|`ws`|`signalr`).
- `response_code` (nil-safe on `Response`).
- `body.<dotted>`: JSON → nested lookup; form-urlencoded → literal key via `url.ParseQuery`; parser selected by `Content-Type`, fallback JSON→form. Parsed bodies cached per request.
- `query.<field>`: `url.ParseQuery(rec.Query)`.
- `time_from`/`time_till` (ms, inclusive) and `from_seq`.
- `order`, `offset`, `limit`.

Malformed new params (non-numeric numerics, unknown `order`/`protocol`) return HTTP 400. `time_from`/`time_till` also validate to 400 for consistency.

### D5. Ordering and cursor

Default `order=desc`. Sort by `seq` (defensive even though the ring yields commit order), then apply `offset`, then `limit` (default/max 1000). `from_seq` is exclusive and direction-aware:

- `asc` → `seq > from_seq`
- `desc` → `seq < from_seq`

No `next_cursor`; the client reuses the last item's `seq` as `from_seq` for the next page in the same order. Same-millisecond records are still distinct because `seq` is unique.

`seq` is emitted as a JSON number; `from_seq` is passed as a query string, so no 2^53 precision issue on the wire.

### D6. Response shape

`RequestHistoryItem` gains `seq`, `protocol`, `direction`, `resolvedPath` (omitempty), `responseCode`. Existing `ts`, `url`, `method`, `body`, `headers` are unchanged. The enclosing `{"data": [...]}` shape is unchanged; no cursor field is added.

## Risks / Trade-offs

- **Default order flips to `desc`** → update every test/doc; note it in CHANGELOG. Mitigation: `order=asc` reproduces old ordering.
- **Management traffic disappears from history** → intended, but a behavior change. Mitigation: document; operators can still observe via logs.
- **`seq` = commit order for HTTP** → a slow request can have a higher `seq` than a later request that completed first. Mitigation: document that `order`/`from_seq` are defined on `seq`, not `ts`.
- **Ring-buffer eviction** → `from_seq` may reference an evicted record. Mitigation: the predicate is a range filter over retained records; no error is raised.
- **SignalR hot path** → recording must not block the connection. Mitigation: reuse the existing in-memory store; keep the hook allocation-light.
- **Body parsing cost** → parsing every body per query. Mitigation: only parse when `body.*` is present, gate on `Content-Type`, cache per request.
- **`seq` as a JSON number** → theoretical JS precision loss above 2^53. Mitigation: accepted for a mock server; paging uses the string query form.

## Migration Plan

- In-memory only; no data migration. Deploying resets history as usual.
- Update specs, `api/openapi.yaml`, README, and CHANGELOG in the same change.
- Rollback: revert the change; new fields/params are additive except the default `order` flip and management exclusion.

## Open Questions

None that affect specs or task breakdown. P2 (`/_mock/stream` request events + SDK) is deferred to a follow-up change; the `api/asyncapi.yaml` contract note is the only artifact here.
