# Tasks

## 1. Shared state-path helpers

- [x] 1.1 Add a small internal path package (e.g. `internal/statepath`) with `Split`, `Get`, `Set`, `Delete` implementing unescaped-dot paths and `\.` literals. Unit-test maps, nested creation, escaped dots, non-map intermediates, and empty paths.
- [x] 1.2 Refactor `internal/runtime/expression.go` (`splitEscapedPath`, `getNested`) and `internal/state/state.go` onto the shared helpers so read and write agree; keep existing runtime expression tests green.

## 2. Path-aware state store

- [x] 2.1 Make `Manager.Set`/`Delete`/`Increment` path-aware (create intermediate maps on `Set`; delete nested leaves on `Delete`). Preserve namespace isolation and the existing empty-namespace cleanup.
- [x] 2.2 Add `Manager.Mutate(namespace, path, fn)` under the write lock and `Manager.ClearAll()`. Ensure `fn` errors leave state unchanged; add concurrency tests (`-race`) proving no lost updates.
- [x] 2.3 Extend `internal/server/interfaces.go` `StateStore` and `internal/server/wrappers.go` with `Mutate`/`ClearAll` and the path-aware surface; regenerate mocks (`mock/server/interfaces_mock.go`, `interfaces_mock_test.go`) via `go generate ./...`.
- [x] 2.4 Unit tests for `internal/state` covering nested set/get/delete/increment, `Mutate` append/merge, type conflicts, `ClearAll`, and deep-copy isolation (`RS.MSC.61`, `RS.MSC.63`; `RS.MSC.62` is covered in `internal/runtime`).

## 3. Nested dynamic keys

- [x] 3.1 Implement nested `{$…}` pre-resolution in `runtime.evaluator.Evaluate` with a depth guard, single-segment escaping of substituted values, `nil` → missing (unresolved), and object/array → error (`RS.MSC.61`, `RS.MSC.62`).
- [x] 3.2 Unit tests in `internal/runtime/expression_test.go`: nested state/request/query paths, id containing a dot, missing nested → `nil`, depth limit, malformed syntax, nested inside a modifier argument.

## 4. Operators

- [x] 4.1 In `internal/server/engine_state.go`, add `append` (array only; create when absent; non-array → operator error) and `merge` (shallow; create when absent; non-object → operator error) using `Mutate` (`RS.EXT.38`–`RS.EXT.40`, `RS.EXT.44`).
- [x] 4.2 Implement the fixed precedence `append < merge < increment < value` with "last present wins" and a warning when several operators are present; keep `increment` behavior (`RS.EXT.41`).
- [x] 4.3 Ensure `ApplySetState` resolves keys as paths and resolves runtime expressions in keys and operator arguments before mutation; keep `null` = delete (`RS.EXT.42`, `RS.EXT.43`).
- [x] 4.4 Unit tests in `internal/server` for each operator, precedence, type-conflict skip, path keys, dynamic keys, and old static behavior (`RS.EXT.38`–`RS.EXT.46`; old static behavior covered via `RS.MSC.20`–`RS.MSC.25`).

## 5. Management API

- [x] 5.1 Add `internal/server/server_state_api.go` with handlers: `GET /_mock/state`, `GET /_mock/state/*`, `POST /_mock/state/*` (`{key,value}`), `DELETE /_mock/state/*`, `DELETE /_mock/state`. Namespace is the raw prefix; empty remainder = empty prefix (`RS.MAPI.56`–`RS.MAPI.60`).
- [x] 5.2 Enforce the 1 MiB body/value limit (`http.MaxBytesReader`) and return 413 without mutating state; validate JSON/`key` and return 400 (`RS.MAPI.61`, `RS.MAPI.62`).
- [x] 5.3 Register the routes in `internal/server/server_routes.go` under `EnableControlAPI`.
- [x] 5.4 Document the paths and schemas in `api/openapi.yaml`; update `internal/server/control_api_spec_sync_test.go` to normalize the catch-all namespace route; run `make validate-spec` and the sync test.
- [x] 5.5 Unit tests for handlers (status codes, empty namespace, nested keys, 413, invalid body).

## 6. Docs and specs

- [x] 6.1 Update `docs/extensions.md` (`x-mock-set-state` operators, dot-path/`\.`, dynamic-key example) and `docs/architecture.md` (state store surface).
- [x] 6.2 Confirm the delta specs for `extensions`, `mock-server-core`, and `management-api` match the implementation and scenario codes.

## 7. Integration and validation

- [x] 7.1 Add `test/_shared/resources/test-state.yaml` with PUT and GET on `/orders/{accountId}`: PUT writes `orders.{$request.path.accountId}` and GET reads `{$state.orders.{$request.path.accountId}}`.
- [x] 7.2 Integration test: PUT → GET returns the array; management `POST/GET/DELETE` state (replaces the SDK `setState('orders.account-1', …)` acceptance); oversize write → 413 (`RS.MSC.61`, `RS.MSC.62`, `RS.MAPI.56`–`RS.MAPI.62`).
- [x] 7.3 Run `make test-unit`, `make test-integration`, `make lint`, `make validate-spec`, `make check-generated`, `make test-headers`, `make spec-coverage`.
- [x] 7.4 Run `gitnexus detect-changes` before committing and review affected flows.

## 8. Verification follow-ups

- [x] 8.1 Symmetric write-side segment escaping: `statepath.Segment` shared by reads and state keys; `resolveStateKey` escapes every substituted value (whole expression included) (`RS.EXT.45`).
- [x] 8.2 Fix `design.md` D4 escaping wording (escape `.` only; round-trips).
- [x] 8.3 Codify `value`-operator precedence scenario and tests (`RS.EXT.46`).
- [x] 8.4 Clarify `RS.MAPI.56` list-all semantics (no `""` key on an empty store) and update tests.

## Workflow follow-up

- [x] Archive the change after review and a green full test run.
