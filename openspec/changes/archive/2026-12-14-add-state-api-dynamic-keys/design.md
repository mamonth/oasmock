# Design

## Context

State is already namespaced by the schema prefix (`mapping.Prefix`): writes use
`ApplySetState(..., prefix)` (`internal/server/engine_state.go`) and reads use
`NewStateSource(prefix)` (`internal/server/engine_async.go`). The prefix is `""`
for a single unprefixed schema and e.g. `/v1` when `--prefix` is given.

Reads already treat `.` as a path (`runtime.StateSource.Get` →
`splitEscapedPath` + `getNested`), but writes store a flat literal key, so the
two sides disagree. Only `increment`, `{value: …}` and `null` (delete) are
recognized; `append`/`merge` are missing.

## Goals

- Make write and read path semantics identical.
- Let a template read a state entry addressed by a runtime-derived key.
- Provide management read/write/clear endpoints backed by the same store.
- Keep old static `x-mock-set-state` working.

## Non-Goals

- SDK/client, `setByPath`, array indexing, server-side expression language
  changes beyond nested path interpolation.

## Decisions

### D1. Namespace is the schema prefix

No new namespace axis. Management endpoints address the same namespaces that
`x-mock-set-state` uses. The empty prefix is the empty namespace; no `default`
sentinel is introduced.

URL representation: the namespace path segment is the raw prefix after URL
decoding. Because a prefix such as `/v1` contains a slash, the namespace route
is served by a catch-all (`/_mock/state/*`) with the remainder parsed as the
namespace; the empty remainder is the empty namespace. `GET /_mock/state`
returns every namespace and serializes the empty prefix as the `""` key. The
existing control-spec sync test is normalized so `*` and `{namespace}` compare
as the same documented parameter.

### D2. Dot means path on write and read

Introduce shared path helpers (new small package, e.g. `internal/statepath`):
`Split(path)`, `Get(obj, path)`, `Set(obj, path, value)`, `Delete(obj, path)`.
Rules:

- unescaped `.` separates path segments;
- `\.` is a literal dot;
- intermediate objects are created for `Set`;
- `Delete` removes a leaf and prunes an empty parent namespace map only at the
  namespace level (current behavior);
- reads handle maps only; a non-map intermediate ends the walk (`found=false`);
- a runtime-resolved value inserted into a key is a single segment (dots
  escaped), using the same rule as read-side interpolation, so a value cannot
  introduce extra segments.

`state.Manager.Set/Delete/Increment` and `runtime.splitEscapedPath/getNested`
are refactored onto these helpers so there is one source of truth. This is a
deliberate, documented behavior change for literal dotted keys; `\.` preserves
the old intent.

### D3. Atomic operators via `Mutate`

Add to `state.Manager` and the `StateStore` server interface:

```go
Mutate(namespace, path string, fn func(current any) (any, error)) (any, error)
ClearAll()
```

`fn` runs under the manager's write lock. The engine resolves runtime
expressions in operator arguments **before** calling `Mutate`; `fn` is a pure
value transform. On `fn` error the state is unchanged and `Mutate` returns the
error. This removes the `Get` → modify → `Set` race and covers `append`,
`merge`, and `increment`. `Set`/`Delete` become path-aware wrappers.

Generated mocks (`mock/server/interfaces_mock.go`, `interfaces_mock_test.go`)
are regenerated.

### D4. Nested interpolation in `Evaluate`

`runtime.evaluator.Evaluate` gains a pre-resolution step:

1. Scan `inner` for balanced `{$…}` substrings (the same brace-depth rule the
   engine scanner already uses).
2. Recursively `Evaluate` each, with a depth guard (constant, e.g. 16).
3. Substitute the result into the path using the shared `statepath.Segment`
   rule, so reads and state-key writes agree:
   - string → escape `.` as `\.` (backslashes are preserved; this round-trips
     because `Split` only treats `\` as an escape before `.`);
   - number/bool → decimal text;
   - `nil` → missing (the lookup fails predictably; a state-key write is
     skipped);
   - object/array → evaluation error (cannot be a path segment).
4. Only then split the top-level modifier (`|`) and source/path.

Because nested expressions are resolved before the modifier split, a nested
expression inside a modifier argument also works, e.g.
`{$state.orders|getByPath:{$request.path.accountId}}`.

Engine call sites need no change: `replaceEmbeddedExpressions` already treats
the whole `{$outer.{$inner}}` as one expression and passes it to `Evaluate`.

Missing paths already return `(nil, nil)`; the expanded behavior keeps that:
the response renders `null`/empty rather than failing the request. Malformed
syntax keeps the existing error path.

### D5. Operators and precedence

For each `x-mock-set-state` key, after key-path resolution:

| Operator | Payload | Semantics | Conflict |
|---|---|---|---|
| `append` | array | append all items; missing key → new array | existing non-array → operator error, no write |
| `merge` | object | shallow overwrite of top-level keys; missing key → new object | existing non-object → operator error, no write |
| `increment` | number/string number | atomic add; existing behavior (non-numeric resets to delta) | n/a |
| `value` | any | explicit wrapper for a plain value | fallback only |

Precedence (last present wins), matching the agreed order:

```
append < merge < increment < value(fallback)
```

If more than one operator key is present, the highest in this order is applied
and a warning is logged. Because `value` is last, an explicit `value` wins over
any other co-present operator; when no operator key is present the map is stored
as a plain value. The order is fixed because Go maps do not preserve document
order.

Operator errors are logged (warning/debug per verbose) and skip the write; the
HTTP response is not turned into a 4xx.

### D6. Management API

Routes (registered only when `EnableControlAPI` is set, alongside the existing
management routes):

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/_mock/state` | — | `{"data": {""|<ns>: {…}}}` |
| GET | `/_mock/state/*` (ns) | — | `{"data": {…}}` |
| POST | `/_mock/state/*` (ns) | `{"key":"orders.account-1","value":…}` | `{"success":true}` |
| DELETE | `/_mock/state/*` (ns) | — | `{"success":true}` |
| DELETE | `/_mock/state` | — | `{"success":true}` |

- Namespace = raw prefix; `*` remainder may be empty (empty prefix) or contain
  slashes (`/v1`).
- `key` is path-aware (D2); an empty key is a 400.
- Body is limited with `http.MaxBytesReader` to 1 MiB; a value whose JSON
  encoding exceeds 1 MiB is a 413 and leaves state unchanged.
- Invalid JSON or a missing `key` is a 400.
- Handlers use the existing `writeJSON`/`writeJSONError` helpers and the
  `stateStore` dependency; no direct `state.Manager` access from the server.

`api/openapi.yaml` documents the same paths and schemas. The control-spec sync
test (`internal/server/control_api_spec_sync_test.go`) must stay green; it is
extended to compare the catch-all namespace route with `{namespace}`.

### D7. Store and engine surface

- `internal/state/state.go`: path-aware `Set/Delete/Increment`, `Mutate`,
  `ClearAll`, keep `Get/GetNamespace/GetAll` with deep-copy on the read-copy
  methods.
- `internal/server/interfaces.go`: extend `StateStore` with `Mutate`,
  `ClearAll`, and any path-aware signatures.
- `internal/server/wrappers.go`: delegate new methods.
- `internal/server/engine_state.go`: operator dispatch (D5), resolve argument
  expressions, call `Mutate`/`Increment`; `ApplySetState` keys are paths.
- `internal/server/server_state_api.go` (new): management handlers.

## Test Strategy

- `internal/state`: path get/set/delete/increment, intermediate creation,
  escaped keys, `Mutate` append/merge, type-conflict errors, `ClearAll`,
  concurrency (`-race`), deep-copy isolation.
- `internal/runtime`: nested interpolation (path/query/state values), id with a
  dot, missing nested → `nil`, depth guard, malformed syntax, modifier argument.
- `internal/server`: operator dispatch and precedence, type conflicts, dynamic
  key write, management handlers (status codes, 413, empty namespace).
- Integration: fixture with PUT `/orders` writing
  `orders.{$request.path.accountId}` and GET `/orders/my` reading
  `{$state.orders.{$request.path.accountId}}`; management POST/GET/DELETE
  (replaces the SDK `setState(...)` acceptance); oversize 413.
- Every test carries a Gherkin header and the relevant `RS.*` codes
  (`make test-headers`, `make spec-coverage`).

## Risks and Mitigations

- **Dotted-key behavior change**: no literal dotted keys exist in the repo;
  document `\.` and call it out in `docs/extensions.md`.
- **Operator ambiguity**: fixed precedence + warning; `value` remains the
  fallback.
- **Catch-all route vs spec sync**: extend the sync test's normalization; keep
  OpenAPI and router in lock-step.
- **Snapshot state within one request**: `StateSource` snapshots at evaluator
  construction, so a write is visible to the next request but not to later
  templating of the same request. Acceptable for PUT → GET; documented.
- **Arrays in paths**: out of scope; `getNested` stays map-only.

## Alternatives Considered

- **Flat dotted keys + literal-first lookup**: rejected; the agreed rule is that
  dots are a path on both sides.
- **Recursive `getByPath` modifier only**: viable, but less ergonomic; nested
  interpolation is the chosen primary mechanism and also covers modifier args.
- **`setByPath` operator**: rejected as redundant with dot-path keys.
- **Per-operator store methods**: rejected in favor of one `Mutate` primitive to
  keep the interface and mocks small.
- **SDK inside this repo**: rejected as a separate project.
