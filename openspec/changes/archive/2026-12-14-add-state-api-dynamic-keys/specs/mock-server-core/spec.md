# Spec Delta

## ADDED Requirements

### Requirement: Dynamic state path interpolation

Runtime expressions SHALL resolve nested `{$…}` expressions inside the
expression path before performing the lookup. A substituted value SHALL be
treated as a single path segment (dots in the substituted value escaped). A path
that is absent, or whose nested expression resolves to nothing, SHALL evaluate
to `null` without raising a request error.

#### Scenario RS.MSC.61: Reading state by a dynamic path

- **WHEN** expression `{$state.orders.{$request.path.accountId}}` is evaluated
- **AND** the request path parameter `accountId` is `account-1`
- **THEN** the expression evaluates to the value at
  `state[<namespace>]["orders"]["account-1"]`

#### Scenario RS.MSC.62: Unresolved dynamic state path

- **WHEN** the nested expression resolves to nothing, or the resulting path is
  absent
- **THEN** the expression evaluates to `null` (or a value supplied by a
  modifier) and the request is not failed

### Requirement: Atomic state operators

State mutations performed by `x-mock-set-state` operators SHALL be applied
atomically under the state store's write lock, so concurrent requests cannot
lose an append, merge, or increment.

#### Scenario RS.MSC.63: Concurrent appends preserve every item

- **WHEN** concurrent requests append to the same state array
- **THEN** every appended item is present in the final array
