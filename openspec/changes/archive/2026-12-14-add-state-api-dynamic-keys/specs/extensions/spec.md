# Spec Delta

## ADDED Requirements

### Requirement: Mock extension x-mock-set-state path-aware keys

`x-mock-set-state` keys SHALL be interpreted as paths: an unescaped `.` SHALL
separate nested state segments on write, an intermediate object SHALL be created
when absent, and a backslash-escaped dot (`\.`) SHALL denote a literal dot in a
single key segment. Runtime expressions SHALL continue to be evaluated in keys
before the path is applied, and a runtime-resolved value SHALL be treated as a
single path segment (path-breaking dots escaped) so it cannot introduce extra
segments.

#### Scenario RS.EXT.42: Writing a nested state path from an example

- **WHEN** an example has `x-mock-set-state` with key `orders.account-1`
- **THEN** the server stores the value at the nested path `orders` → `account-1`
  rather than under a flat `orders.account-1` key

#### Scenario RS.EXT.43: Escaping a literal dot in a state key

- **WHEN** an example has `x-mock-set-state` with key `orders\.account-1`
- **THEN** the server stores the value under the single literal key
  `orders.account-1`

#### Scenario RS.EXT.45: Dynamic segment containing a dot stays one segment

- **WHEN** an example has `x-mock-set-state` with key
  `orders.{$request.path.accountId}` and the request path parameter `accountId`
  is `account.1`
- **THEN** the value is stored at `orders` → `account.1` (a single segment),
  matching the read expression `{$state.orders.{$request.path.accountId}}`

### Requirement: Mock extension x-mock-set-state append operator

`x-mock-set-state` SHALL support `{append: [...]}`. The payload SHALL be an
array. When the target key is absent it SHALL be created as an array; when it is
an array the payload items SHALL be appended; when it is not an array the
operator SHALL fail without mutating state and a warning SHALL be logged.

#### Scenario RS.EXT.38: Appending to a state array

- **WHEN** an example has `x-mock-set-state` with
  `orders: {append: [{id: 1}]}` and `orders` holds `[{id: 0}]`
- **THEN** `orders` becomes `[{id: 0}, {id: 1}]`

#### Scenario RS.EXT.39: Creating a missing array on append

- **WHEN** an example has `x-mock-set-state` with
  `orders: {append: [{id: 1}]}` and `orders` is absent
- **THEN** `orders` is created as `[{id: 1}]`

### Requirement: Mock extension x-mock-set-state merge operator

`x-mock-set-state` SHALL support `{merge: {...}}` with shallow semantics: the
payload object's top-level keys overwrite the target object's top-level keys.
When the target key is absent it SHALL be created as an object; when it is not
an object the operator SHALL fail without mutating state and a warning SHALL be
logged.

#### Scenario RS.EXT.40: Shallow merge into a state object

- **WHEN** an example has `x-mock-set-state` with
  `order: {merge: {b: 2, nested: {y: 2}}}` and `order` holds
  `{a: 1, nested: {x: 1}}`
- **THEN** `order` becomes `{a: 1, b: 2, nested: {y: 2}}` (top-level shallow)

### Requirement: Mock extension x-mock-set-state operator precedence

When a single value map contains more than one operator key, the server SHALL
apply the last present operator in the fixed order
`append` < `merge` < `increment` < `value` and SHALL log a warning about the
ambiguity. Because `value` is last, an explicit `value` wins over any other
co-present operator; when no operator key is present the map is stored as a
plain value. The order SHALL be fixed because state maps do not preserve
document order.

#### Scenario RS.EXT.41: Multiple operators in one value map

- **WHEN** a value map contains both `append` and `increment`
- **THEN** the server applies `increment` (the last in the fixed order) and logs
  a warning about the conflicting operators

#### Scenario RS.EXT.44: Operator type conflict leaves state unchanged

- **WHEN** `append` targets an existing non-array value, or `merge` targets an
  existing non-object value
- **THEN** the operator is skipped with a warning and the state is left
  unchanged

#### Scenario RS.EXT.46: Explicit value wins over another operator

- **WHEN** a value map contains both `merge` and `value`
- **THEN** the server applies `value` and logs a warning about the conflicting
  operators
