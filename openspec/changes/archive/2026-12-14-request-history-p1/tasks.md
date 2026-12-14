# Tasks

## 1. History model and sequencing

- [x] 1.1 Add `Seq uint64`, `Protocol`, `Direction`, `ResolvedPath` to `RequestRecord`; make `RingBuffer.Add` assign the next `Seq` under the write lock, return it, and keep the counter monotonic across `Clear`; verify with a unit test that sequences are unique, increasing, independent of `Timestamp`, and correct after overwrite (`go test ./internal/history/...`).
- [x] 1.2 Change `HistoryStore.Add` to return `uint64`, update `historyRingBufferStore` and the generated HistoryStore mock, then verify `make generate && go build ./...` succeeds.
- [x] 1.3 Add `internal/history` tests covering monotonicity, uniqueness at the same millisecond, wrap-around overwrite, and `Clear` not reusing sequences.
- [x] 1.4 Record the breaking behavior (default `order=desc`, management traffic excluded) in `CHANGELOG.md` and verify the entry names both changes.

## 2. Recording ownership and async metadata

- [x] 2.1 Remove the global `requestHistoryMiddleware` from `setupRouter`; apply it per-route to sync OpenAPI mock routes and RPC gateway routes only, leaving management routes and async adapters unwrapped.
- [x] 2.2 Add `protocol` to the async recording path; record `direction="in"` and a concrete `resolvedPath` (HTTP request path; WS/SignalR route pattern with `PathParams` substituted), leaving `path` unchanged; verify a unit test asserts metadata for HTTP and WS.
- [x] 2.3 Add a narrow `ExchangeRecorder` hook to the SignalR hub for inbound invocations/stream items and record `protocol="signalr"`.
- [x] 2.4 Record outbound deliveries in `messageDelivery` (`WSBroadcast`, `SignalRPush`, `PushTo`) with `direction="out"` and the candidate protocol; verify a unit test observes out records.
- [x] 2.5 Add unit tests for management exclusion, single AsyncAPI HTTP record (no middleware duplicate), SignalR recording, and outbound records (`go test ./internal/server -run 'History|Record|Manage'`).
- [x] 2.6 Update `README.md` request-history description (ordering, filters, protocols) and verify the documented parameters match `api/openapi.yaml`.

## 3. Filter pipeline

- [x] 3.1 Implement a `url.Values` parser that builds declarative `recordPredicate`s (AND) and returns HTTP 400 for malformed numerics, unknown `order`, or unknown `protocol`.
- [x] 3.2 Add `path_glob` (glob only, reuse `globMatch`) and `path_prefix`, matching `resolvedPath` when present and `path` otherwise; verify unit tests for multi-segment globs and prefixes.
- [x] 3.3 Add `method` (including `async`), `protocol`, `response_code`, `body.<dotted>` (JSON nested; form-urlencoded literal key), `query.<field>`, and inclusive `time_from`/`time_till` predicates; verify one unit test per filter, including a form body case.
- [x] 3.4 Add a parser test table proving each malformed parameter yields HTTP 400 and a valid request is unaffected.
- [x] 3.5 Add the new parameters to `api/openapi.yaml` `/requests` and verify `go test ./internal/server -run 'ControlAPISpecSync|RequestHistory'` passes.

## 4. Ordering, paging, and response shape

- [x] 4.1 Implement `order=asc|desc` (default `desc`), sort by `Seq`, apply direction-aware exclusive `from_seq` (`asc: seq > from_seq`, `desc: seq < from_seq`), then `offset`/`limit` (default/max 1000).
- [x] 4.2 Add `seq`, `protocol`, `direction`, `resolvedPath` (omitempty), and `responseCode` to `RequestHistoryItem` output.
- [x] 4.3 Add unit tests for descending default, explicit ascending, `from_seq` paging without loss/duplication across a shared millisecond, and truncated-page continuation using the last `seq`.
- [x] 4.4 Add the new item fields to `api/openapi.yaml` `RequestHistoryItem` and verify spec validation passes.

## 5. Integration verification

- [x] 5.1 Add `test/server-core` integration tests for: glob selection of PUT/DELETE `.../accounts/*/orders` with `order=asc&from_seq` at a millisecond boundary; `body.newClientOrderId=abc` on a form request; `order=desc&limit=10` returning the ten newest; `protocol=ws`; and management calls absent from history.
- [x] 5.2 Run `make test-unit`, `make test-integration`, `make lint`, and `make test-headers`; verify all pass.
- [x] 5.3 Run `make spec-coverage` and verify every new `RS.MAPI.*`/`RS.ATM.*` scenario has a corresponding test.

## 6. Verification follow-ups

- [x] 6.1 Omit `resolvedPath` from history items when it equals the recorded `path` (serializer guard in `recordToAPIItem`); update unit and `test/server-core` assertions.
- [x] 6.2 Assert the `limit` cap directly at the parser boundary (`maxRequestsPage`) for absent, `0`, `1001`, and `1500`.
- [x] 6.3 Make `TestHandleGetRequests` deterministic: assign increasing `Seq`, clone fixtures per parallel subtest, and assert default-`desc` ordering.
- [x] 6.4 Cache decoded body/form/query per record via `recordView` so multiple `body.*`/`query.*` predicates parse each record once (design D4).
- [x] 6.5 Add an in-package HTTP-boundary test that seeds same-millisecond records and pages with `from_seq`.
- [x] 6.6 Guard the `/requests` query parameters, enums/bounds, and `RequestHistoryItem` properties in the OpenAPI spec-sync test.
- [x] 6.7 Validation evidence: `make test-unit`, `make test-integration`, `make lint`, `make test-headers`, and `make spec-coverage` all pass.

## Workflow follow-up

- Archive the change after review requirements are satisfied.
- Verify the archived specs and that the scenario codes are preserved.
