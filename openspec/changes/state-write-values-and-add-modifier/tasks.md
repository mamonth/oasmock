# Tasks

## 1. Pre-edit analysis and shared operator primitives

- [x] 1.1 Run GitNexus impact analysis for `applyModifier`, `ApplySetState`/operator helpers, and the state API handler (refresh the stale index if needed) and record upstream callers/risk before editing
- [x] 1.2 Extract shared operator primitives from `internal/server/engine_state.go` (operator order `append < merge < increment < value`, raw-map selection, payload shape/coercion checks, per-key apply helpers) without changing `x-mock-set-state` behavior, warning text, or the `StateStore` interface; verify `go test ./internal/server -run 'TestHandle|TestApplySetState'` and `go test ./internal/state` pass
- [x] 1.3 Extract the dynamic key resolver used by `x-mock-set-state` into a reusable helper for the management handler while preserving nested-expression interpolation and single-segment escaping; verify existing dynamic-key/escaped-dot tests pass (`go test ./internal/server -run 'TestApplySetState|TestStateAPI'`)

## 2. Runtime expression `add:<number>` modifier

- [x] 2.1 Implement `add:<number>` in `internal/runtime/expression.go` with numeric/numeric-string base coercion, trimmed finite numeric-literal argument parsing (sign, decimals, exponent), and evaluation errors for missing/non-numeric base or invalid/non-finite argument; add table-driven tests in `internal/runtime/expression_test.go` covering RS.EXT.63–RS.EXT.68 and verify `go test ./internal/runtime` passes
- [x] 2.2 Verify `add` error propagation preserves existing context policies — HTTP 400 for management pushed/fired payloads, fail-closed condition matching, lenient embedded rendering — with targeted tests covering RS.EXT.69–RS.EXT.71 and verify the relevant server test packages pass
- [x] 2.3 Document `add` in the `docs/extensions.md` Custom Modifiers table (coercion, grammar, errors, float64 precision) and verify the documented examples match the implemented behavior

## 3. Management state write contract (`values` map)

- [x] 3.1 Replace `stateWriteRequest` in `internal/server/server_state_api.go` with `values` and implement the two-pass evaluate/validate/apply pipeline using the shared operator primitives and a pre-apply `state` (target namespace) + `env` evaluator snapshot: templates in keys and values, plain `null` delete vs `{"value": null}`, operator precedence, malformed/missing/empty/blank/template/key/operator-shape rejection with HTTP 400 and zero mutations, per-key application with target-conflict skip+warn, and per-request 1 MiB raw body limit (413); update/add unit tests in `internal/server/server_state_api_test.go` covering RS.MAPI.58, RS.MAPI.61, RS.MAPI.62, RS.MAPI.93–RS.MAPI.105 and verify `go test ./internal/server -run TestStateAPI` passes
- [x] 3.2 Register exact `POST /_mock/state` to the state write handler alongside the wildcard route while keeping `GET`/`DELETE /_mock/state` collection-wide; verify route tests and the exact/trailing-slash empty-namespace behavior (RS.MAPI.93) pass
- [x] 3.3 Update `api/openapi.yaml`: replace `StateWriteRequest` with the required `values` map schema (plain/operator entries), add `post` under `/state`, and update `/state`/`/state/{namespace}` descriptions, examples, 1 MiB per-request wording, and 400/413 responses; verify `go test ./internal/server -run TestControlAPISpecSync` passes
- [x] 3.4 Update `docs/extensions.md` state management notes and `docs/architecture.md` state exposure section with the `values` body, templating, operators, non-atomicity, route alias, and per-request limit; verify documentation matches the implemented contract

## 4. Integration migration and end-to-end behavior

- [x] 4.1 Migrate `test/management-api/management_api_test.go` state write fixtures from `{key, value}` to `{"values": {...}}` and extend integration coverage for multi-key writes, templated keys/values, operators, legacy rejection, and partial application; verify the integration state test passes (non-short mode)
- [x] 4.2 Add an integration scenario exercising the consumer pattern — one book state key updated through `values` and diff fields derived via `add:-1`/`add:0` in an event-driven example — and verify snapshot/diff rendering observes the updated state

## 5. Final verification

- [x] 5.1 Run `go test ./...` and the project linter; verify all unit and integration tests pass with no regressions
- [x] 5.2 Run `make test-headers`, `make spec-coverage`, and `make test-scripts`; verify 100% active scenario coverage (including all new RS.MAPI.93–RS.MAPI.105 and RS.EXT.63–RS.EXT.71 headers) and script tests pass
- [x] 5.3 Run GitNexus detect-changes on the completed diff and review affected processes; verify changes match the intended state write and expression-modifier blast radius

## Workflow follow-up

- Archive the change after review requirements are satisfied and verify the archived baseline specs.
