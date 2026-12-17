# Proposal

## Why

Consumer tests need to exercise snapshot + incremental diff streams with sequence numbers (Binance-like `lastUpdateId`, `U`/`u` ranges, gaps) on OASMock. Rather than adding a server-side order book, WebSocket field mapping, or an atomic emit engine, the mock only needs two generic capabilities: a management state write that can apply several state operations in one request, and a pure arithmetic runtime-expression modifier for deriving mapped fields such as `U = u - 1`. The test SDK/helper remains responsible for the book model, ordering, and emission.

## What Changes

- **BREAKING:** Replace the management state write request body at `POST /_mock/state/{namespace}` from a single `{"key": ..., "value": ...}` operation with `{"values": { "<path>": <operation>, ... }}`. Each entry is applied independently (not a transaction).
- Support both plain JSON values and the existing `x-mock-set-state` operator objects in `values`: `value`, `increment`, `append`, `merge`, and plain `null` delete, with the existing operator precedence (`append` < `merge` < `increment` < `value`) and target-conflict behavior.
- Evaluate runtime expressions in state write keys and values using the same semantics as `x-mock-set-state`: dynamic key resolution (`{$state.*}`, `{$env.*}`) with single-segment escaping, and recursive value templating (whole-expression native results, lenient embedded rendering). Templates resolve against a pre-apply snapshot of the target namespace's state plus environment variables.
- Validate the request and all evaluated operations before applying any mutation: missing/empty `values`, blank keys, template/key-resolution failures, malformed operator payloads, and non-JSON-serializable results are rejected with HTTP 400; the 1 MiB limit applies per request (HTTP 413). Target-type conflicts (e.g. appending to a non-array) keep existing operator skip-with-warning semantics and partial application is documented.
- Make the empty namespace addressable at both `POST /_mock/state` and `POST /_mock/state/`; `GET`/`DELETE /_mock/state` keep collection semantics (list all / clear all).
- Add the runtime-expression modifier `add:<number>` (`|add:-1`, `|add:1`, `|add:2.5`): coerce a numeric or numeric-string base and a signed/decimal/exponent numeric literal argument (whitespace tolerated, non-finite rejected) to `float64` and return `base + argument` as a JSON number. Missing or non-numeric base and invalid arguments are expression evaluation errors; existing context error policies (HTTP 400 for pushed/fired payloads, fail-closed conditions, lenient embedded rendering) stay unchanged.
- Update control API schema, extension documentation, and tests for the new contract.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `management-api`: multi-key `values` state write contract, template evaluation in keys/values, pre-apply validation and non-atomic partial application, per-request 1 MiB limit, empty-namespace route alias, and legacy body rejection.
- `extensions`: new `add:<number>` runtime-expression modifier with numeric coercion, argument validation, error behavior, and float64 precision limitation.

## Impact

- Code: `internal/server/server_state_api.go`, `internal/server/server_routes.go`, `internal/server/engine_state.go` (shared operator primitives), `internal/server/engine_expr.go` (shared key resolution), `internal/runtime/expression.go` (modifier dispatch), plus tests.
- API/docs: `api/openapi.yaml` (`StateWriteRequest` → `values` map, `POST /state`, descriptions/errors), `docs/extensions.md` (Custom Modifiers table and state write docs), `docs/architecture.md` state exposure section.
- Tests: unit tests for state API, shared operators, runtime expressions; integration tests for management state writes and templates; OpenAPI route-sync guard.
- Breaking: existing `{key, value}` state write fixtures/tests/docs must migrate to `{"values": {...}}`; legacy body is not accepted.
- Out of scope: `x-mock-book`, server-side order book algorithms or book HTTP API, `nextSeq`/mutating template functions, atomic multi-key state transactions, atomic state-mutate + render + send, persistence across restarts, sequence metadata in history/management envelopes, changes to push/event transport contracts, and any change to existing `x-mock-set-state` semantics.
