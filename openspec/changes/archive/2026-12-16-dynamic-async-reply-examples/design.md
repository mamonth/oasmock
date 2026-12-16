# Design

## Context

See `proposal.md` — Why. Current state that shapes the approach:

- `POST /_mock/examples` resolves an AsyncAPI target in `server_management.go`; `rejectNonEventAsyncConditions` rejects every non-`{$event.*}` condition before the request can reach the reply pipeline.
- The reply pipeline is `exampleEngine.renderAsyncMessage` → `exampleRegistry.selectDynamic` → `MessageHandler` → adapter (`ws_adapter.go` / `http_adapter.go` / `signalr_conn.go`). Dynamic replies currently live in `exampleRegistry` under `routeKey(mapping.Method, mapping.ChiPattern)`; `once`, `ttl`, and conditions already work there, but `delay`, `response.code`, and `response.headers` are ignored.
- The inbound handler is shared by `send` and `receive` operations: `ws_adapter` calls `HandleMessage` for connect-time receive snapshots and for every inbound frame; `http_adapter` calls it for every request. `action` currently only gates the connect-time WS receive snapshot. SignalR `Invocation` (`Completion.result`) and `StreamInvocation` initial snapshot (`StreamItem.item`) use `RenderMessageSpecs`; later stream pushes use the event path.
- `MessageHandler` returns `([]byte, error)`: `nil, nil` is occupied by the ws ack (`{}`), and `error` is written as a JSON error frame. There is no `no-reply` or `drop` outcome.
- Static send-reply examples come from operation/channel message examples (`loader.MessageSpecsFromAsync`); `Operation.Reply` is not parsed and stays out of scope.
- `x-mock-delay` is parsed by `extensions.ClassifyTrigger` but only consumed by event-driven emission; reply-path examples ignore it.
- `placeholder` condition values are pre-resolved only when the key references event/connection context; reply-path values are currently compared literally (`RS.EXT.30`).
- Request history currently records the inbound async exchange in `asyncMessageHandler` immediately after rendering and always uses HTTP 200; history is intentionally request-oriented and is not updated after the transport write.

## Goals / Non-Goals

**Goals:**
- Route dynamic async examples into exactly one plane: reply (per-channel inbound match) or emission (event/interval), preserving the emission plane.
- Make dynamic reply conditions, `once`, `ttl`, `delay`, deletion, and precedence explicit and testable, including on receive channels and SignalR inbound invocations.
- Make `once` consumption atomic and global across connections for both dynamic and static spec replies.
- Keep `response.code` required in `AddExampleRequest`; validate its HTTP range for AsyncAPI targets; no generated-schema field removal.
- Preserve WebSocket/SignalR keepalive/read-loop responsiveness and deterministic reply ordering under delayed replies.
- Make reply-path contexts actually usable: HTTP request query/cookies/headers/path/body, channel parameters, WS/SignalR connection metadata, and condition string templates (embedded `{$...}` interpolation with exact string comparison).
- Keep request history request-oriented: record when the inbound request is processed, without waiting for or being rewritten by delayed/cancelled transport writes.

**Non-Goals:**
- Changing the emission model: `receive` channels still emit on connect/schedule/events; `send` channels still react to inbound messages/requests. Reply processing does not move endpoints onto schedules or change event/interval semantics.
- `no-reply` / `drop` tri-state outcomes (R7) and connection abort semantics.
- `Operation.Reply` parsing/loading.
- Per-message headers for raw WebSocket frames (upgrade metadata remains in `{$connection.*}`).
- Per-connection `once`; SDK implementation in `oasmock-ts-sdk`.
- Post-write request-history mutation or guaranteeing history response metadata matches delayed/dynamic transport writes.
- Overriding SignalR stream pushes after the initial snapshot; only inbound-invocation replies/snapshots are covered.
- `{$connection.*}` on HTTP (rejected at registration because HTTP has no persistent connection).

## Decisions

### D1. One classifier for management async conditions

Replace `rejectNonEventAsyncConditions` with a classifier over the request's `conditions`, `interval`, and resolved target. Classification is independent of `mapping.Action`; `action` affects only connect-time receive emission (see D2).

| Input | Result |
|---|---|
| `interval > 0` + any `conditions` | 400 |
| `{$event.*}` + reply context (`{$request.*}`/`{$message.*}`/`{$channel.*}`) | 400 |
| `{$event.*}` (optionally `{$connection.*}`) | emission: event broker |
| reply context only (`{$request.*}`/`{$message.*}`/`{$channel.*}`), optionally combined with `{$connection.*}` | reply: dynamic registry |
| no conditions, `interval == 0` | reply: unconditional dynamic registry (legacy receive snapshot override retained) |
| `{$connection.*}` only or literal-only (no closed template context reference) | 400 (RS.MAPI.35) |
| any condition referencing `{$connection.*}` on an HTTP target | 400 (HTTP has no persistent connection) |
| `response.code` outside 100..599 on an AsyncAPI target | 400 |
| `delay`/`x-mock-delay` outside supported range or non-integral | 400 / load error |
| `{$event.name}` identity value containing any `{$...}` template (whole or embedded) | 400 / load error |

- All condition operand forms are valid operands: literal strings, embedded-template strings, whole-string expressions, non-string JSON scalars, and JSON-schema objects. Operand shape never causes a rejection by itself; only trigger/plane rules above do (e.g. a literal-only map has no trigger for an async runtime example).
- Conditions are classified from actual closed `{$...}` template tokens in their keys/values, parsed with the same template grammar used for evaluation — not from unrelated or malformed literal text. A reply example mixed with a real `{$connection.*}` template is valid on WS/SignalR, but HTTP rejects it before registration.
- The `{$event.name}` identity is a special case because it indexes the event subscription before any event fires. Its value MUST be a template-free, non-empty literal string. Any template (whole-string like `{$state.envName}` or embedded like `order-{$state.tenant}`) is rejected at load and registration; it is never subscribed under the literal template text and never silently downgraded to a wildcard. Event conditions without a `{$event.name}` pin retain wildcard identity and may use embedded templates evaluated at delivery time.
- `needsRuntimeRegistration` becomes `isEmissionExample` (event/interval only). Reply examples always use `registerDynamicExample`, not `runtimeExamples`, so `DELETE /_mock/examples/{id}` continues to find them in `exampleRegistry`.
- Literal-only/connection-only examples remain rejected by management validation. Static spec examples retain the existing load-time classifier (`extensions.ClassifyTrigger`) semantics; the change documents any differing validation scope rather than silently registering dead management examples.
- Reply conditions on `send` and `receive` channels both work for inbound messages/requests. `mapping.Action` does not reject inbound reply matching.

Alternative rejected: sending reply examples through `runtimeExamples`/`eventDriver`; that registry is tied to subscription/job teardown and has no per-inbound-message selection.

### D2. Reply pipeline vs receive emission and condition values

The shared render path must know its purpose; an inbound frame/request is not the same thing as a connect-time snapshot.

- **Inbound reply path:** `ws_adapter` read-loop frames, `http_adapter` requests, and SignalR inbound `Invocation`/`StreamInvocation` requests evaluate reply examples (all dynamic reply examples in registration order first — conditioned or unconditional — then static spec examples in definition order, per D4). This is true for both `action: send` and `action: receive`.
- **WS receive connect snapshot:** a `receive` channel's initial message on WebSocket connect is emission, not an inbound message. Conditioned dynamic reply examples MUST NOT select for this snapshot; static examples and unconditional dynamic examples retain existing behavior (unconditional dynamic examples continue to override the initial receive snapshot). Implement a render-intent flag/entry point instead of inferring intent from an empty payload.
- **HTTP receive polling:** each HTTP request to the route is an inbound request and uses the normal reply path.
- **SignalR:** inbound `Invocation` and initial `StreamInvocation` snapshot are reply path (D7); subsequent stream pushes are emission and never consult the reply registry.
- **Condition keys and values:** condition keys and string condition values are string templates for every context, including reply context. Every closed `{$...}` token is evaluated and interpolated into surrounding literal text (multiple tokens allowed; unmatched/unclosed `{$` remains literal). Rendered string operands compare with exact string equality; string-vs-number keeps existing numeric coercion; non-string values and JSON-schema condition objects keep existing JSON/schema behavior (whole-string expression keys retain their JSON type for schema validation, embedded-template keys render a string). Context classification parses the same closed template tokens, so malformed/literal text is not a false context reference. Evaluation failures/missing sources fail closed and log in verbose mode; non-matching/error conditions do not consume a one-shot example. This replaces the literal reply-value and full-expression-only rules in `RS.EXT.30`.
- **Contexts:** `{$request.*}`, `{$message.payload.*}`, `{$message.headers.*}` only where the transport supplies message headers, `{$channel.*}`, `{$state.*}`, `{$env.*}`, and `{$connection.*}` on WS/SignalR.
  - HTTP async requests carry query parameters, cookies, headers, path parameters, and parsed body into the request source; HTTP headers are also available as message headers as today.
  - Raw WS frames carry payload and channel/path parameters; no per-frame headers are invented. Upgrade metadata is available through `{$connection.*}` (id, channel, query, upgrade headers, path).
  - SignalR invocations use the invocation arguments as message payload (`single argument`, `multiple arguments as array`, empty object when none); connection metadata is available through `{$connection.*}`.
- Missing sources fail closed per existing match semantics.

### D3. Reply registry, atomic one-shot, TTL, delay fields

`dynamicExample` carries the existing `onceID`, `once`, `ttl`, `addedAt`, `conditions`, `response`, plus `delay` (milliseconds). Selection and one-shot consumption happen in one critical section in `exampleRegistry.selectDynamic`:

- check once-used, expiry, and conditions;
- if `once`, mark used before returning;
- return a value copy and render nested values without mutating stored maps/slices (a shallow struct copy is not sufficient; headers/body/conditions are reference-bearing). Render headers into a fresh map per match.

`once` remains global to the example across connections. TTL is measured from registration and is also checked at match time (not only by the sweep). A matched example is allowed to complete its delayed write even if TTL expires during the delay, because consume/render happens at match time.

Static spec reply `x-mock-once` is made atomic too: selection must consume via an atomic check-and-mark primitive rather than separate `isOnceUsed`/`markOnceUsed` calls; a concurrent loser falls through to the next selectable example. Registry lock ordering is fixed (dynamic registry lock, then once ownership, or a single unified lock) so select/sweep/delete cannot deadlock. Do not hold locks across transport writes; only selection/consumption state and condition evaluation are protected. `removeDynamic` and TTL sweep must not expose a returned example to races.

One-shot consumption at match time is explicit: if rendering, validation, delay scheduling, HTTP cancellation, or connection close prevents a write, the example stays consumed and is not restored; fallback only happens before selection or when an example is already ineligible. `delete` removes examples by id from the dynamic registry as today.

### D4. Precedence, stable route keys, static spec selection

Precedence is fixed and documented:

1. Dynamic reply examples for the channel, in registration order; first matching eligible example wins.
2. Static spec reply examples in their existing definition-order selection.

Within a channel the key is `(protocol, method, ChiPattern/full channel address)`, not just `method + ChiPattern`. Protocol/hub identity is part of the key so raw HTTP/WS routes and SignalR hub channel mappings cannot accidentally share examples. Parameterized channel addresses still share examples by route pattern; `{$channel.*}` conditions narrow to a parameter value. Channel isolation is by this key, not by connection; repeat tests for protocol isolation, hub channels, deletion, and TTL.

Static spec `x-mock-match` selection is unchanged (no new conditional-first bucket); a spec author must order examples so a catch-all does not shadow a conditional example.

### D5. Render result, delayed scheduling, and transports

`MessageHandler` returns a small internal result instead of `([]byte, error)`. The result carries at least:

- whether a reply was produced (explicit `Produced`/`HasReply` so `nil` payload and no-reply/ack remain distinguishable),
- rendered payload bytes,
- optional HTTP status and rendered headers (HTTP target),
- delay (milliseconds),
- optional transport metadata; it intentionally does not yet carry a `Reply/NoReply/Drop` action (adding that later is additive, but the produced flag must exist now).

Reply flow:

1. Adapter receives inbound frame/request; engine builds evaluator (`request`, `message`, `channel`, `state`, `env`, and `connection` when available).
2. Matching example is selected and consumed; payload (and HTTP status/headers for a dynamic HTTP reply) is rendered against that evaluator.
3. Result carries `delay`; adapter schedules the write.
4. Payload and header rendering never waits for the delay.

**WS/SignalR ordered write scheduler:**

- Each connection gets a serialized reply-write scheduler. Every adapter-generated reply write — delayed reply, zero-delay reply, ack `{}`, and error frame — is submitted in match order. A later zero-delay reply MUST NOT overtake an earlier delayed reply. The read loop never sleeps; it remains responsive for subsequent frames and control/ping frames.
- Immediate server pushes/event deliveries continue through `wsWriter`; ordering guarantees in this change apply to the connection's reply stream (including ack/error. If a push and delayed reply race, both use `wsWriter` serialization, but a push is not a reply and is not required to wait behind a delayed reply unless explicitly enqueued with a reply sequence).
- Pending reply writes are cancelled on connection close and server shutdown. Once consumption already happened remains consumed.
- Delay and queue bounds are explicit and validated: supported reply delay is limited to `maxAsyncReplyDelayMs` (24 hours = 86,400,000 ms) to prevent `time.Duration` overflow; pending reply writes per WS/SignalR connection are capped (default 1024). Exceeding the delay bound is rejected at management registration/load. If the pending queue is full at schedule time, the WS/SignalR connection is closed with close code 1013 (`Try Again Later`) and reason `reply queue full`; pending timers are cancelled and no further replies are written. HTTP has one per-request timer and no per-connection queue.
- HTTP waits on a timer/select with `r.Context()` and skips writing if the client cancels. If the write already started, cancellation is best-effort at the adapter boundary.

Alternative rejected: sleeping inside the WS read loop; it blocks inbound processing and keepalive and can reorder responses.

### D6. HTTP vs WS/SignalR response fields

- AsyncAPI `http` dynamic reply: `response.code` (validated 100..599 for AsyncAPI targets) → HTTP status; `response.headers` → HTTP headers rendered at match time into a fresh map; user-supplied `Content-Type` (case-insensitive match) wins over the adapter default `application/json`; `response.body` → rendered body. If no user `Content-Type` is present, set `application/json`.
- AsyncAPI `ws` and SignalR dynamic reply: `response.body` → frame payload / `Completion.result` / initial `StreamItem.item`; `response.code` and `response.headers` are accepted/validated but ignored. Error replies are application payloads (`{id, status, error}`).
- Static spec replies keep their existing payload/status contract (no new HTTP status field); headers declared by the AsyncAPI message example (`headers`/`x-mock-headers`) are rendered at match time and applied to HTTP responses, while WS/SignalR ignore them.
- `response.code` stays required in the async branch of `AddExampleRequest`; clients/SDK supply `code: 200` for WS/SignalR replies. Validation is performed in the handler for AsyncAPI targets without changing the request schema shape (descriptions in `api/openapi.yaml` document the 100..599 range; `response.code` is never made optional).

### D7. SignalR dynamic replies in scope

Dynamic replies cover inbound SignalR **request** responses, not subsequent stream emissions:

- `Invocation` (type 1) by operation ID: dynamic reply may replace `Completion.result`; operation is resolved to its channel address; conditions evaluate against invocation arguments as message payload and connection context; `response.code`/`response.headers` are ignored.
- `StreamInvocation` (type 4) by channel ID: dynamic reply may replace the **initial** snapshot `StreamItem.item`; later pushes on the open stream remain emission (event/interval) and never select dynamic examples.
- `once`, `ttl`, `delay` apply with the same global atomic semantics. `delay` uses the SignalR connection's ordered reply scheduler.
- Stream registration integrity: for a delayed initial snapshot, the stream is registered atomically with (or after) the delayed snapshot write, so server pushes cannot overtake the snapshot and the client cannot observe a stream before its snapshot. No dynamic reply is selected for subsequent items on that stream.
- Management target resolution for hub channels already works via `hubRouteMapping`; registry keys include `signalr`/channel identity (D4). If a hub channel is targeted, dynamic reply registration is accepted and used by Invocation/StreamInvocation paths; `DELETE` removes it.
- `action` on SignalR operations does not exclude dynamic reply handling for inbound invocations; operation/channel mapping is used to locate the registry key.

### D8. Request history remains request-oriented

`GET /_mock/requests` is a history of inbound client requests/exchanges, not a transport-write completion log. Preserve current recording timing:

- The async exchange record is created immediately while processing the inbound request, before any reply `delay` and before the actual transport write.
- History records are not updated after delayed writes, dynamic HTTP status/header changes, HTTP cancellation, or WS/SignalR disconnect. Existing `responseCode`/response metadata remains the recording-time snapshot and is not guaranteed to equal the actual delayed/dynamic transport reply.
- Tests must assert that the record exists while a delayed reply is still pending and remains the single record after cancel/disconnect. No history API expansion is part of this change.

### D9. One-shot failure, TTL, and disconnect semantics

- `once` is consumed atomically at match time, before payload/header rendering and before any delay scheduling. If rendering returns an error, the client receives the transport error (or HTTP 500) and the example is not restored; there is no automatic fallback to the next example after a selected example fails to render.
- If HTTP request context cancellation or WS/SignalR close occurs during delay, the selected example remains consumed, queued writes are cancelled, and history remains the inbound record from D8.
- Non-matching conditions or evaluation failures do not consume `once`; they fall through to the next eligible example/static reply.
- TTL expiry during a delay does not reject an already-matched write; TTL is rechecked at selection. TTL sweep/delete removes future eligibility.
- All these failure paths require explicit spec scenarios and unit/integration tests.

### D10. Concurrency and lock behavior

- One-shot check+consume is atomic across goroutines for dynamic and static replies; concurrent requests can never both consume the same one-shot example.
- Concurrent dynamic selection, `DELETE /_mock/examples/{id}`, TTL sweep, and registration are race-free under `go test -race`; returned examples cannot point into a slice that delete/append reallocates, and rendered values never mutate stored maps.
- Condition evaluation/schema validation must not occur while an adapter write lock is held; registry locks are never held across network writes. Lock acquisition order between dynamic registry and once state is fixed.
- Behavior scenarios must cover concurrent once selection (one winner, others fall through), concurrent delete/TTL versus match, no stale matches after delete/TTL, and no data race under `-race`.

### D11. Condition value resolution and contexts

- Condition keys and string condition values are string templates evaluated for all condition contexts (not only event/connection keys): closed `{$...}` tokens are interpolated into literal text, rendered string operands compare with exact string equality, string-vs-number keeps existing numeric coercion, and JSON-schema condition objects keep typed key validation (embedded-template keys render a string). Unmatched/unclosed `{$` stays literal and classification inspects only closed template tokens. Missing sources/evaluation errors fail closed with verbose warning and no once consumption. This is a behavioral change from `RS.EXT.30`; update the extensions spec delta and tests.
- Reply matching on HTTP supports `{$request.query.*}`, `{$request.header.*}`, `{$request.cookie.*}`, `{$request.path.*}`, `{$request.body.*}`, `{$message.payload.*}`, `{$message.headers.*}`, `{$channel.*}`, `{$state.*}`, `{$env.*}`; `{$connection.*}` is rejected at registration with 400.
- Raw WS supports payload/message/channel/state/env/request path/body and connection metadata; it does not expose per-frame message headers. SignalR supports invocation arguments as message payload plus connection/channel/state/env/request contexts where available.
- `{$connection.*}` in reply conditions is supported on WS/SignalR only; HTTP validation returns 400 with a clear error and registers nothing.

## Risks / Trade-offs

- **Behavioral compatibility changes (highlight for release notes):**
  - Previously rejected reply-context conditions now return 200 and register a dynamic reply instead of 400. No schema breaking change, but request outcomes change.
  - `delay` on an async reply example was previously accepted and silently ignored; it now actually delays the reply. Existing clients that sent `delay` must expect latency.
  - Static spec replies carrying `x-mock-delay` were previously immediate; they now delay. Remove or adjust such fixtures if timing was unintentional.
  - Dynamic HTTP async replies now set HTTP status/headers from `response.code`/`response.headers` instead of always 200/ignoring headers; user `Content-Type` overrides the default; invalid status ranges are rejected at registration.
  - Dynamic replies now take precedence over static spec replies for conditional reply contexts, consistent with existing unconditional dynamic replies. A dynamic example that matches broadly can mask all static examples.
  - One-shot consumption becomes atomic and global for dynamic and static replies; concurrent requests can no longer both use the same once example. Tests relying on the race are not valid.
  - Condition keys/string values are now string templates: embedded templates are interpolated, and string-vs-string comparison is exact (so numeric-looking strings like `"042"` and `"42"` no longer match). String-vs-number keeps existing numeric coercion; JSON-schema object conditions keep typed key validation. Update fixtures/tests that relied on the old behavior (`RS.EXT.30`).
  - Templated `{$event.name}` identity values (whole or embedded) are now rejected at load/registration; event conditions without an identity pin still use wildcard subscriptions and may use embedded templates at delivery time.
- **No wire-schema breaking removal:** `response.code` stays required; no fields are removed or renamed; `AddExampleRequest` oneOf branches stay.
- **WS/SignalR delayed queue memory/lifecycle:** pending writes are bounded by per-connection cap (1024) and max delay (24h); overflow closes the connection with code 1013 and cancels timers; shutdown cancels all pending timers. Queued delayed writes still need to be covered by race tests.
- **FIFO vs per-message latency:** FIFO for ordered replies means one delayed reply holds subsequent replies (including zero-delay/ack/error) on the same connection. Mitigation: documented default; explicit out-of-order flag is out of scope.
- **Match-time render with mutable state:** delayed payload/headers intentionally reflect match time, not write time. Changing state during the delay will not update the rendered payload/headers. Headers must render into a fresh map to avoid cross-request leakage.
- **TTL vs delay / once failures:** examples can expire after match or fail/cancel during delay; selected example still completes the write because match-time render/consume already happened. Render failure/cancel/disconnect keeps the once example consumed; document in specs and test.
- **Global `once` and parallel connections:** the first matching connection across all connections consumes the example; tests must not assume per-connection isolation for once. Channel isolation still applies by protocol/channel key.
- **Parameterized channel key sharing:** dynamic examples are keyed by route pattern + protocol, so `/users/{id}` examples are shared across concrete ids unless `{$channel.*}` conditions narrow them. Call this out in SDK/docs.
- **Raw WS headers:** `{$message.headers.*}` fails closed on raw WS frames; upgrade headers are `{$connection.header.*}` only on event/connection/reply contexts where connection exists.
- **Template escaping/grammar:** only closed `{$...}` tokens are interpolated; unmatched/unclosed `{$` remains literal. Escaping a literal closed template is out of scope, so users cannot currently express literal text containing a valid-looking `{$...}` token; this is documented as a limitation.
- **Template grammar consistency:** condition classification, connection partitioning, and condition evaluation share one template parser (`internal/runtime/template.go`) so malformed or literal text cannot cause false classification or wrong delivery phase.
- **HTTP `{$connection.*}`:** rejected at registration (400); there is no synthetic HTTP connection. `{$request.query.*}`/cookies/headers must be forwarded by the HTTP adapter for the example to work.
- **SignalR complexity:** delayed initial `StreamItem` must not race stream registration; dynamic reply covers only inbound Invocation/initial snapshot, not later pushes. `Invocation` maps operation target to channel key.
- **HTTP cancellation race:** a client cancel during delay must prevent a write; if the write already started, cancellation is best-effort at the adapter boundary. History is not updated either way.
- **History semantics:** request history records at inbound processing time and may not show actual delayed/dynamic response status/headers; this is deliberate and documented as a non-goal.
- **OpenAPI schema sync:** generated request schema is validated in tests; validation rules change in handler/classifier code, not by weakening the schema, so no generated-schema drift is expected. Keep `response.code` required; document/range-validate 100..599 for AsyncAPI targets.
- **SDK mismatch:** SDK may expose `payload` while REST uses `response.body`; SDK wrapper fills `response.code: 200` and maps fields. No SDK code in this repo, so contract docs are the only deliverable here.
- **No `no-reply`/`drop`:** tests that need silence or aborted WS/HTTP connections remain unsupported; R7 is recorded as future work requiring a tri-state handler result. The result type still carries an explicit produced flag so ack/no-reply remains distinguishable.

## Migration Plan

- Deploy with the new classifier, render intent, connection context forwarding, condition string templates (embedded interpolation, exact string comparison, typed JSON-schema keys) with templated event-identity rejection, response validation, and transport result type; existing valid unconditional dynamic async replies keep working.
- Existing conditional async examples that previously failed validation now register; clients can opt in. Existing delayed reply fixtures may need their delay removed if immediate reply was intended.
- Update static spec `x-mock-once` consumption to the atomic primitive; concurrent tests must expect one winner.
- Rollback: revert the change; no persistent state or wire-format migration is required. Dynamic examples are in-memory and reset on restart.
- Update `api/openapi.yaml` descriptions/validation semantics, `docs/extensions.md`, `docs/architecture.md`, `README.md`, and `CHANGELOG.md` in the same change; mention the behavioral shifts above explicitly (including condition string templates/exact string comparison, templated event-identity rejection, HTTP status/header behavior, SignalR scope, history timing, and reply queue limits).

## Open Questions

None affecting specs/tasks. SDK implementation and R7 no-reply/drop are follow-ups.
