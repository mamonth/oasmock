# Design

## Context

See `proposal.md` — Why. Current state that shapes the approach:

- `internal/state.Manager` is thread-safe with `Set`, `Increment`, `Delete`, atomic per-key `Mutate`, and deep-copied namespace reads (`GetNamespace`), all under one manager lock. No multi-key transaction exists or is added.
- `internal/statepath` already shares dot-path split/get/set/delete and `\.` escaping between writes and expression reads. `statepath.Segment` turns a resolved expression value into one escaped path segment (nil/object/array cannot be a segment).
- `x-mock-set-state` operator semantics live on `exampleEngine` in `internal/server/engine_state.go`: fixed precedence `append < merge < increment < value`, raw-map operator selection, operator payload evaluation, plain `null` delete, plain-map-without-operator storage, target-conflict skip-with-warning, per-key manager calls. Warning text is asserted by existing tests.
- `internal/server/server_state_api.go` currently decodes a single `{key, value}` body and calls `stateStore.Set` directly — no operators, no template evaluation.
- `internal/server/server_routes.go` registers `POST /_mock/state/*` for namespaces (trailing slash gives empty remainder); `GET`/`DELETE /_mock/state` are collection-wide (`/_mock/state` GET lists all namespaces, DELETE clears all). There is no exact `POST /_mock/state` route.
- `internal/runtime/expression.go` evaluates `|`-delimited modifiers in `applyModifier` (with-argument modifiers via `strings.Cut(modifier, ":")`). Missing values flow through `missingValue`: `default:` wins, any other modifier is called with `nil`. Existing error policies: pushed/fired payload evaluation errors return HTTP 400, condition matching fails closed, embedded rendering leaves failed tokens verbatim.
- `api/openapi.yaml` documents `/state` (GET/DELETE) and `/state/{namespace}` (GET/POST/DELETE) with `StateWriteRequest` requiring `key`; `control_api_spec_sync_test.go` requires every registered management route to appear in the spec.

## Goals / Non-Goals

**Goals:**

- One shared operator definition for `x-mock-set-state` and the management `values` write, with no change to existing `x-mock-set-state` behavior.
- A deterministic two-pass management write: evaluate and validate every entry against a pre-apply snapshot, then apply entries independently under existing per-key locks.
- Exact `add:<number>` modifier semantics compatible with existing error-propagation policies and template rendering.
- Minimal, well-documented breaking contract change (`values` body) plus an additive route alias and modifier.

**Non-Goals:**

- Transactional or atomic multi-key application; atomic state-mutate + render + send.
- Server-side order book model, book algorithms/API, `nextSeq`, mutating template functions, or changes to push/event transport contracts.
- Changing `x-mock-set-state` operator semantics (including existing increment coercion/target behavior) or introducing bigint/int64 precision support.
- New management endpoints or persistence across restarts.

## Decisions

### D1. Shared operator primitives, separate orchestration

Extract reusable primitives from `engine_state.go` — operator names/order, `selectOperator`, payload shape/coercion checks (`append` array, `merge` object, `increment` numeric coercion), and per-key apply helpers against the existing `StateStore` interface — into shared server-side helpers (or a small internal package if that keeps coupling lower). Do **not** extract the orchestration loop: `x-mock-set-state` keeps its current "iterate, skip/log per key" behavior, while the management write uses the D2 two-pass flow.

- `StateStore` interface and generated mocks stay unchanged: the shared helpers call existing `Set/Increment/Mutate/Delete`.
- Keep the existing ambiguity warning text (`Multiple x-mock-set-state operators present...`) or parameterize the label while preserving current assertions for the example path.
- Extract the dynamic key resolver (`resolveStateKey`) so both paths share exact nested-expression/escaping rules instead of duplicating them.
- Reuse `evaluateValue` (via the server/evaluator) for templates; no second template evaluator.

Alternative rejected: duplicating operator logic in the handler — drifts from existing precedence/conflict semantics and violates cohesion.

### D2. Management write pipeline (evaluate → validate → apply)

Handler changes in `server_state_api.go`:

1. Decode `{"values": {<key>: <operation>, ...}}` into `map[string]any`; reject missing/null/empty `values` and blank keys with 400. Unknown top-level fields are ignored as today, so a legacy `{key,value}` body fails with 400 due to missing `values`.
2. Build one evaluator over a pre-apply snapshot of the target namespace and environment: `newStateSource(namespace)` (`GetNamespace` deep copy) + `newEnvSource()`. No `request`, `connection`, `event`, or `message` sources.
3. Pass 1 — evaluate and validate every entry, mutating nothing:
   - Resolve the key through the shared dynamic key resolver. Failure (e.g. missing segment, nil/object/array segment, expression error) → 400.
   - Resolve the value:
     - raw `null` → delete marker;
     - raw map with a recognized operator key → select the operator on the raw map by fixed precedence (warning on multiple), then evaluate only the selected payload — matching `x-mock-set-state` exactly (a map with no recognized raw operator key is a plain object and goes through recursive value templating, including map-key templating);
     - plain value → `evaluateValue` (whole-expression yields native value; embedded failures stay verbatim).
   - Validate the resolved payload shape: `append` must be `[]any`, `merge` must be `map[string]any`, `increment` must coerce to a finite number (number or numeric string), `value` accepts any JSON value; raw null is the delete marker. Any failure → 400.
   - Validate JSON serializability of resolved values (`json.Marshal` check) → 400 if it fails.
4. Pass 2 — apply each entry independently using existing `Set/Increment/Mutate/Delete` (each takes its own manager lock): delete markers call `Delete`; operators apply through shared helpers; target-type conflicts (e.g. `append` onto a non-array) skip that key with a warning and continue. Return `{"success": true}`.

Because all templates resolve in pass 1 against one snapshot, results are independent of Go map iteration order and cannot observe same-request mutations. Key application order remains unspecified (documented); partial application is intentional.

Evaluation uses the same `evaluateValue` semantics as `x-mock-set-state`, including lenient embedded failures; the difference is error handling: management key/whole-expression/validation failures reject with 400 before mutation, whereas example execution skips/logs.

### D3. Routes and OpenAPI contract

- Register exact `POST /_mock/state` to the same handler as `POST /_mock/state/*` so both `/_mock/state` and `/_mock/state/` address the empty namespace for writes. `GET`/`DELETE /_mock/state` keep existing collection semantics.
- Add a `post` operation under `/state` in `api/openapi.yaml` using the updated `StateWriteRequest`; update `/state/{namespace}` descriptions (empty namespace reachable via `/_mock/state` or `/_mock/state/`).
- `StateWriteRequest` becomes an object with required `values` (map of path-aware string keys to plain JSON or operator objects) and documents 400/413 responses. The route-sync guard automatically enforces the new exact POST route documentation.

### D4. Limits and validation boundary

- Apply the 1 MiB limit to the raw request body per request using the existing `ContentLength` pre-check plus `http.MaxBytesReader` (413). Drop the per-value re-marshal size check; keep a post-evaluation `json.Marshal` check only for serializability/non-finite rejection.
- Operator payload shape validation runs after template evaluation (so `append: "{$state.arr}"` can resolve to an array before checking) and applies globally before pass 2.
- Pre-apply validation covers request shape, keys, template evaluation, and payload shape. Runtime target-type conflicts are not pre-validated against a mutable store and keep existing operator skip+warn semantics.

### D5. `add:<number>` modifier

- Add `case "add":` in `runtime.applyModifier`: trim the argument, parse with `strconv.ParseFloat`, reject empty/unparseable and non-finite (`math.IsNaN`/`IsInf`) values. Return `float64` sum.
- Coerce the base from number types (`float64`/`float32`/`int`/`int64`) or numeric string via `ParseFloat`; reject `nil` (including missing base routed through `missingValue`), `bool`, maps, slices, and non-numeric strings with an evaluation error.
- Numeric-literal grammar intentionally accepts optional sign, decimals, exponent notation, and surrounding whitespace (per spec RS.EXT.65). Non-finite literal strings such as `NaN`/`Inf` are rejected even though `ParseFloat` accepts them, preventing downstream JSON marshal failures.
- `internal/runtime` cannot import `internal/server`; keep a small runtime-local numeric coercion helper rather than coupling packages or changing existing server `coerceNumber` behavior.
- No parser changes: only one modifier per expression remains supported; no chaining or state mutation. Existing error policies are unaffected because they propagate/catch evaluator errors generically.

### D6. Documentation and migration

- Update `api/openapi.yaml`, `docs/extensions.md` (state write body/operators/templates/non-atomicity and Custom Modifiers `add` row), and `docs/architecture.md` state exposure notes.
- Update existing unit/integration state write fixtures to `{"values": {...}}`; legacy body is rejected, not dual-mode.
- Preserve existing `increment` target coercion behavior exactly (including any spec/implementation drift; do not fix drift inside this change). New management scenarios assert actual current behavior of reused operators.

## Risks / Trade-offs

- [Breaking state write API] → Migrate all fixtures/tests/docs in the same change; rejection of legacy body is explicit (RS.MAPI.104), no dual-mode acceptance.
- [No cross-key or state+emit atomicity] → Document partial application and unspecified ordering; one key per invariant (e.g. one book snapshot key) plus client-side locking is the supported pattern.
- [Template expansion vs 1 MiB raw cap] → Raw request limit is the chosen contract; a small request referencing large state can produce a larger evaluated value, but state growth itself is bounded only by repeated request writes (accepted for an in-memory mock).
- [Validation vs partial application ambiguity] → Clearly separate pass-1 400 errors (request/template/payload shape) from pass-2 target-type conflicts (skip+warn+partial), with tests for both.
- [Existing increment spec/implementation drift] → Explicitly out of scope; reuse implementation behavior and note it in tests/docs if encountered.
- [float64 precision] → Documented limitation for sequence counters above 2^53; no bigint support.
- [Route/spec sync guard] → Adding exact `POST /_mock/state` requires the matching OpenAPI operation; the guard test will catch omissions.

## Migration Plan

1. Land delta specs/proposal/design with the new `values` contract and `add` modifier.
2. Implement shared operator primitives and the `add` modifier; keep existing `x-mock-set-state` tests green.
3. Rework the state write handler, add exact POST route, and update `api/openapi.yaml` (+ route sync test).
4. Migrate state write unit/integration fixtures to `values` and add coverage for templates, operators, validation, partial application, route alias, and `add`.
5. Update docs and run quality gates (`make test-headers`, `make spec-coverage`, `make test-scripts`, unit/integration/race tests).
6. Rollback: revert the branch; the only external breaking change is the request body at `POST /_mock/state` and the schema/doc updates.
