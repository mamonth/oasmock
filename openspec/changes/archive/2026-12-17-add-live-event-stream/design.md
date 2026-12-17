# Design

## Context

The existing server already has a management WebSocket at `GET /_mock/stream` with `event`, `push`, `consumer`, and `schedule` envelopes, plus connect-time `events`/`channels` filters (`internal/server/manage_ws.go`). Request history is stored separately in `internal/history` and exposed only through `GET /_mock/requests`; history records currently get their sequence from `RingBuffer.Add` when the exchange commits.

This change turns `/_mock/stream` into a live event stream with deterministic ordering, request lifecycle events, example selection events, expanded consumer metadata, plural filters, and explicit subscription/backpressure semantics. See `proposal.md` for motivation and `specs/` for the behavioral contract.

## Goals / Non-Goals

**Goals:**

- One live, ordered event stream covering requests/responses, example selection, consumers, events, pushes, and schedules.
- A single global monotonic sequence from one source of truth, with history `seq` anchored to `request.accepted`.
- Reliable live observation boundary for tests: `subscribed` acknowledgement before events, no replay.
- Non-blocking publication so slow stream clients cannot stall mock traffic.
- Additive wire compatibility for existing stream consumers where possible; explicit documentation of changed history `seq` semantics.

**Non-Goals:**

- No event replay, cursor resume, or persistence beyond the in-memory request history ring buffer.
- No new WebSocket/SSE endpoint and no changes to the `GET /_mock/requests` response shape.
- No separate synthesized `reconnect` event; clients correlate disconnect/connect pairs.
- No server-side deduplication or client acknowledgement protocol for subscribers.
- No change to existing async history recording-time snapshot semantics beyond making the lockstep assumptions explicit; stream lifecycle events are independent.

## Decisions

### 1. Extend `/_mock/stream`, keep one stream

Use the existing management WebSocket rather than a dedicated `/_mock/requests/stream` or SSE.

- One socket gives one total order for request, example, consumer, event, push, and schedule events; one `seq` is meaningful across types.
- Existing WS lifecycle, keepalive, idle reaping, TLS, and `wsWriter` behavior are reused.
- SSE offers no replay benefit (replay is out of scope) and would duplicate transport lifecycle logic.
- Existing `events` and `channels` filters remain supported; new parameters are additive. Existing clients that ignore unknown envelope types continue to work.

### 2. Envelope format and canonical event names

Keep the existing `manageEnvelope` shape: `type`, `ts`, optional `seq`, and one nested payload key per type with an `action` field.

- New wire types: `request` (`accepted`), `response` (`sent`), `example` (`picked`).
- Existing types remain: `event`, `push`, `consumer`, `schedule`.
- Every domain envelope gets `seq`; the `subscribed` control frame has `type:"subscribed"`, `ts`, and no `seq`.
- Canonical event name for filtering is `type.action` when `action` is present, otherwise `type`. `types` matches these names and globs (`request.*`, `consumer.*`).

`request.accepted` carries request-phase data only; `response.sent` carries response-phase data only; `example.picked` carries example identity/selection data. Correlation uses `requestId` (and `connectionId` where applicable), with no duplicated request fields in later envelopes.

### 3. Exchange context is the carrier for correlation and filters

Introduce an exchange lifecycle context owned by the server for every inbound mock exchange:

- `requestId` — allocated once at acceptance, reused in events and the history record;
- `acceptedSeq` — global sequence allocated when `request.accepted` is emitted;
- request filter view (protocol, method, path/resolvedPath, query, headers, parsed body, raw body);
- optional connection context (`connectionId`, channel/path metadata).

This context is propagated through sync HTTP/RPC middleware, AsyncAPI HTTP/WS adapters, and SignalR invocation paths. It lets request filters evaluate `response.sent` and request-correlated `example.picked` without resending request fields, and lets the history record use the accepted sequence.

### 4. One event hub owns sequence, ordering, and fan-out

A single event hub (either a dedicated component used by `manageStream` or a refactored `manageStream` with a publisher API) owns:

1. the global `seq` counter;
2. timestamp assignment;
3. filter evaluation per subscriber;
4. atomic enqueue into per-subscriber queues.

Publication assigns `seq` and enqueues to matching subscribers under one critical section; writers serialize JSON and send from their own goroutine. This guarantees per-subscriber order matches `seq` even with concurrent producers. Sequence assignment happens even when there are zero subscribers, because inbound history records depend on the accepted sequence.

The hub exposes operations for domain event publication plus a sequence allocation path for history records that do not originate from an accepted inbound exchange (for example outbound push records). All such records still draw from the same global counter.

### 5. Event timing and producer boundaries

- **`request.accepted`**: emitted after the request body is captured and a `requestId`/`seq` are allocated, before invoking mock handling or applying response delay. Management routes under `/_mock/` are excluded.
- **`response.sent`**: emitted when the transport writes the response/reply/ack/error for an accepted exchange, with response-only data. For sync HTTP/RPC, this is after the handler returns; for delayed/dynamic AsyncAPI replies, it is tied to the actual scheduled write completion, not to history-record creation time. Drops, cancellations, and disconnects that write no response emit no `response.sent`.
- **History record commit**: for inbound exchanges, the record is stored with `acceptedSeq`; sync history is added when the handler completes, async history keeps its existing recording-time snapshot semantics. Outbound history records allocate a sequence from the same hub at commit.
- **`example.picked`**: emitted after static/dynamic/async selection succeeds, including non-once examples. For one-shot examples it is emitted after `consumeOnce` wins, outside the registry lock. It carries public example identity (`exampleId`, route/channel, protocol, `once`, `consumed`) and the exchange context when present.
- **Consumer lifecycle**: extend lifecycle hooks to pass full `ConsumerInfo` and close metadata; capture connection data before unregistering. Disconnect reports the actual protocol (fixing the current hard-coded `ws`) and close code/reason when known. No reconnect synthesis.

### 6. Filters: plural, composable, request-context aware

Introduce a stream-filter parser with plural parameters:

- `types`, `methods`, `paths`, `path_globs`, `path_prefixes`, `protocols`, `response_codes`, `body.<field>`, `query.<field>`;
- values within one parameter are ORed; different parameters are ANDed;
- both comma-separated values and repeated query keys are accepted;
- `*` glob matching applies where glob semantics already exist (`types`, `path_globs`, existing `events`/`channels`).

Filter semantics:

- `types` is the primary family selector and matches canonical event name/globs.
- Request filters apply to `request.accepted` directly and to `response.sent`/request-correlated `example.picked` via the captured exchange context.
- `response_codes` applies only to `response.sent`; it must not suppress `request.accepted` because the response code is unknown at acceptance time.
- A filter whose field is not applicable to an envelope does not exclude that envelope, matching existing `events`/`channels` behavior; clients use `types` to scope families.
- Existing `events`/`channels` behavior is unchanged.
- On upgrade requests, invalid filter values return HTTP 400 before upgrading. Non-upgrade requests retain HTTP 405.

Shared matching helpers with history filters should be extracted rather than duplicating body/query/protocol matching logic.

### 7. Subscription boundary and backpressure

After a subscriber is added, enqueue a `subscribed` control frame before releasing the hub lock; any later event is enqueued after it. The writer sends it first. This gives no-replay clients a deterministic starting point.

Replace synchronous broadcast with per-subscriber bounded queues and dedicated writer goroutines.

- Publication is non-blocking.
- On queue overflow, mark the subscriber failed, close its socket with WebSocket close code `1013` (Try Again Later), and remove it.
- Existing ping/pong and idle read-deadline behavior stay connected to the reader/writer lifecycle; shutdown cleans up writer goroutines.
- Close-code semantics make an incomplete stream observable instead of silently dropping events.

### 8. History sequence integration

`RequestRecord.Seq` becomes preassignable:

- `RingBuffer.Add` preserves a non-zero `record.Seq` and advances its internal fallback counter so later auto-assigned adds cannot collide; zero still auto-assigns as before.
- Inbound HTTP/RPC/async/WS/SignalR exchanges set `Seq` from `acceptedSeq` before calling `HistoryStore.Add`.
- `GET /_mock/requests` continues to sort/filter/page by `seq`; docs and tests acknowledge sparse, acceptance-ordered sequences.
- `Clear` does not reset the global event sequence; history remains independent from stream subscription/backpressure state.

## Risks / Trade-offs

- **History `seq` semantics change** → Explicitly marked breaking in proposal/spec; update REST tests and docs; keep `from_seq` opaque and exclusive so clients using it as a cursor continue to work.
- **Sparse history sequence can surprise exact-number assertions** → Audit existing tests/specs for `1,2,3` assumptions and replace with monotonic/relative assertions where appropriate.
- **Event ordering across goroutines** → Assign `seq` and enqueue under one hub lock; never assign in one place and enqueue later.
- **Slow subscriber memory/CPU cost** → Bounded queues, non-blocking publish, fixed overflow close policy; tests exercise overflow with a small queue.
- **Async response timing diverges from recording-time history snapshot** → Keep history semantics unchanged and emit stream `response.sent` from transport completion hooks; test delayed and dropped/cancelled paths explicitly.
- **Producer coverage gaps (WS frames, SignalR, outbound pushes)** → Centralize exchange context/hook plumbing and add tests per protocol boundary, not just HTTP middleware.
- **Consumer hook API changes** → Update ws/SignalR hooks and mocks together; preserve existing event shapes additively (new fields only).
- **No replay means missed events before `subscribed` or after disconnect** → Document explicitly; clients wait for `subscribed` before triggering; REST history remains the recovery snapshot for requests.

## Migration Plan

No persisted data or migration is required. Existing stream clients should treat the first `subscribed` frame and unknown envelope types as control/additive frames; clients using `GET /_mock/requests` as a snapshot remain compatible, while consumers asserting dense history `seq` must switch to relative/monotonic assumptions. Rollback is a code revert; no data format migration is needed.
