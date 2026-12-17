## Purpose

OpenAPI extensions that enable conditional example selection, state management, dynamic headers, and runtime expression evaluation for the OASMock server. `x-mock-match` is the single selection extension across sync and async examples: it selects against an HTTP/request context for OpenAPI and against an event context (`{$event.*}`) for async-driven examples, filters recipients per connection (`{$connection.*}`), and is complemented by timing-only sibling extensions (`x-mock-interval`, `x-mock-delay`).

## Requirements

### Requirement: Mock extension x-mock-match
The mock server SHALL support `x-mock-match` (and `x-mock-params-match` as alias) on OAS example objects to select examples based on request conditions.

#### Scenario RS.EXT.1: Matching example by query parameter value
- **WHEN** an example has `x-mock-match` with `'{$request.query.id}': 12`
- **AND** a request arrives with query parameter `id=12`
- **THEN** the server selects that example for the response

#### Scenario RS.EXT.2: Matching example by JSON schema validation
- **WHEN** an example has `x-mock-match` with a JSON schema for a query parameter
- **AND** a request arrives with a parameter value that validates against the schema
- **THEN** the server selects that example

### Requirement: Mock extension x-mock-skip
The mock server SHALL support `x-mock-skip` to exclude an example from being used for mocking.

#### Scenario RS.EXT.3: Skipping a marked example
- **WHEN** an example has `x-mock-skip: true`
- **THEN** the server never uses that example for responses

### Requirement: Mock extension x-mock-set-state
The mock server SHALL support `x-mock-set-state` to set server state that can be used later in conditions.

#### Scenario RS.EXT.4: Setting state from request body
- **WHEN** an example has `x-mock-set-state` with `state-key: '{$request.body.param}'`
- **AND** a matching request arrives with a body containing `param`
- **THEN** the server stores the value in state under `state-key`

#### Scenario RS.EXT.5: Incrementing a counter state
- **WHEN** an example has `x-mock-set-state` with `counter: { increment: 1 }`
- **AND** the example is matched
- **THEN** the server increments the `counter` state value by 1

#### Scenario RS.EXT.6: Deleting state
- **WHEN** an example has `x-mock-set-state` with `key: null`
- **AND** the example is matched
- **THEN** the server removes `key` from state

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

### Requirement: Mock extension x-mock-headers
The mock server SHALL support `x-mock-headers` to set response headers for a specific example.

#### Scenario RS.EXT.7: Setting response header from request query
- **WHEN** an example has `x-mock-headers` with `Location: '{$request.query.backUrl}'`
- **AND** a matching request arrives with `backUrl` query parameter
- **THEN** the server includes the evaluated Location header in the response

### Requirement: Mock extension x-mock-once
The mock server SHALL support `x-mock-once` to make an example one-time (disposed after first match).

#### Scenario RS.EXT.8: One-time example
- **WHEN** an example has `x-mock-once: true`
- **AND** a request matches that example
- **THEN** the server uses the example for that request and removes it from further consideration

### Requirement: Runtime expression evaluation
The mock server SHALL evaluate runtime expressions in keys and values of mock extensions.

#### Scenario RS.EXT.9: Accessing path parameter
- **WHEN** an expression `{$request.path.param}` appears in an extension
- **AND** a request arrives with path parameter `param`
- **THEN** the expression evaluates to the parameter value

#### Scenario RS.EXT.10: Accessing request header
- **WHEN** an expression `{$request.header.content-type}` appears
- **THEN** the expression evaluates to the Content-Type header value

#### Scenario RS.EXT.11: Accessing request body property
- **WHEN** an expression `{$request.body.field}` appears
- **AND** the request body is JSON with property `field`
- **THEN** the expression evaluates to the property value

#### Scenario RS.EXT.12: Accessing saved state
- **WHEN** an expression `{$state.savedParam}` appears
- **AND** state contains `savedParam`
- **THEN** the expression evaluates to the stored state value

#### Scenario RS.EXT.13: Accessing environment variable
- **WHEN** an expression `{$env.PORT}` appears
- **THEN** the expression evaluates to the value of environment variable PORT

### Requirement: Runtime expression modifiers
The mock server SHALL support value modifiers after a `|` sign in runtime expressions.

#### Scenario RS.EXT.14: Using default modifier
- **WHEN** expression `{$request.path.param|default:some default value}` evaluates to empty
- **THEN** the result is `some default value`

#### Scenario RS.EXT.15: Using getByPath modifier
- **WHEN** expression `{$state.someObject|getByPath:some.example.array.last}` evaluates
- **AND** `someObject` is a nested object
- **THEN** the result is the value at path `some.example.array.last`

#### Scenario RS.EXT.16: Using toJWT modifier
- **WHEN** expression `{$state.someObject|toJWT}` evaluates
- **THEN** the result is a JWT token containing the object as payload with exp 1h and aud="mock-client"

#### Scenario RS.EXT.17: Escaping dots in property names
- **WHEN** expression `{$request.cookie.dot\.dot}` appears
- **THEN** the dot is treated as part of the property name, not a path separator

### Requirement: Event-context example matching
The mock server SHALL evaluate `x-mock-match` against an event context for async-driven examples. The event context SHALL expose the event identity as `{$event.name}` (the named-event name or the built-in kind), the whole event payload as `{$event.data}`, and each payload field as `{$event.<field>}`. `{$event.name}`/`{$event.data}` are reserved metadata names; payload fields with those names are shadowed.

#### Scenario RS.EXT.18: Matching the event identity
- **WHEN** an async-driven example has `x-mock-match: {'{$event.name}': orderCreated}` and the `orderCreated` event fires
- **THEN** the server emits the example to the channel's consumers

#### Scenario RS.EXT.19: Matching the event payload
- **WHEN** an async-driven example has `x-mock-match: {'{$event.accountId}': 'acc-1'}` (or a JSON-schema condition on `{$event.data}`)
- **AND** the fired event's payload satisfies the condition
- **THEN** the server emits the example; otherwise it does not

#### Scenario RS.EXT.21: Matching built-in events
- **WHEN** an async-driven example has `x-mock-match: {'{$event.name}': connect}` or `{'{$event.name}': receive}`
- **THEN** the example is emitted when a consumer connects to the channel, or when the channel receives a client message, respectively

### Requirement: Event-driven example classification
The mock server SHALL classify an example as event-driven when `x-mock-match` contains a closed `{$event.*}` template, periodically driven when it declares `x-mock-interval`, and otherwise as a reply. Mixed closed event/reply templates and `x-mock-interval` with any match are load errors. A `{$event.name}` identity value MUST be a template-free literal string; any value containing a closed `{$...}` template (whole or embedded) is rejected at load and runtime registration (HTTP 400).

#### Scenario RS.EXT.20: Rejecting mixed match contexts
- **WHEN** a spec example's `x-mock-match` contains both `{$event.name}` and `{$message.payload.kind}` conditions in the same map
- **THEN** the server rejects the spec at load with a clear error

#### Scenario RS.EXT.28: Rejecting dual triggers
- **WHEN** a spec example declares both `x-mock-interval` and an `{$event.name}` match condition
- **THEN** the server rejects the spec at load with a clear error (any `x-mock-match` alongside `x-mock-interval`, event-driven or not, is a load error)

#### Scenario RS.EXT.33: Rejecting a non-literal event identity
- **WHEN** a spec example has `x-mock-match: {'{$event.name}': '{$state.envName}'}` or `{'{$event.name}': 'order-{$state.tenant}'}`
- **THEN** the server rejects the spec at load with a clear error instead of registering a subscription keyed by the literal template/expression string

#### Scenario RS.EXT.47: Embedded templated event identity is rejected
- **WHEN** an event-driven example declares `x-mock-match: {'{$event.name}': 'order-{$state.tenant}'}`
- **THEN** the server rejects the spec at load and the equivalent runtime registration with a clear identity error instead of subscribing under the literal template string or a wildcard

#### Scenario RS.EXT.34: Wildcard identity without an {$event.name} pin
- **WHEN** an event-driven match references the event context only through condition values (no `{$event.name}` condition), e.g. `'{$connection.id}': '{$event.connectionId}'` or `'{$event.kind}': 'order-{$state.kind}'`
- **THEN** the example is registered as event-driven with a wildcard identity that evaluates against every fired event

### Requirement: Per-connection recipient matching
The mock server SHALL partition `x-mock-match` at delivery time: conditions referencing `{$connection.*}` on either side form the recipient filter, evaluated per candidate connection; all other conditions are evaluated once per emission. Only candidates that satisfy both phases receive the message. When no condition references `{$connection.*}`, the server SHALL broadcast to all consumers of the channel as today.

#### Scenario RS.EXT.24: Two-phase recipient partition
- **WHEN** an async-driven example has `x-mock-match` with a common condition and `'{$connection.id}': '{$event.connectionId}'`, and the event fires
- **THEN** the server evaluates the common condition once, then evaluates only the `{$connection.*}` condition against each candidate connection and delivers the payload to the connections whose id matches the event's `connectionId`

#### Scenario RS.EXT.25: Broadcast fast path
- **WHEN** an async-driven example has no `{$connection.*}` conditions and no `{$connection.*}` references
- **THEN** the server broadcasts the emitted message to all consumers of the channel (unchanged behavior, no per-connection evaluation)

#### Scenario RS.EXT.26: Single-recipient connect built-in
- **WHEN** a `connect` event fires and the connected consumer satisfies the example's `{$connection.*}` conditions
- **THEN** the server delivers the message to that single consumer only

#### Scenario RS.EXT.27: Connection context exposure
- **WHEN** a condition references `{$connection.id}`, `{$connection.channel}`, `{$connection.path}`, `{$connection.query.<key>}`, or `{$connection.header.<key>}`
- **THEN** the values resolve from the consumer's connection id, channel address, upgrade path, and metadata captured at upgrade

### Requirement: Periodic emission timing extension x-mock-interval
The mock server SHALL support `x-mock-interval` (positive integer milliseconds) on an async example to emit it repeatedly at that cadence. `x-mock-interval` is not an event identity; it marks a periodically driven example. Fractional values and non-positive intervals SHALL be rejected at load rather than silently truncated, and periodic examples SHALL honor `x-mock-skip`.

#### Scenario RS.EXT.22: Interval-driven periodic emission
- **WHEN** an async example declares `x-mock-interval: 1000`
- **THEN** the server emits the message to the channel's consumers roughly every 1000 ms until the example is removed or the server shuts down

#### Scenario RS.EXT.35: Rejecting a fractional x-mock-interval
- **WHEN** an async example declares `x-mock-interval: 2.5` (a fractional millisecond value)
- **THEN** the server rejects the spec at load with a clear error instead of truncating to 2 ms

#### Scenario RS.EXT.37: Skipping a periodically driven example
- **WHEN** a periodically driven example declares `x-mock-skip` and a consumer is connected to its channel
- **THEN** the server never emits the example's message while the skip flag is set

### Requirement: Reply and emission timing extension x-mock-delay
`x-mock-delay` (integer ms, default 0) SHALL delay event emission or a send-reply write after its match. It is not an event identity. Fractional, negative, or reply delays above 86,400,000 ms (24h) are rejected at load. Reply rendering happens at match time; only the write is delayed. Condition keys and string condition values are evaluated as string templates (see `Condition string template evaluation`); event identity values containing any template are rejected.

#### Scenario RS.EXT.36: Rejecting a fractional x-mock-delay
- **WHEN** an async example declares `x-mock-delay: 2.5`
- **THEN** the server rejects the spec at load with a clear error instead of silently dropping the delay

#### Scenario RS.EXT.23: Delayed event emission
- **WHEN** an async-driven example declares `x-mock-delay: 150` and its event fires
- **THEN** the server emits the message 150 ms after the fire

#### Scenario RS.EXT.30: Reply-path condition string templates are evaluated
- **WHEN** a reply-path `x-mock-match` condition contains a string template on either side (e.g. `"pre-{$message.payload.kind}": "pre-1"`, `"type": "{$message.payload.type}"`, or `"{$message.payload.type}": "type"`)
- **THEN** every closed `{$...}` template is interpolated into the surrounding string and rendered string operands are compared as strings; an evaluation failure fails closed and logs in verbose mode

#### Scenario RS.EXT.48: Delayed send-reply write
- **WHEN** a static async send-reply example declares `x-mock-delay: 150` and matches an inbound message
- **THEN** the server renders the payload and response headers at match time and writes the reply 150 ms after the match

#### Scenario RS.EXT.49: Rejecting an out-of-range reply delay
- **WHEN** a send-reply example declares `x-mock-delay` greater than 86,400,000 ms (or a management request declares an equivalent `delay`)
- **THEN** the server rejects the spec/request with a clear error (load error / HTTP 400)

### Requirement: Condition string template evaluation
`x-mock-match` condition keys and string values SHALL be evaluated as string templates: every closed `{$...}` token is interpolated into surrounding literal text; unmatched/unclosed `{$` remains literal. Rendered strings compare with exact string equality, string-vs-number keeps numeric coercion, schema objects keep typed keys. Classification inspects only closed template tokens; missing sources/errors fail closed without consuming `once`.

#### Scenario RS.EXT.50: Embedded templates in condition keys and values
- **WHEN** a condition uses embedded templates on either or both sides, such as `{"pre-{$message.payload.kind}": "pre-1"}` or `{"{$message.payload.kind}-{$message.payload.b}": "1-1"}`
- **THEN** every closed template token is rendered as a string (non-string values JSON-encoded) and the condition matches when the rendered sides are equal

#### Scenario RS.EXT.51: Rendered string operands use exact string equality
- **WHEN** a condition compares rendered strings such as `"042"` and `"42"`, while another condition compares a string `"042"` with the number `42`
- **THEN** the string-vs-string condition does not match, while the string-vs-number comparison keeps existing numeric coercion and matches

#### Scenario RS.EXT.52: Unclosed template-like text remains literal
- **WHEN** a condition contains unmatched/unclosed text such as `"echo {$message.payload.kind"` without a closing brace
- **THEN** it is treated as literal text, is not classified as a reply/event/connection context reference, and does not match by template evaluation

#### Scenario RS.EXT.53: JSON-schema conditions preserve typed keys and render embedded templates
- **WHEN** a JSON-schema condition uses a whole-string expression key such as `{$event.data}` for an object schema, or an embedded-template key such as `pre-{$message.payload.kind}` for a string schema
- **THEN** the whole-string expression key retains its evaluated JSON type for schema validation, while the embedded-template key is rendered as a string and validated against the schema

### Requirement: Fail-closed match evaluation
An `x-mock-match` condition referencing an unavailable expression source SHALL fail closed (no match) and log a warning in verbose mode; this covers whole-string expressions and embedded `{$...}` templates in keys and string values. A failed condition does not consume a one-shot example. `{$connection.*}` resolves on WS/SignalR replies and is rejected on HTTP registration; raw WS frames supply no `{$message.headers.*}`.

#### Scenario RS.EXT.29: Event context unavailable in reply path
- **WHEN** a sync example references `{$event.*}`, a reply-path example references a source unavailable for its transport (e.g. `{$message.headers.*}` on a raw WS frame), or a condition template (whole or embedded) references an unavailable source
- **THEN** the condition never matches and the server logs a verbose-mode warning rather than erroring; a `once` example is not consumed by that failed match

#### Scenario RS.EXT.54: Reply connection context availability
- **WHEN** a WS or SignalR reply example references `{$connection.id}`, `{$connection.channel}`, `{$connection.path}`, `{$connection.query.<key>}`, or `{$connection.header.<key>}`
- **THEN** those values resolve from the connection metadata captured at upgrade; an HTTP target with any `{$connection.*}` condition is rejected at registration with HTTP 400 instead of being evaluated

### Requirement: Delay value formats and sync response delay
`x-mock-delay` SHALL accept an integer number of milliseconds or a Go duration string (`1500ms`, `2s`, `1m`); duration strings SHALL be rounded to the nearest whole millisecond. It SHALL apply to OpenAPI sync HTTP responses, RPC calls, and existing event/reply paths. Negative, unparseable, or over-bound values SHALL be rejected at load; fractional JSON numbers remain rejected. An explicit zero is a declared local delay.

#### Scenario RS.EXT.55: Duration string accepted for delay
- **WHEN** a spec example declares `x-mock-delay: "1500ms"`, `x-mock-delay: "2s"`, or `x-mock-delay: "1m"`
- **THEN** the server treats the delay as 1500, 2000, or 60000 milliseconds respectively

#### Scenario RS.EXT.56: Duration string is rounded to whole milliseconds
- **WHEN** a spec example declares a duration string with a fractional millisecond component, such as `x-mock-delay: "1.6ms"`
- **THEN** the server rounds it to the nearest whole millisecond (2 ms) instead of rejecting it or keeping sub-millisecond precision

#### Scenario RS.EXT.57: Invalid or out-of-range delay rejected
- **WHEN** a spec example declares a negative, unparseable duration, or delay above 86,400,000 ms (24h)
- **THEN** the server rejects the spec at load with a clear error

#### Scenario RS.EXT.58: OpenAPI sync response delay is effective
- **WHEN** an OpenAPI example selected for an HTTP request declares `x-mock-delay`
- **THEN** the server waits that delay before writing the HTTP response body/status

### Requirement: Drop extension x-mock-drop
`x-mock-drop` SHALL accept `reset` or `close` on OpenAPI and AsyncAPI reply/response examples. Unknown values SHALL be rejected at load. Drop SHALL be rejected on emission examples (`{$event.*}` or `x-mock-interval`). Drop suppresses response status, headers, and body; a declared `delay` SHALL run before the drop. `reset` means an abrupt close without a close frame; `close` means a clean close (including a WS close frame).

#### Scenario RS.EXT.59: Valid drop values accepted
- **WHEN** a reply/response example declares `x-mock-drop: reset` or `x-mock-drop: close`
- **THEN** the example is accepted and the transport performs the declared drop action when it matches

#### Scenario RS.EXT.60: Unknown drop value rejected
- **WHEN** a spec example declares an unknown `x-mock-drop` value such as `hang` or `abort`
- **THEN** the server rejects the spec at load with a clear error

#### Scenario RS.EXT.61: Drop on emission example rejected
- **WHEN** an example declares `x-mock-drop` together with an event-driven or periodic trigger
- **THEN** the server rejects the spec/registration because there is no request-response transport to drop

#### Scenario RS.EXT.62: Drop takes precedence and delay runs first
- **WHEN** a matched example declares both `x-mock-delay` and `x-mock-drop`
- **THEN** the server waits the delay and then drops the connection without sending the declared status, headers, or body

### Requirement: Runtime expression add modifier

The mock server SHALL support an `add:<number>` value modifier after `|` in
runtime expressions. It SHALL coerce a numeric or numeric-string base and parse
the argument as a finite numeric literal allowing an optional sign, decimals,
exponent notation, and surrounding whitespace, then return `base + argument` as
a JSON number without mutating state. Numbers use float64, so integers above
2^53 may lose precision; no other arithmetic or modifier chaining is introduced.

#### Scenario RS.EXT.63: Adding a positive integer

- **WHEN** expression `{$state.seq|add:1}` evaluates and `seq` is 41
- **THEN** the result is the JSON number 42

#### Scenario RS.EXT.64: Adding a negative number

- **WHEN** expression `{$state.depth.TONUSDT.lastUpdateId|add:-1}` evaluates and
  `lastUpdateId` is 1000
- **THEN** the result is the JSON number 999

#### Scenario RS.EXT.65: Accepting signed decimal, exponent, and whitespace arguments

- **WHEN** the `add` argument uses a signed decimal, exponent notation, or
  surrounding whitespace such as `add:-1.5`, `add:1e2`, or `add: 2`
- **THEN** the argument parses and the result equals the base plus the numeric
  value

#### Scenario RS.EXT.66: Coercing a numeric string base

- **WHEN** the base value is the numeric string `"100"` and the modifier is
  `add:2.5`
- **THEN** the result is the JSON number 102.5

### Requirement: Add modifier evaluation errors

An `add` modifier SHALL produce an expression evaluation error when the base
value is missing or non-numeric (including boolean, object, array, or
non-numeric string), or when the argument is missing, empty, non-numeric, or
non-finite (NaN/Inf). It SHALL NOT fall back to a literal or zero value.

#### Scenario RS.EXT.67: Rejecting missing or non-numeric bases

- **WHEN** `add` evaluates against a missing base or a non-numeric base such as
  a boolean or object
- **THEN** expression evaluation returns an error

#### Scenario RS.EXT.68: Rejecting invalid or non-finite arguments

- **WHEN** the `add` argument is missing, empty, non-numeric, or non-finite such
  as `NaN` or `Inf`
- **THEN** expression evaluation returns an error

### Requirement: Add modifier error policies

Expression evaluation errors from the `add` modifier SHALL follow the existing
context policies: management pushed- and fired-payload evaluation SHALL reject
the request with HTTP 400, condition matching SHALL fail closed, and embedded
template rendering SHALL leave a failed token verbatim.

#### Scenario RS.EXT.69: Rejecting failing add expressions in pushed and fired payloads

- **WHEN** a management pushed payload or fired-event payload contains a failing
  `add` expression
- **THEN** the server responds with HTTP 400

#### Scenario RS.EXT.70: Condition matching fails closed on a failing add expression

- **WHEN** an `x-mock-match` condition contains a failing `add` expression
- **THEN** the condition does not match

#### Scenario RS.EXT.71: Embedded failing add expressions remain verbatim

- **WHEN** a string value embeds a failing `add` expression alongside literal
  text and is rendered as a payload or header
- **THEN** the failed expression token remains verbatim under lenient embedded
  rendering
