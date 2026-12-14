# Proposal

## Why

`x-mock-set-state` only works from static examples, state cannot be read or
written by tests, state keys are stored as flat literals while reads treat dots
as a nested path, and only `increment` exists as an operator. As a result the
common PUT → GET scenario cannot work: a write keyed by a path parameter is
stored under a literal `orders.account-1` key, and a later read of
`{$state.orders.<accountId>}` looks for a nested `orders` object and finds
nothing. There is also no way to seed or clear state from a test through the
management API.

## What Changes

- **Path-aware keys on write.** An unescaped `.` in a state key is a path
  separator on write as well as on read (`orders.account-1` →
  `state[ns]["orders"]["account-1"]`); `\.` escapes a literal dot. Applies to
  `Set`, `Delete`, `Increment`, and management writes. Intermediate objects are
  created as needed.
- **Nested dynamic keys.** Runtime expressions resolve nested `{$…}` inside the
  expression path before lookup, e.g.
  `{$state.orders.{$request.path.accountId}}`. A substituted value is escaped
  so it stays a single path segment. Missing paths resolve to `null`
  (predictable and documented), not a request error.
- **Operators.** `x-mock-set-state` gains `append` (always an array; create when
  absent; error on non-array) and `merge` (shallow; create when absent; error on
  non-object). `increment` stays. `setByPath` is deliberately **not** added:
  dot-path keys already express nested writes.
- **Operator precedence.** When one value map carries several operators, the
  deterministic order is `append` < `merge` < `increment` < `value`; the last
  present wins and a warning is logged. `value` is the fallback when no operator
  is present.
- **Atomicity.** Operator read-modify-write runs inside `state.Manager` under
  the write lock (a `Mutate` primitive), not as `Get` → `Set` in the engine.
- **Management API.** `GET /_mock/state`, `GET /_mock/state/{namespace}`,
  `POST /_mock/state/{namespace}` with `{key, value}`,
  `DELETE /_mock/state/{namespace}`, `DELETE /_mock/state`. Namespace is the
  schema prefix; the empty prefix is the empty namespace (no `default` token).
- **Limit.** A state value is limited to 1 MiB; an oversized write is rejected
  with HTTP 413 and does not mutate state.
- **Docs and specs** updated: operator semantics, dot-path/escaping rules,
  dynamic keys, and the management endpoints.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `extensions`: `x-mock-set-state` gains `append`/`merge`, path-aware keys, and
  a defined operator precedence.
- `mock-server-core`: state writes become path-aware, nested path interpolation
  is added, operators are atomic, and unresolved dynamic paths are defined.
- `management-api`: new state read/write/clear endpoints and the 1 MiB limit.

## Impact

- `internal/state/state.go` plus a shared path helper (dots/`\.`/nested access)
  used by both `state` and `runtime`.
- `internal/runtime/expression.go` — nested interpolation in `Evaluate`.
- `internal/server/engine_state.go`, `interfaces.go`, `wrappers.go`,
  `server_state.go`, `server_routes.go` — operators, store surface, handlers.
- `api/openapi.yaml` — state paths and schemas (kept in sync with the router by
  the existing spec-sync test).
- `docs/extensions.md`, `docs/architecture.md`.
- Tests: unit (`internal/state`, `internal/runtime`, `internal/server`) and
  integration (`test/`), with a new state fixture.
- No new dependencies.

## Out of Scope

- SDK/client (`getState`/`setState`/`clearState`) — separate project. Acceptance
  that mentioned `setState(...)` is exercised through the management API.
- `setByPath` operator — covered by dot-path keys.
- Array indexing in state paths — maps only for now.
