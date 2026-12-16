# Tasks

## 1. Delay and drop parsing, presence, and validation

- [x] 1.1 Add shared duration/delay parsing in `internal/extensions` accepting integer ms or Go duration strings rounded to nearest whole ms, preserving the 0..86,400,000 ms bound and rejecting negative/unparseable values and fractional JSON numbers; verify with unit tests covering valid strings, rounding, bounds, and invalid inputs (`RS.EXT.47`–`RS.EXT.49`).
- [x] 1.2 Add delay presence (`present`/`HasDelay`) to extension extraction and trigger/subscription models so explicit `0` is distinguishable from absent; verify with table-driven unit tests for declared `0`, absent, and positive values.
- [x] 1.3 Add `DropMode` parsing (`reset`/`close`, absent, unknown error) and validate `x-mock-drop` on OpenAPI and AsyncAPI examples, rejecting drop on emission/periodic examples; verify unit tests cover valid, unknown, and emission rejection (`RS.EXT.51`–`RS.EXT.53`).
- [x] 1.4 Wire load-time validation of OpenAPI example `x-mock-delay`/`x-mock-drop` and AsyncAPI classification through the shared parser; verify schema load/startup tests fail with clear errors for invalid spec values.
- [x] 1.5 Update `docs/extensions.md` with delay duration formats/rounding, presence/override semantics, and `x-mock-drop` behavior; verify documented examples match implemented parsing tests.

## 2. Unified effective delay and global default

- [x] 2.1 Add one effective-delay helper (`local when present else global`) and propagate global `Config.Delay` into engine/openapi/async reply/event-delivery boundary computations without adding transport knowledge to the engine; verify unit tests for absent local, present local positive, explicit zero, and both directions of override (`RS.MSC.66`).
- [x] 2.2 Change the CLI default delay in `cmd/oasmock/mock.go` from 100 ms to 0 ms and tighten existing default/custom delay tests to narrow timing windows; verify `go test ./cmd/oasmock/...` and affected integration tests pass with the tighter ranges (`RS.MSC.35`, `RS.MSC.36`).
- [x] 2.3 Remove the global sleep middleware from `server_routes.go` and ensure management sync/async routes never apply global delay while explicit management timing fields keep their behavior; verify integration/unit tests assert immediate management responses with non-zero global delay (`RS.MSC.65`, `RS.MAPI.91`, `RS.AMG.33`, `RS.AMG.34`).
- [x] 2.4 Apply effective delay to OpenAPI sync responses (static and dynamic examples, including explicit `delay: 0`) and to RPC single/batch responses with batch maximum across response-producing calls; verify HTTP/RPC integration tests cover delay application, zero override, and batch max (`RS.EXT.50`, `RS.MSC.64`, `RS.JRP.37`, `RS.JRP.38`).
- [x] 2.5 Apply effective delay to event-driven, connect/receive built-in, periodic, and Server-push/WS/SignalR deliveries using the subscription/example presence and global base; verify unit/integration tests cover global default, local override, explicit zero, and shutdown cancellation (`RS.EVT.27`–`RS.EVT.29`, `RS.ASP.24`, `RS.ASP.25`, `RS.SHR.36`).

## 3. HTTP drop executor, shutdown, and history

- [x] 3.1 Implement a shared HTTP fault executor that waits effective delay with request/server lifecycle cancellation and performs `reset` (hijack, TLS unwrap, `SetLinger(0)` best-effort, close) or `close` (hijack, close) without writing headers/status/body; verify HTTP/1.1 integration tests observe reset/abrupt close vs clean EOF and no response (`RS.MSC.67`, `RS.MSC.68`, `RS.ASP.26`).
- [x] 3.2 Add the server lifecycle context cancelled in `Shutdown` for HTTP delay/drop waits and guarantee pending delays/drops cancel without leaks; verify shutdown/cancellation tests and repeated-request resource tests (`RS.MSC.69`, `RS.MSC.70`).
- [x] 3.3 Make `responseRecorder` track whether a response was actually written instead of defaulting to status 200, and record dropped exchanges as `responseCode: 0`; verify history unit/integration tests (`RS.MAPI.90`).
- [x] 3.4 Add the effective `delay` field to history records/API output for delays > 0 without adding `durationMs`, `responseWritten`, or `drop` fields; verify history API tests assert delay presence and unchanged field set (`RS.MAPI.89`).
- [x] 3.5 Ensure async/inbound history recording (which occurs before delayed/drop write) carries selection-time drop/delay metadata so dropped async exchanges record `responseCode: 0` and delay value; verify history tests for delayed and dropped async exchanges.

## 4. WS and SignalR delay/drop execution

- [x] 4.1 Extend `replyScheduler` to schedule transport-neutral actions with due times while preserving FIFO ordering, bounds, and cancellation; verify scheduler unit tests for delayed actions, ordering with writes, overflow, and close (`RS.ASP.28`).
- [x] 4.2 Add `wsWriter` drop operations: abrupt reset without close frame (underlying TCP linger0 where available) and graceful close (send close frame code 1000 then close); verify raw WS integration tests distinguish reset vs close frame and assert no payload/ack is written (`RS.ASP.27`, `RS.SHR.35`).
- [x] 4.3 Integrate `drop` into the AsyncAPI HTTP adapter and raw WS adapter reply flow, submitting drop actions with effective delay through the ordered scheduler; verify tests for delayed drop ordering, other connections unaffected, once consumption, and disconnect/shutdown cancellation (`RS.ASP.28`).
- [x] 4.4 Integrate `drop` into SignalR `Invocation` completions and initial `StreamInvocation` snapshots without breaking snapshot/stream-registration atomicity; verify SignalR tests for reset/close, delayed drop ordering, and stream not exposed before snapshot (`RS.SHR.35`, `RS.SHR.36`, `RS.SHR.37`).

## 5. Management API, RPC, and generated contract

- [x] 5.1 Update `api/openapi.yaml`: top-level `delay` as integer or duration string allowed on sync and async targets; add top-level `drop` enum `reset|close`; remove delay from sync not-fence while keeping `interval` async-only and `response.code` required; regenerate `add_example_request_schema_gen.go` and verify schema-sync/control-api tests pass.
- [x] 5.2 Update `addExampleRequest` decoding/validation to use the shared delay parser and drop validation, accept delay on sync targets, persist delay presence (including explicit `0`) and drop, and reject invalid/emission-drop cases with clear HTTP 400 messages; verify management API validation tests cover all new codes (`RS.MAPI.86`–`RS.MAPI.88`, `RS.MAPI.82`).
- [x] 5.3 Integrate RPC drop and effective delay (single and batch max; any response-producing drop drops whole HTTP transport; notifications unchanged) and verify RPC tests (`RS.JRP.37`–`RS.JRP.39`).
- [x] 5.4 Update API/extension/architecture/CHANGELOG documentation for delay duration strings, global default/scope, drop modes, history delay/responseCode semantics, and behavioral changes; verify docs mention no hang/request-stream changes.

## 6. Integration verification

- [x] 6.1 Add end-to-end integration tests covering: parallel request with per-example delay vs immediate request; `once` + delay fallback; global delay overridden to zero by local; management endpoints unaffected; HTTP and WS reset/close; SignalR drop; history delay/responseCode; verify tests pass under `go test ./...` (including integration tests with `testing.Short()` disabled) and race detector where applicable.
- [x] 6.2 Run project lint/typecheck/test commands from the Makefile and confirm no regressions and scenario coverage remains 100%; record commands/results for the change.

## Workflow follow-up

- Archive/sync the completed `dynamic-async-reply-examples` change before or together with this change so the baseline `openspec/specs` include reply-delay requirements and delta specs apply cleanly.
- Archive this change after implementation and verification are complete.
