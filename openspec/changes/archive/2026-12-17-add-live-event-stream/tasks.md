# Tasks

## 1. Stream core: envelopes, sequence, validation, subscription, and backpressure

- [x] 1.1 Refactor management stream publication into a single event hub that assigns global `seq`/`ts`, evaluates filters, and enqueues under one critical section; add unit tests proving concurrent publishers deliver in `seq` order and that sequence advances without subscribers (verify with `go test ./internal/server`).
- [x] 1.2 Add additive envelope fields (`seq` on domain envelopes; `request`, `response`, `example`, extended `consumer` payload structs) and the `subscribed` control frame while preserving existing wire shape; add JSON-shape unit tests and update `api/asyncapi.yaml`/`api/openapi.yaml` plus `control_api_spec_sync_test.go` expectations (verify with `go test ./internal/server`).
- [x] 1.3 Move management-stream filter parsing before socket upgrade: retain HTTP 405 for non-upgrade requests, reject invalid filter values with HTTP 400, and send `subscribed` as the first frame after registration; add unit tests for ack ordering, invalid filters, and no-replay behavior (verify with `go test ./internal/server`).
- [x] 1.4 Replace synchronous subscriber writes with bounded per-subscriber queues and writer goroutines; on overflow close the subscriber with WebSocket code 1013 without blocking publishers or other subscribers; add tests using a small queue capacity and a blocked writer (verify with `go test ./internal/server`).
- [x] 1.5 Update management-stream docs/architecture notes for the live-only contract, ack frame, global `seq`, and overflow close behavior; verify documented behavior matches `api/openapi.yaml` and `api/asyncapi.yaml` descriptions (review + `go test ./internal/server -run TestControlAPISpecSync`).

## 2. History sequence integration

- [x] 2.1 Make `history.RingBuffer.Add` preserve non-zero preassigned `RequestRecord.Seq` while retaining auto-assignment for zero and avoiding fallback collisions; add ring-buffer unit tests for preserved, zero, sparse, and post-clear sequences (verify with `go test ./internal/history`).
- [x] 2.2 Update HTTP/RPC and async exchange recording paths to allocate/retain the accepted `requestId` and `acceptedSeq`, storing the history record with that sequence; add tests proving history `seq` equals accepted event `seq` and stays sparse (verify with `go test ./internal/server`).
- [x] 2.3 Allocate outbound push history record sequences from the same global hub counter and verify history records remain unique and ordered alongside inbound records; add unit tests for outbound recording (verify with `go test ./internal/server`).
- [x] 2.4 Update request-history tests and docs/spec descriptions for sparse, acceptance-ordered `seq` and unchanged `from_seq` cursor semantics; verify with `go test ./internal/server ./test/server-core` and relevant history integration tests.

## 3. Plural stream filters and request-context matching

- [x] 3.1 Implement parsing for plural multi-value filters (`types`, `methods`, `paths`, `path_globs`, `path_prefixes`, `protocols`, `response_codes`, `body.*`, `query.*`) supporting comma-separated and repeated keys; add table-driven parser tests for OR/AND semantics and validation errors (verify with `go test ./internal/server`).
- [x] 3.2 Implement canonical event-name matching for `types` (`type.action`/`type` with glob support) while preserving existing `events`/`channels` filter behavior; add unit tests covering new and legacy filters together (verify with `go test ./internal/server`).
- [x] 3.3 Wire exchange request-filter context into envelope matching so request filters gate `response.sent` and request-correlated `example.picked` without duplicated fields, and `response_codes` gates only responses; add unit tests for every filter-field applicability rule (verify with `go test ./internal/server`).
- [x] 3.4 Document plural filter parameters, syntax, and applicability semantics in `api/openapi.yaml` and stream docs; verify docs match parser tests and OpenAPI validation via `go test ./internal/server -run TestControlAPISpecSync`.

## 4. Request and response lifecycle events across protocols

- [x] 4.1 Add shared exchange-context plumbing to allocate `requestId`/`acceptedSeq` and publish `request.accepted` before handling for HTTP mock routes and RPC; add unit tests that accepted precedes delayed response and excludes `/_mock/*` management traffic (verify with `go test ./internal/server`).
- [x] 4.2 Publish `response.sent` from completed transport responses with response-only fields after history commit/send boundaries, and suppress it for drops/cancellations/disconnects without a written response; add tests for normal, delayed, dropped, and cancelled HTTP exchanges (verify with `go test ./internal/server`).
- [x] 4.3 Add accepted/response hooks to AsyncAPI HTTP, raw WS frame, and SignalR invocation/reply paths, including actual delayed/reply/ack/error write completion and connection IDs; add unit/integration tests for each protocol path (verify with `go test ./internal/server`).
- [x] 4.4 Ensure outbound push events receive the same global sequence and document that inbound lifecycle events exclude outbound server pushes; add tests covering push sequence and absence of `request.accepted` for outbound deliveries (verify with `go test ./internal/server`).
- [x] 4.5 Update `api/asyncapi.yaml` request/response schemas, `docs/architecture.md`, and control-spec sync tests for the new envelope types; verify with `go test ./internal/server -run TestControlAPISpecSync`.

## 5. Example selection events

- [x] 5.1 Add an example-selection hook to OpenAPI static/dynamic selection and AsyncAPI static/dynamic selection that emits `example.picked` for every selected example with public `exampleId`, route/channel, protocol, `once`, `consumed`, and correlation context (verify with `go test ./internal/server`).
- [x] 5.2 Ensure one-shot selection publishes only after the registry lock is released and only for the winner of atomic consumption; add concurrent-selection tests proving one `consumed:true` event and correct loser fallthrough (verify with `go test ./internal/server -race`).
- [x] 5.3 Add `example.picked` schema/docs to `api/asyncapi.yaml` and control-spec sync tests, including non-once and no-request-context cases; verify with `go test ./internal/server -run TestControlAPISpecSync`.

## 6. Full consumer lifecycle metadata

- [x] 6.1 Extend consumer lifecycle hook payloads and ws/SignalR adapters to carry full captured `ConsumerInfo` plus close code/reason, capturing metadata before unregister and reporting the actual protocol on disconnect; add unit tests for raw ws and SignalR connect/disconnect (verify with `go test ./internal/server`).
- [x] 6.2 Enrich `consumer.connected`/`consumer.disconnected` envelopes and document that reconnect is observed as a disconnect/connect pair with no synthesized event; add tests for full metadata and lifecycle pairs (verify with `go test ./internal/server`).
- [x] 6.3 Update consumer envelope schemas in `api/asyncapi.yaml`, `api/openapi.yaml`, and control-spec sync tests; verify with `go test ./internal/server -run TestControlAPISpecSync`.

## 7. End-to-end integration and quality gates

- [x] 7.1 Add integration tests in `test/` covering `subscribed` → `request.accepted`/`response.sent`/`example.picked`, plural filters, one-shot selection, full consumer lifecycle, global sequence ordering, and no-replay behavior (verify with `go test ./test/...` and headers using `make test-headers`).
- [x] 7.2 Add integration coverage that `GET /_mock/requests` stays available and aligned with accepted `seq` even when no subscriber exists or a slow subscriber overflows (verify with `go test ./test/...` and relevant server integration tests).
- [x] 7.3 Run the full project quality gates: `make test-headers`, `make spec-coverage`, `make test-scripts`, `make generate`/`make check-generated` if interfaces changed, `make test-race`, and `go test ./...`; resolve all failures before implementation is considered complete.

## Workflow follow-up

- Archive the change after implementation and review requirements are satisfied.
- Re-run `openspec validate add-live-event-stream --strict` and project checks after any spec/header adjustments.
