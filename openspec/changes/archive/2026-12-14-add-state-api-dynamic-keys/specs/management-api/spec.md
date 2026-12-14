# Spec Delta

## ADDED Requirements

### Requirement: State management endpoints

The management API SHALL expose state read/write/clear endpoints under the
`/_mock` prefix. The namespace SHALL be the schema prefix; the empty prefix
SHALL be the empty namespace (no sentinel token). State keys SHALL be path-aware
in the same way as `x-mock-set-state` keys.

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
  `{"key": "orders.account-1", "value": [...]}`
- **THEN** the server stores the value at the nested path `orders` →
  `account-1` and responds with success

#### Scenario RS.MAPI.59: Clearing one namespace

- **WHEN** a DELETE request is sent to `/_mock/state/{namespace}`
- **THEN** every key in that namespace is removed

#### Scenario RS.MAPI.60: Clearing all state

- **WHEN** a DELETE request is sent to `/_mock/state`
- **THEN** every namespace and key is removed

### Requirement: State value size limit

A state value SHALL be limited to 1 MiB. An oversized write SHALL be rejected
with HTTP 413 and SHALL NOT mutate state. An invalid request body or a missing
`key` SHALL be rejected with HTTP 400.

#### Scenario RS.MAPI.61: Rejecting an oversized state value

- **WHEN** a management state write carries a value whose JSON encoding exceeds
  1 MiB
- **THEN** the server responds with HTTP 413 and leaves state unchanged

#### Scenario RS.MAPI.62: Rejecting an invalid state write

- **WHEN** a management state write has malformed JSON or omits `key`
- **THEN** the server responds with HTTP 400
