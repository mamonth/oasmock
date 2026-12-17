# OASMock OpenAPI Extensions

This document describes the custom OpenAPI extensions used by OASMock.

## x-mock-match

**Location**: OAS example object

**Purpose**: Provides ability to pick examples by a set of conditions. Keys and string values are string templates: every closed `{$...}` runtime expression (whole-string or embedded in literal text) is evaluated and interpolated; unmatched/unclosed `{$` sequences remain literal text. Values can also be non-string JSON literals or JSON schemas.

**Example**:
```yaml
examples:
  first:
    x-mock-match:
      '{$request.query.id}': 12
      '{$request.query.limit}':
        type: number
        minimum: 1
        maximum: 3
    # ... example data
```

**Alias**: x-mock-params-match — deprecated, kept for backward compatibility

### Event-context matching (async-driven examples)

On an AsyncAPI message example, `x-mock-match` selects the example against the event context instead of a request context. The event context exposes:

| Expression         | Description                                                       |
|--------------------|-------------------------------------------------------------------|
| `{$event.name}`    | Event identity: the named-event name or the built-in kind (`connect`/`receive`) |
| `{$event.data}`    | The whole event payload                                           |
| `{$event.<field>}` | A single event payload field                                      |

`name` and `data` are reserved metadata names; payload fields with those names are shadowed (reachable via `{$event.data.<field>}`).

```yaml
examples:
  orderAlert:
    payload:
      severity: '{$event.priority}'
    x-mock-match:
      '{$event.name}': orderCreated
```

An example whose `x-mock-match` contains a closed `{$event.*}` template is classified at load as event-driven. Mixing closed `{$event.*}` templates with closed `{$request.*}`/`{$message.*}`/`{$channel.*}` templates in the same match, or declaring both `x-mock-interval` and `x-mock-match`, is rejected at load; unmatched/unclosed `{$` text stays literal and does not classify as a context reference.

When a match pins the identity (`{$event.name}`), the condition value **must be a template-free, non-empty literal string**: any value containing a closed `{$...}` template — whether a whole-string expression such as `{$state.envName}` or an embedded template such as `order-{$state.tenant}` — is rejected at load and at `POST /_mock/examples` registration (HTTP 400), because the produced subscription key could never match a fired identity. Such an example is never subscribed under the literal template text or downgraded to a wildcard. A match that references the event context without an `{$event.name}` condition (e.g. `'{$connection.id}': '{$event.connectionId}'`) still registers as an event-driven example with a **wildcard identity** that evaluates against every fired event, and its conditions may use embedded templates at delivery time.

Condition **keys and string values** are evaluated as string templates for **every** context, including reply contexts: every closed `{$...}` token is interpolated into surrounding literal text (multiple tokens allowed; non-string expression values are JSON-encoded; unmatched/unclosed `{$` stays literal). Rendered string operands are compared with **exact string equality** (`"042"` does not equal `"42"`), while string-vs-number comparisons keep existing numeric coercion (`"42"` equals `42`) and non-string values keep JSON equality. JSON-schema condition objects keep typed-key validation: a whole-string expression key such as `{$event.data}` retains its evaluated JSON type, while an embedded-template key such as `pre-{$message.payload.kind}` renders a string. Classification and connection partitioning use the same closed-template-token grammar as evaluation, so malformed/unclosed literal text is not treated as a context reference. An evaluation failure or unavailable source fails closed: the example does not match, a warning is logged in verbose mode, and a `x-mock-once` example is not consumed by the failed match.

### Per-connection recipient matching (`{$connection.*}`)

For event-driven examples, conditions referencing the connection context become a **per-connection recipient filter** evaluated at delivery time in two phases: non-connection conditions are evaluated once per emission, and `{$connection.*}` conditions are evaluated against each candidate consumer. Only consumers satisfying both phases receive the message. When no condition references `{$connection.*}`, delivery broadcasts to all consumers of the channel.

On WS/SignalR reply examples, `{$connection.*}` resolves the connection's upgrade metadata and may be combined with reply-context conditions. On HTTP AsyncAPI targets any `{$connection.*}` condition is rejected at registration with HTTP 400 (HTTP has no persistent connection). Raw WS frames do not invent per-frame message headers (`{$message.headers.*}` fails closed there); upgrade headers are available only through `{$connection.header.*}`.

| Expression                         | Description                                          |
|------------------------------------|------------------------------------------------------|
| `{$connection.id}`                 | Consumer connection id                               |
| `{$connection.channel}`            | Channel address the consumer connected to            |
| `{$connection.path}`               | Concrete upgrade path (including captured path-parameter values for WS/SignalR) |
| `{$connection.query.<key>}`        | Query parameter captured at upgrade                  |
| `{$connection.header.<key>}`       | Request header captured at upgrade (lower-cased)     |

```yaml
examples:
  targeted:
    payload:
      ring: '{$event.data}'
    x-mock-match:
      '{$event.name}': orderCreated
      '{$connection.id}': '{$event.connectionId}'
```

### Dynamic async reply examples (reply-path matching)

An AsyncAPI message example (or a `POST /_mock/examples` async target) is routed to exactly one plane:

| Conditions / timing input | Result |
|---|---|
| `interval > 0` with any `conditions` | rejected (HTTP 400 / load error) |
| `{$event.*}` mixed with `{$request.*}`/`{$message.*}`/`{$channel.*}` | rejected |
| `{$event.*}` (optionally with `{$connection.*}`) | emission (event broker) |
| reply context (`{$request.*}`/`{$message.*}`/`{$channel.*}`), optionally with `{$connection.*}` on WS/SignalR | dynamic reply registry |
| no conditions and `interval == 0` | unconditional dynamic reply |
| `{$connection.*}`-only or literal-only conditions (no closed context template; unclosed `{$` text is literal) | rejected |
| any closed `{$connection.*}` template on an HTTP target | rejected |
| `response.code` outside 100..599 on an AsyncAPI target | rejected |
| `delay`/`x-mock-delay` outside 0..86400000 ms, negative, unparseable, or fractional JSON number | rejected (duration strings are rounded to whole ms) |
| `{$event.name}` identity value containing any closed `{$...}` template (whole or embedded) | rejected |

All condition operand forms are valid operands — literal strings, embedded-template strings, whole-string expressions, non-string JSON scalars, and JSON-schema objects. Operand shape never causes rejection by itself; the table's rejections are trigger/plane/identity constraints.

Reply selection evaluates **dynamic reply examples first in registration order** (first matching eligible wins), then static spec examples in definition order; a dynamic example that does not match or was already consumed falls through to static examples. Registry keys include protocol, method, and full channel/route pattern, so HTTP/WS/SignalR examples with similar paths never share.

Reply conditions expose `{$request.*}` (query, cookies, headers, path, parsed JSON/form body on HTTP), `{$message.payload.*}`, `{$message.headers.*}` where the transport supplies headers, `{$channel.*}`, `{$state.*}`, `{$env.*}`, and `{$connection.*}` on WS/SignalR. SignalR invocation arguments become the message payload (single argument directly, multiple as an array, none as `{}`). Reply condition keys/string values follow the string-template rule above: closed `{$...}` tokens (whole or embedded) are interpolated; unmatched/unclosed `{$` stays literal.

- `once` is consumed atomically at match time, globally across connections and for both dynamic and static reply examples (concurrent requests cannot both consume one example). Consumption happens before rendering/scheduling; render errors, HTTP cancellation, or disconnect keep it consumed. Non-matching/condition-failure evaluations do not consume it.
- `ttl` is measured from registration and checked at match time; a matched example completes its delayed write even if TTL expires during the delay. `DELETE /_mock/examples/{id}` removes the example and its once marker.
- `delay` renders payload and headers at match time (so later state changes do not alter them) and delays only the transport write. A declared local delay (including explicit `0`) overrides the server-wide `--delay`; absent local delay falls back to `--delay`. Dynamic HTTP replies apply validated `response.code` and fresh rendered `response.headers` per match; a user `Content-Type` wins case-insensitively over the adapter default `application/json`. WS/SignalR replies accept and validate `response.code`/`response.headers` but ignore them; the frame/result is the rendered `response.body`.
- Reply/response examples may declare `drop: reset | close` (management top-level `drop` or spec `x-mock-drop`). Delay runs before drop; drop suppresses status, headers, and body. `reset` aborts the connection without a close frame; `close` performs a clean close (HTTP FIN, WS close frame code 1000). Drop is rejected on emission examples (`{$event.*}` / `x-mock-interval`).
- A `receive` channel's WS connect snapshot is emission: conditioned dynamic reply examples do not replace it, while unconditional dynamic examples retain the legacy snapshot override. Inbound frames on `action: receive` channels still use the reply path.
- WS/SignalR reply writes use one per-connection FIFO scheduler (delayed replies, zero-delay replies, acks, and error frames cannot overtake each other) without blocking the read loop. Pending writes are capped at 1024 per connection; exceeding the cap closes the connection with WebSocket close code 1013 and reason `reply queue full` and cancels pending timers. Pending writes are also cancelled on disconnect and server shutdown.
- HTTP replies wait on a timer honoring request-context cancellation and skip writing if the client cancels before the write starts.
- SignalR dynamic replies cover inbound `Invocation` (`Completion.result`) and the initial `StreamInvocation` snapshot (`StreamItem.item`); subsequent stream pushes remain emission and never select dynamic replies. A delayed snapshot is ordered so pushes cannot overtake it.
- Request history remains inbound-oriented: the async exchange record is created while processing the inbound request, before any reply delay/write, and is not rewritten after dynamic status/headers, cancellation, or disconnect.

### x-mock-interval / x-mock-delay

**Location**: AsyncAPI message example object

Timing-only sibling extensions that keep `x-mock-match` pure. Neither is an event identity. A periodically driven example is single-trigger: declaring `x-mock-interval` together with any `x-mock-match` is **rejected at load** (a periodic emission has no match context to honor — periodicity and selection are mutually exclusive).

- `x-mock-interval`: positive integer milliseconds marking a **periodically driven** example — the message is emitted repeatedly at that cadence until removed or the server shuts down.

```yaml
examples:
  ticker:
    payload:
      seq: '{$state.counter}'
    x-mock-interval: 1000
```

- `x-mock-delay`: integer milliseconds or a Go duration string (`1500ms`, `2s`, `1m`; rounded to nearest whole ms; default 0) delaying emission after an event fire, an OpenAPI/RPC response, or a send-reply write after its match. Reply payloads/headers are rendered at match time; only the write is delayed. A declared local delay overrides the global `--delay` (including explicit 0). Global delay defaults to 0 and applies to mocked responses/pushes only, never to management endpoints.

```yaml
examples:
  welcome:
    payload:
      msg: hello
    x-mock-match:
      '{$event.name}': connect
    x-mock-delay: 150
```

`x-mock-interval` values are integer milliseconds and fractional values are rejected at load. `x-mock-delay` accepts integer milliseconds or duration strings rounded to whole milliseconds; fractional JSON numbers (e.g. `x-mock-delay: 2.5`), negative/unparseable values, and values above `86400000` ms (24 hours) are rejected at load/registration. Periodically driven examples honor `x-mock-skip` like every other example and are not emitted while it is set.

`x-mock-drop` accepts `reset` or `close` on reply/response examples (OpenAPI responses, AsyncAPI replies, RPC); unknown values and drop on emission/periodic examples are rejected at load/registration. Delay runs before drop; drop suppresses status, headers, and body. `hang`/`hangMs` and request-stream events remain out of scope.

The global `--delay` setting is the base delay for every mocked response and push (HTTP, WS, SignalR, event/periodic emission, RPC), is overridden by a declared local delay in either direction (including explicit zero), and never applies to management endpoints. RPC batches wait the maximum effective delay across their calls.

### Runtime conditions and timing (management API)

`POST /_mock/examples` mirrors the extensions with `conditions`, `interval`, `delay` and `drop` fields. `delay` accepts integer milliseconds or a duration string and is valid for both sync and async targets; `drop` is `reset|close` on reply/response examples and rejected on emission examples. The same classification, validation, override, and delivery rules apply. See `api/openapi.yaml`.

> **Not idempotent**: every successful `POST /_mock/examples` registers a distinct example (and, for interval targets, a separate delivery job). Re-sending a request after a lost response creates a second subscription; keep the returned `id` and stop an interval example with `DELETE /_mock/examples/{id}`.

## x-mock-skip

**Location**: OAS example object

**Purpose**: Skips the example from mocking.

**Example**:
```yaml
examples:
  first:
    x-mock-skip: true
    # ... example data
```

## x-mock-set-state

**Location**: OAS example object

**Purpose**: Sets server state that can be used later as a condition in `x-mock-match`. Runtime expressions are available in keys and values.

**Example**:
```yaml
examples:
  first:
    x-mock-set-state:
      state-plain-key: '{$request.body.param}'
      'state-mixed-{$request.cookie.some}': plain value
      '{$request.cookie.some}': plain value
      state-obj-key:
        value:
          complex-param: complex value
      state-counter-key:
        increment: 1
      deleted-state-key: null
```

### Keys are dot-paths

A key is a path on write as well as on read: an unescaped `.` separates nested
segments and intermediate objects are created as needed. A backslash-escaped dot
(`\.`) is a literal dot in a single segment.

```yaml
x-mock-set-state:
  orders.account-1: [...]      # stored at state["orders"]["account-1"]
  'orders\.account-1': [...]   # stored under the literal key "orders.account-1"
```

Runtime expressions in keys are evaluated before the path is applied, so a key
can be derived from the request: `orders.{$request.path.accountId}`. Each
substituted value is escaped to stay a single path segment (a value containing
`.` does not create extra nesting), matching read-side interpolation. Only dots
are escaped; values that contain the `|` modifier separator are not supported as
dynamic path segments.

### Operators

| Operator    | Payload        | Semantics                                                        |
|-------------|----------------|------------------------------------------------------------------|
| `append`    | array          | Appends the items; a missing target is created as an array; a non-array target is skipped with a warning. |
| `merge`     | object         | Shallow top-level merge; a missing target is created as an object; a non-object target is skipped with a warning. |
| `increment` | number/string  | Atomic numeric add (non-numeric values reset to the delta).      |
| `value`     | any            | Explicit wrapper for a plain value.                              |

Operators run atomically under the state store's write lock, so concurrent
requests cannot lose an append, merge, or increment. A type conflict leaves the
state unchanged and logs a warning.

### Operator precedence

When one value map carries more than one operator key, the fixed order
`append` < `merge` < `increment` < `value` applies: the last present wins and a
warning is logged. Because `value` is last, an explicit `value` wins over any
other co-present operator; a value map with no operator is stored as a plain
object. The order is fixed because Go maps do not preserve document order.

### Dynamic keys

Nested expressions resolve before lookup, so a value can be read by a
runtime-derived key. A substituted value is escaped to stay a single path
segment, and a missing path evaluates to `null` (or a modifier-provided value)
and never fails the request:

```yaml
value:
  order: '{$state.orders.{$request.path.accountId}}'
```

A nested expression also works inside a modifier argument, e.g.
`{$state.byId|getByPath:{$request.path.accountId}}`.

State can also be read, written and cleared through the management API, which
is documented in [api/openapi.yaml](../api/openapi.yaml). State writes use a
`values` map: `POST /_mock/state` and `POST /_mock/state/` address the empty
namespace, and `POST /_mock/state/{namespace}` addresses a schema-prefixed
namespace. Each entry is a plain JSON value or one of the operators above
(`value`, `increment`, `append`, `merge`); a plain `null` deletes the key while
`{"value": null}` stores explicit `null`. Keys and values may contain runtime
expressions resolved against a pre-apply snapshot of the target namespace's
state and environment variables (dynamic key segments are escaped as a single
segment, as with `x-mock-set-state`). All entries are evaluated and validated
before any mutation: malformed JSON, missing/empty `values`, blank keys,
invalid templates/keys, and malformed operator payloads are rejected with HTTP
400 without mutating state. Entries are then applied independently under
per-key locks in unspecified order: the map is not a transaction, a runtime
target-type conflict skips that key with a warning, and partial application is
possible. The request body is limited to 1 MiB.

## x-mock-headers

**Location**: OAS/AsyncAPI example object

**Purpose**: Sets headers for a concrete example (applied on HTTP responses for OpenAPI and AsyncAPI replies). Runtime expressions are available in values.

**Example**:
```yaml
examples:
  first:
    x-mock-headers:
      Location: '{$request.query.backUrl}'
      Set-Cookie:
        - 'cookie-name={$request.body.param};'
        - 'cookie-name=second cookie;'
```

## x-mock-once

**Location**: OAS example object

**Purpose**: Makes the marked example one‑time (disposed after first match).

**Example**:
```yaml
examples:
  first:
    x-mock-once: true
    # ... example data
```

## x-rpc

**Location**: OpenAPI document root

**Purpose**: Configures an RPC gateway endpoint for routing calls by body field instead of URL path. Currently supports JSON-RPC 2.0.

**Minimal example**:
```yaml
x-rpc:
  gateway: /rpc
  protocolType: json-rpc
```

When `x-rpc` is present, all POST operations under the gateway path are treated as RPC procedures. The procedure name is derived from the field specified at `x-rpc.procedure.match`. Requests are dispatched by matching the field specified in `x-rpc.procedure.call` in the JSON-RPC request body against the procedure name.

For JSON-RPC contexts, `{$request.body.id}`, `{$request.body.method}`, and `{$request.body.params.*}` expressions evaluate against the individual call object (not the batch array), enabling per-call resolution in batch requests.

See [JSON-RPC Documentation](json-rpc.md) for full details.

# Runtime Expressions

Runtime expressions like `{$request.path.id}` are evaluated inside keys and values of mock extensions. Dot as part of a property name must be escaped: `{$request.cookie.dot\.dot}`.

Value modifiers can be specified after a `|` sign. Example: `{$request.path.param|default:not-found}`.

### Custom Modifiers

| Modifier     | Description                                                                 | Example                                           |
|--------------|-----------------------------------------------------------------------------|---------------------------------------------------|
| `default`    | Returns a default value if the provided data is empty.                      | `{$request.path.param\|default:some default value}` |
| `getByPath`  | Returns part of an object or array by a dot‑separated path.                 | `{$state.someObject\|getByPath:some.example.array.last}` |
| `toJWT`      | (stub) Returns a placeholder JWT‑like string.                               | `{$state.someObject\|toJWT}`                      |
| `add`        | Adds a finite numeric literal argument to a numeric or numeric-string base and returns a JSON number. Optional sign, decimals, exponent notation, and surrounding whitespace are accepted; missing/non-numeric bases and invalid or non-finite arguments are evaluation errors. Uses float64, so integers above 2^53 may lose precision. | `{$state.seq\|add:1}`, `{$state.depth.TONUSDT.lastUpdateId\|add:-1}` |
### Available Data

| Expression example                     | Description                                         |
|----------------------------------------|-----------------------------------------------------|
| `{$request.path.param}`                | Path parameters (declared in routes)                |
| `{$request.query.param}`               | Query string parameters                             |
| `{$request.header.header-name}`        | Request headers                                     |
| `{$request.body.param}`                | Data from request body (JSON or form)               |
| `{$request.cookie.cookieName}`         | Parsed request cookies                              |
| `{$state.someSavedParam}`              | State data (set previously with `x-mock-set-state`) |
| `{$env.ENV_VAR}`                       | Runtime environment variables                       |
| `{$event.name}` / `{$event.data}` / `{$event.<field>}` | Event identity, whole payload, and payload fields (async-driven examples) |
| `{$connection.id}` / `{$connection.channel}` / `{$connection.path}` / `{$connection.query.<key>}` / `{$connection.header.<key>}` | Per-connection matching (event delivery, and WS/SignalR reply contexts; rejected on HTTP reply registration) |
| `{$message.payload.<field>}` / `{$message.headers.<key>}` | Inbound AsyncAPI message payload and headers (where the transport supplies headers) |
| `{$channel.<param>}` | AsyncAPI channel address parameters |
