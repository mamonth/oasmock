# Design

## Context

See `proposal.md` — Why. Current state that shapes the approach:

- HEAD already contains the completed `dynamic-async-reply-examples` implementation: `ReplyResult` (`internal/server/protocol.go`), ordered `replyScheduler` for WS/SignalR (`internal/server/reply_scheduler.go`), dynamic async reply examples with atomic `once`, `ttl`, `delay`, HTTP status/headers, and `x-mock-delay` for AsyncAPI replies/emissions. Its delta specs are not yet archived into `openspec/specs`; archive/sync that change first.
- `x-mock-delay` and management `delay` are integer-millisecond only. `delay: 0` is currently indistinguishable from "not declared" in `dynamicExample.delay`, `ReplyResult.DelayMs`, `Trigger.Delay`, and `ChannelSubscription.Delay`.
- OpenAPI sync responses (`server_http.go` pipeline, `responseResult`) ignore `x-mock-delay`; `POST /_mock/examples` rejects `delay` on sync targets (`rejectSyncTimingFields`).
- Global delay is a `time.Sleep` middleware in `server_routes.go`, defaults to 100 ms in `cmd/oasmock/mock.go`, applies to management routes and WS upgrade, and is not context-cancellable. `RS.MSC.35` already specifies immediate default response.
- Request history records async exchanges before reply delivery (`D8` of the previous change), HTTP history through `requestHistoryMiddleware` with `responseRecorder` defaulting status to 200, has no `delay` field, and does not represent "no response written".
- The codebase already has a `Hijack` passthrough on `responseRecorder` and WS `wsWriter` serialization (`wsWriter.mu`), plus `abort()` for abrupt management disconnect.
- `drop`/no-reply was explicitly deferred as R7 in the previous change; `hang` is out of scope for this iteration.

## Goals / Non-Goals

**Goals:**
- One delay concept with explicit local presence and one effective-delay policy across HTTP, WS, SignalR, event/periodic pushes, and RPC.
- Global delay default 0, scoped to mocked responses/pushes only, never management endpoints; local delay overrides in either direction including explicit zero; RPC batch uses max effective delay.
- Per-example `drop: reset | close` with transport-specific execution for HTTP/1.1, raw WS, SignalR, and RPC, preserving existing ordering/cancellation guarantees and GRASP boundaries (Information Expert for parsing/policy, Controller/Protected Variations for transport adapters).
- Minimal, additive external contract change: `delay` accepts duration strings; top-level `drop` is added; `response.code` stays required; history adds only `delay` and uses `responseCode: 0` for dropped exchanges.
- Shutdown and request cancellation release all pending timers/connections without goroutine or socket leaks.

**Non-Goals:**
- `hang` / `hangMs` / "silent timeout" behavior.
- Request-stream (`R9`) events and any live-history API expansion; `durationMs`, `responseWritten`, `drop` fields are not added to history.
- Sub-millisecond delay precision; HTTP/2 RST specifics (best-effort close); Toxiproxy-style shaping.
- SDK implementation (`oasmock-sdk`); only the server contract and docs change.
- Altering emission classification or template/reply matching rules from the previous change.

## Decisions

### D1. Delay value parsing and presence (`extensions` = Information Expert)

Add one shared parser in `internal/extensions` used by both spec extraction and management decoding:

- Accept integer/JSON number milliseconds and Go duration strings (`time.ParseDuration`); round duration strings to the nearest whole millisecond (`math.Round` on nanoseconds/millisecond, overflow-safe). Preserve the existing 0..`MaxReplyDelayMs` (86,400,000 ms) bound; reject negative, unparseable, and over-bound values. Fractional JSON numbers remain rejected per the existing `RS.EXT.36` rule.
- Value accessors return `(ms int, present bool, err error)` where `present` distinguishes absent from explicit `0`. Add `DropMode` parsing: `""` (absent), `reset`, `close`; unknown values are validation errors.
- `extensions.Trigger` and `loader`-facing subscriptions carry `Delay` plus `HasDelay`; `dynamicExample` carries `delay` plus `hasDelay`; `ReplyResult` and `responseResult` carry `Drop` and `HasDelay` (or a small value struct with both).
- Validate `x-mock-drop` at load: AsyncAPI examples through `ClassifyTrigger`/loader, OpenAPI response examples through a new schema-load validation pass using the same `extensions` parser; management requests through the shared parser after JSON schema validation (400 with clear messages). Reject `x-mock-drop` on emission examples (`{$event.*}` / `x-mock-interval`).

Alternative rejected: keep `delay` as integer-only and add a separate `delayMs`/string field — duplicates concepts and contradicts the requested unification.

### D2. Effective delay policy

One pure helper computes `effectiveDelay(localMs, hasLocal, global)`: return local when `hasLocal`, otherwise global. It is applied by the owner of the final emission boundary, using the server's `Config.Delay`:

- OpenAPI sync HTTP: `selectAndGenerateResponse`/handler computes effective delay into `responseResult`; handler waits before writing or dropping.
- AsyncAPI replies (HTTP/WS/SignalR): the engine/reply pipeline resolves effective delay into `ReplyResult.DelayMs` (using `hasDelay` from dynamic/static example and global delay), so adapters and schedulers receive the final value and stay ignorant of global config.
- Event/periodic/connect/receive pushes: `messageDelivery` resolves effective delay using the subscription/example `HasDelay` and global delay before scheduling delivery; pending waits observe the existing shutdown signal.
- RPC: `selectAndGenerateResponse` returns each call's effective delay; `RpcHandler` waits the maximum across response-producing calls once per HTTP response.
- Management endpoints: they never consult the effective-delay policy for global delay. Explicit management `delay` fields (async push, fire-event) remain their own request-scoped timers.

Global default becomes `0` in `cmd/oasmock/mock.go`; `Config.Delay` stays a `time.Duration`. The global middleware is removed from `server_routes.go`. Per-rule local delay sources:

| Example/source | Local delay source | Presence |
|---|---|---|
| OpenAPI static example | `x-mock-delay` | `ValueDelay` `present` |
| Management sync/async example | top-level `delay` | decoded field presence |
| Async static reply/emission | `x-mock-delay` | `ValueDelay` `present` |
| Dynamic async reply/emission | top-level `delay` | decoded field presence (including `0`) |

### D3. Drop result and GRASP boundaries

- Add transport-neutral `DropMode` (`reset` / `close`) to `extensions`; add `Drop` to `dynamicExample`, `responseResult`, and `ReplyResult` (additive internal fields). `MessageHandler` signature remains unchanged.
- Selection, conditions, `once` consumption, `set-state`, and match-time rendering keep their current timing; `drop` only changes the transport outcome. Drop takes precedence over writing status/headers/body. Delay always runs before drop.
- Transport adapters/executors own socket mechanics (Information Expert for transport, Protected Variations for protocols); the engine never calls `Hijack`, `SetLinger`, or WebSocket close APIs.
- Drop is allowed only on reply/response examples; emission/periodic examples reject it at load/registration (400).

### D4. HTTP drop executor

Introduce a small shared HTTP executor (server package) used by OpenAPI sync responses, AsyncAPI HTTP replies, and RPC responses:

- Wait effective delay with `select` on a timer, the request context, and a server lifecycle context canceled in `Shutdown`; return without writing on cancellation.
- For `drop == reset`: `Hijack` the response writer (reuse/extend `responseRecorder.Hijack`), unwrap TLS (`NetConn()`/underlying interface) to reach `*net.TCPConn`, call `SetLinger(0)` best-effort, then `Close` without writing any bytes → RST/abrupt close.
- For `drop == close`: `Hijack` and `Close` without writing any bytes → clean FIN.
- Ensure no headers/status were written before deciding to drop. On HTTP/2 where `Hijack` is unavailable, close best-effort; RST specifics are out of scope.
- `responseRecorder` tracks whether headers/body were written (default status no longer implicitly 200 for dropped/unwritten responses) so history records `responseCode: 0`.
- RPC: if any selected response-producing call has a drop, drop the entire HTTP transport after the batch's maximum effective delay; notifications have no response to drop and do not block response delivery.

### D5. WS and SignalR drop via the ordered reply scheduler

- Extend `replyScheduler` to schedule a transport-neutral action at a due delay instead of only a `write func()`. `scheduledReply` can carry an action closure; existing FIFO ordering still means a delayed drop or reply cannot be overtaken by later frames on the same connection.
- `wsWriter` gains explicit transport methods: abrupt reset (close without a close frame; use underlying TCP conn with linger 0 where available) and graceful close (send WebSocket close frame code 1000, then close). SignalR uses the same `wsWriter` and scheduler.
- When a matched reply has drop, the adapter submits the drop action with the effective delay (instead of enqueueing the payload write). Immediate drop is delay 0. After executing, the connection closes and pending scheduler entries are canceled.
- SignalR `Invocation` and initial `StreamInvocation` snapshot: a dropped snapshot must not register the stream as visible before/without the snapshot (preserving the existing snapshot/registration atomicity); a dropped reply cancels pending writes for that connection.
- Read-loop remains non-blocking during delay; other connections/channels are unaffected. Existing scheduler cancellation on disconnect and server shutdown covers pending drop actions too.

### D6. Global delay scope and exclusions

- Remove the router-level sleep middleware. Global delay is applied only at mock emission/reply boundaries described in D2.
- Management sync endpoints (`/_mock/examples`, `/_mock/requests`, `/_mock/stream`, state, etc.) and async management endpoints (`/_mock/async/messages`, `/_mock/events`, consumer operations) never add global delay. Explicit management delay fields remain request-scoped and unaffected.
- Previously global middleware also delayed WS upgrade handshakes; after this change the upgrade itself is immediate, while mocked WS/SignalR frames/pushes use the effective delay. This is an intentional behavioral change.
- OpenAPI/AsyncAPI HTTP adapters, RPC, event delivery, and periodic delivery use effective delay; `Config.Delay` is passed through constructors/engine config rather than read from globals.

### D7. Cancellation, shutdown, and resource lifetime

- Add a server lifecycle context canceled once in `Shutdown` (before/alongside adapter and HTTP server shutdown). HTTP delay/drop waits select on it; WS/SignalR schedulers are closed by existing adapter/hub shutdown; event delivery already uses its shutdown channel.
- On server shutdown all pending delays/drops are canceled; hijacked sockets associated with pending drop actions are closed; no response/drop executes after shutdown. `http.Server.Shutdown` is not allowed to wait for long delayed handlers that should be canceled.
- Timers use `time.NewTimer` with `Stop`; no goroutine leaks after N repeated delayed/dropped requests. Tests should exercise repeated lifecycle runs.

### D8. History contract (minimal)

- Extend `ResponseRecord`/history API minimally with `delay` (milliseconds) when an effective delay > 0 was applied; do not add `durationMs`, `responseWritten`, or `drop` fields.
- For an exchange whose response was dropped, record `responseCode: 0` and no response body/status (HTTP and async/SignalR/RPC paths). For async records created before delay/write (preserving prior request-oriented semantics), pass whether a drop was selected and the effective delay at recording time so the record still reflects `responseCode: 0`/`delay` without delaying record creation.
- History ordering, filters, pagination, and sequence assignment are unchanged; request-stream (`R9`) remains out of scope.

### D9. External API and validation

- `api/openapi.yaml` (single source of truth; regenerate embedded `AddExampleRequestSchemaJSON` via existing generator):
  - top-level `delay`: accept integer or duration string; document rounding and 0..24h bounds; allow on both sync and async branches (remove `delay` from the sync not-fence); `interval` stays async-only.
  - top-level `drop`: additive optional field, enum `reset | close`; document reply/response-only scope and rejection on emission examples.
  - keep `response.code` required for all targets; no existing fields removed/renamed.
- Management validation uses shared parser for delay/drop and rejects invalid combinations with HTTP 400 and clear messages. `validate: false` behavior and OpenAPI body validation stay unchanged; drop examples may omit body.
- `docs/extensions.md`, `api/openapi.yaml`, and affected specs document the additive contract and behavioral notes. SDK is external; its contract should accept duration strings and top-level drop.

## Risks / Trade-offs

- **Behavioral changes from global delay** (default 100→0, management no longer delayed, WS upgrade no longer delayed, global now affects pushes/WS/SignalR) → document in CHANGELOG and update tests; add explicit integration coverage for management exclusion and local override.
- **Hijack/HTTP/2/TLS edge cases** → use best-effort reset (unwrap TLS, `SetLinger(0)` when TCP), clean close fallback where hijack unavailable; document HTTP/2 RST out of scope; test HTTP/1.1 explicitly.
- **Drop + once/render semantics** → document that `once` stays consumed even if the connection drops during delay; drop does not restore fallback examples.
- **WS drop vs ordered scheduler** → drop must be enqueued in FIFO order to avoid out-of-order frames; closing connection cancels pending entries; test immediate and delayed drop with queued replies.
- **SignalR snapshot registration** → delayed/dropped initial snapshot must not expose an open stream before/without its snapshot; keep atomic write/registration and test drop during delay.
- **RPC batch complexity** → max delay and whole-transport drop are explicit; notifications without responses do not add delay or block; document and test mixed batches.
- **Duration rounding** → nearest-ms rounding for duration strings while fractional JSON numbers stay rejected could surprise; document clearly and cover with unit tests.
- **Active change spec drift** → `dynamic-async-reply-examples` is complete in code but unsynced in `openspec/specs`; archive/sync it first to avoid delta conflicts, especially around management validation and async reply requirements.
- **History D8 timing** → async records are still created before the transport write; dropped/`delay` metadata is recorded from selection-time outcome; no post-write mutation.

## Migration Plan

- Deploy additive schema/extension changes and the behavioral global-delay changes together; existing requests without `delay`/`drop` keep their response semantics apart from the intended global-default/scope corrections.
- Existing clients sending integer `delay` continue to work; clients sending duration strings and `drop` pick up new behavior. Update docs/CHANGELOG and SDK contract references.
- Rollback: revert the change; no persistent state or wire-format migration. Dynamic examples and pending timers are in-memory. Tests that rely on the old 100 ms default or broad delay windows should be updated to tight ranges as part of the change.

## Open Questions

None affecting specs or task breakdown.
