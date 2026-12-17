# Spec Delta

## MODIFIED Requirements

### Requirement: State management endpoints

The management API SHALL expose state read/write/clear endpoints under the
`/_mock` prefix. The namespace SHALL be the schema prefix; the empty prefix
SHALL be the empty namespace (no sentinel token). State keys SHALL be
path-aware in the same way as `x-mock-set-state` keys.

#### Scenario RS.MAPI.56: Listing all state

- **WHEN** a GET request is sent to `/_mock/state`
- **THEN** the server returns an object keyed by the namespaces that currently
  exist, serializing the empty prefix under the `""` key when the empty
  namespace holds values (no sentinel token is introduced)

#### Scenario RS.MAPI.57: Reading one namespace

- **WHEN** a GET request is sent to `/_mock/state/{namespace}`
- **THEN** the server returns that namespace's key-value state (empty object
  when the namespace has no values)

#### Scenario RS.MAPI.58: Setting a state key

- **WHEN** a POST request is sent to `/_mock/state/{namespace}` with
  `{"values": {"orders.account-1": [...]}}`
- **THEN** the server stores the value at the nested path `orders` →
  `account-1` and responds with `{"success": true}`

#### Scenario RS.MAPI.59: Clearing one namespace

- **WHEN** a DELETE request is sent to `/_mock/state/{namespace}`
- **THEN** every key in that namespace is removed

#### Scenario RS.MAPI.60: Clearing all state

- **WHEN** a DELETE request is sent to `/_mock/state`
- **THEN** every namespace and key is removed

### Requirement: State value size limit

A state write request SHALL be limited to 1 MiB. An oversized write SHALL be
rejected with HTTP 413 and SHALL NOT mutate state. Malformed JSON, a missing or
empty `values` map, or a blank key SHALL be rejected with HTTP 400.

#### Scenario RS.MAPI.61: Rejecting an oversized state value

- **WHEN** a management state write request body exceeds 1 MiB
- **THEN** the server responds with HTTP 413 and leaves state unchanged

#### Scenario RS.MAPI.62: Rejecting an invalid state write

- **WHEN** a management state write has malformed JSON, omits `values`, has an
  empty `values` map, or contains a blank key
- **THEN** the server responds with HTTP 400

## ADDED Requirements

### Requirement: Empty namespace state write route alias

The empty-namespace state write endpoint SHALL be addressable at both `POST
/_mock/state` and `POST /_mock/state/`, while `GET` and `DELETE /_mock/state`
retain collection-wide semantics.

#### Scenario RS.MAPI.93: Writing the empty namespace with or without trailing slash

- **WHEN** POST requests with a `values` body are sent to `/_mock/state` and
  `/_mock/state/`
- **THEN** both address the empty namespace and store the values there

### Requirement: State write values operations

`values` SHALL map path-aware keys to plain JSON values or operator objects
reusing `x-mock-set-state` semantics: `value` wraps a value, `increment` adds a
numeric delta, `append` appends an array, `merge` shallow-merges an object, and
plain `null` deletes the key. Multiple operator keys SHALL follow the fixed
precedence `append` < `merge` < `increment` < `value` with a warning. A map
without an operator key SHALL be stored as a plain object.

#### Scenario RS.MAPI.94: Applying plain values and explicit value wrappers

- **WHEN** a management state write sends `values` containing a plain value
  under `depth.lastUpdateId` and an explicit `{"value": {...}}` under
  `depth.TONUSDT`
- **THEN** each key is stored at its nested path and the server responds with
  success

#### Scenario RS.MAPI.95: Incrementing a key through values

- **WHEN** `values` sends `{"depth.counter": {"increment": 1}}` and that key
  holds numeric value 41
- **THEN** the server stores 42 for that key

#### Scenario RS.MAPI.96: Applying append and merge operators

- **WHEN** `values` applies `append` to an existing array and `merge` to an
  existing object
- **THEN** the array receives the appended items, the object shallow-merges the
  payload, and missing targets are created with the payload's type

#### Scenario RS.MAPI.97: Distinguishing plain null deletion from explicit null

- **WHEN** `values` sends a plain `null` for one key and `{"value": null}` for
  another key
- **THEN** the plain `null` deletes its key while the explicit `value: null`
  stores JSON `null`

#### Scenario RS.MAPI.98: Multiple operators follow fixed precedence

- **WHEN** one value map contains both `merge` and `increment`
- **THEN** the server applies `increment` (the last in the fixed precedence) and
  logs a warning about the conflicting operators

### Requirement: State write template evaluation

Keys and values of a management state write SHALL evaluate runtime expressions
with the same semantics as `x-mock-set-state`, resolving against a pre-apply
snapshot of the target namespace's state and environment variables only.
Dynamic key segments SHALL be resolved and escaped as a single path segment.
Whole-expression values SHALL yield native JSON values; embedded template
failures SHALL remain literal. Results SHALL be evaluated before any key is
applied.

#### Scenario RS.MAPI.99: Dynamic key resolution and segment escaping

- **WHEN** a state write key contains a nested expression such as
  `depth.{$state.symbol}` and the namespace state holds `symbol: "TON.USDT"`
- **THEN** the value is stored under `depth` → `TON.USDT` as a single path
  segment with the dot escaped

#### Scenario RS.MAPI.100: Templating values and operator payloads

- **WHEN** `values` contains a plain expression such as
  `{$state.depth.TONUSDT.lastUpdateId}` and an operator payload such as
  `{"increment": "{$env.STEP}"}`
- **THEN** templates resolve from the target namespace state snapshot and
  environment variables, and the resolved values are applied

#### Scenario RS.MAPI.101: Templates resolve against the pre-apply snapshot

- **WHEN** one write both updates `counter` and reads `{$state.counter}` in
  another entry
- **THEN** the read resolves to the pre-apply value regardless of key
  iteration order and does not observe the write from the same request

#### Scenario RS.MAPI.102: Embedded template failures remain lenient

- **WHEN** a state write value contains an embedded template whose expression
  fails evaluation alongside literal text
- **THEN** the failed template token remains verbatim while valid expressions
  resolve

### Requirement: State write validation

All keys, templates, and resolved operator payloads SHALL be validated before
any mutation. Whole-expression or key-resolution failures, a legacy `{key,value}`
body, or malformed operator payloads (`append` not an array, `merge` not an
object, `increment` not a finite number or numeric string) SHALL be rejected
with HTTP 400 and leave state unchanged.

#### Scenario RS.MAPI.103: Rejecting an invalid write before any mutation

- **WHEN** a state write contains a valid key alongside a failing template or a
  malformed operator payload such as a non-array `append`
- **THEN** the server responds with HTTP 400 and mutates no key from that
  request

#### Scenario RS.MAPI.104: Rejecting the legacy single-key body

- **WHEN** a POST state write sends the legacy `{"key": "k", "value": 1}` body
  without `values`
- **THEN** the server responds with HTTP 400 and leaves state unchanged

### Requirement: State write non-atomic application

Keys SHALL be applied independently under per-key locks in unspecified order; a
target-type conflict SHALL skip that key with a warning and leave other keys
applied. No cross-key transaction or state-plus-emission atomicity is provided.

#### Scenario RS.MAPI.105: Target conflicts apply partially without ordering guarantees

- **WHEN** a write targets several keys and one key has a target-type conflict,
  such as `append` targeting an existing object
- **THEN** the conflicting key is skipped with a warning, other keys are applied,
  and cross-key ordering or all-or-nothing application is not guaranteed
