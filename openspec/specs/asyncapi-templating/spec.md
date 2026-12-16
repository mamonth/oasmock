# asyncapi-templating Specification

## Purpose
Runtime-expression evaluation, x-mock-* example selection, state mutation and history recording for AsyncAPI message examples, identical to the OpenAPI pipeline.
## Requirements
### Requirement: Event data source in message templates
The mock server SHALL expose event payload data to subscribed AsyncAPI message examples as the `{$event.*}` data source, evaluated at emission time.

#### Scenario RS.ATM.17: Evaluating an event payload expression
- **WHEN** a message example subscribed to an event (per `event-driver` RS.EVT.22) references `{$event.orderId}`
- **AND** the fired event's payload contains key `orderId`
- **THEN** the expression evaluates to that event payload value at emission time

#### Scenario RS.ATM.18: Sequence/pacing via state and interval
- **WHEN** a mock consumer needs monotonic sequence numbers or paced delivery for a stream
- **THEN** the server supports it with `x-mock-set-state` counters referenced via `{$state.*}` and a periodically driven `x-mock-interval` example (per `event-driver` RS.EVT.26); no dedicated sequence engine is required

### Requirement: Runtime expression evaluation on message examples
The mock server SHALL evaluate runtime expressions in AsyncAPI message examples using the same evaluator used for OpenAPI, exposing protocol-relevant data sources: the incoming message payload, headers, the channel address, server state, environment, and event payloads.

#### Scenario RS.ATM.1: Evaluating payload expression
- **WHEN** a message example contains expression `{$message.payload.id}`
- **AND** the client message payload contains property `id`
- **THEN** the expression evaluates to that property value

#### Scenario RS.ATM.2: Evaluating header expression
- **WHEN** a message example contains expression `{$message.header.trace}`
- **AND** the client message carries header `trace`
- **THEN** the expression evaluates to the header value

#### Scenario RS.ATM.3: Evaluating channel parameter expression
- **WHEN** a message example contains expression `{$channel.sid}`
- **AND** the channel defines parameter `sid` captured from the address
- **THEN** the expression evaluates to the captured parameter value

#### Scenario RS.ATM.4: Evaluating state expression
- **WHEN** a message example contains expression `{$state.counter}`
- **AND** state for the schema contains key `counter`
- **THEN** the expression evaluates to the stored value

#### Scenario RS.ATM.5: Evaluating environment expression
- **WHEN** a message example contains expression `{$env.SERVICE_NAME}`
- **AND** the environment variable `SERVICE_NAME` is set
- **THEN** the expression evaluates to the environment variable value

### Requirement: x-mock-match example selection
The mock server SHALL select AsyncAPI message examples using the `x-mock-match` extension (with legacy `x-mock-params-match` handling) evaluated against the incoming message, mirroring OpenAPI behavior.

#### Scenario RS.ATM.6: Selecting message example by x-mock-match
- **WHEN** multiple message examples exist and exactly one has `x-mock-match` conditions satisfied by the client message
- **THEN** the server selects that example

#### Scenario RS.ATM.7: Selecting first example with no conditions
- **WHEN** an operation has multiple message examples without `x-mock-match`/`x-mock-params-match`
- **THEN** the server selects the first example (by AsyncAPI definition order)

#### Scenario RS.ATM.8: x-mock-match overrides deprecated alias
- **WHEN** a message example has both `x-mock-match` and `x-mock-params-match`
- **THEN** only `x-mock-match` is considered and a deprecation error is written to stderr

### Requirement: x-mock-skip and x-mock-once on message examples
The mock server SHALL honor `x-mock-skip` and `x-mock-once` on AsyncAPI message examples with the same semantics as OpenAPI.

#### Scenario RS.ATM.9: Skipping a message example
- **WHEN** a message example has `x-mock-skip: true`
- **THEN** the server skips that example during selection

#### Scenario RS.ATM.10: One-time message example removal
- **WHEN** a message example with `x-mock-once: true` is selected
- **THEN** the server removes it from future consideration

### Requirement: State mutation via x-mock-set-state
The mock server SHALL apply `x-mock-set-state` from a matched AsyncAPI message example to the schema's state namespace, including increment and delete semantics.

#### Scenario RS.ATM.11: Setting state from message example
- **WHEN** a selected message example has `x-mock-set-state` containing key-value pairs
- **THEN** the server updates the schema state with those pairs

#### Scenario RS.ATM.12: Incrementing state from message example
- **WHEN** `x-mock-set-state` contains `{ counter: { increment: 1 } }`
- **AND** previous `counter` value is a number
- **THEN** the server increments `counter` by 1

#### Scenario RS.ATM.13: Deleting state key from message example
- **WHEN** `x-mock-set-state` contains `key: null`
- **THEN** the server removes `key` from state

### Requirement: x-mock-headers on message responses
The mock server SHALL apply `x-mock-headers` from a matched AsyncAPI message example to the outgoing message/response envelope.

#### Scenario RS.ATM.14: Response headers from message example
- **WHEN** a selected message example has `x-mock-headers`
- **THEN** the server includes those headers in the outgoing message/response

### Requirement: State and history integration for AsyncAPI traffic
Message handling SHALL record request/response history records for every AsyncAPI transport and use the same state store as OpenAPI traffic, keeping each AsyncAPI schema isolated in its own namespace.

#### Scenario RS.ATM.15: Recording AsyncAPI message exchanges in history
- **WHEN** a message is processed against an AsyncAPI channel over HTTP, WebSocket, or SignalR
- **THEN** the exchange is recorded exactly once with channel/address, headers, payload, timestamp, protocol, direction, and resolved path

#### Scenario RS.ATM.16: AsyncAPI state namespace isolation
- **WHEN** multiple AsyncAPI schemas are served
- **THEN** each schema's `x-mock-set-state` writes go to its own isolated state namespace

#### Scenario RS.ATM.19: Inbound exchange metadata
- **WHEN** an inbound AsyncAPI message is recorded
- **THEN** the record carries `protocol` (`http`, `ws`, or `signalr`), `direction="in"`, and the concrete `resolvedPath`

#### Scenario RS.ATM.20: Outbound push metadata
- **WHEN** a server-initiated message is delivered to WebSocket or SignalR consumers
- **THEN** a record is added with `direction="out"`, the consumer's protocol, the channel address, and the pushed payload

#### Scenario RS.ATM.21: AsyncAPI HTTP exchange is recorded once
- **WHEN** an AsyncAPI HTTP channel is invoked
- **THEN** exactly one history record is produced, with no separate HTTP-middleware record

#### Scenario RS.ATM.22: SignalR invocation recorded
- **WHEN** a SignalR hub invocation or stream item is processed
- **THEN** the exchange is recorded with `protocol="signalr"`

### Requirement: Reply-path match context and rendering
AsyncAPI reply `x-mock-match` SHALL evaluate reply contexts against inbound message/request, channel parameters, and WS/SignalR connection metadata; raw WS frames do not invent headers. Condition keys/string values are string templates: closed `{$...}` tokens are interpolated and rendered strings compare exactly (string-vs-number keeps numeric coercion; schema objects keep typed keys). Missing sources fail closed without consuming `once`; one-shot consumption is atomic and global.

#### Scenario RS.ATM.25: Reply-path conditions resolve inbound contexts
- **WHEN** a reply example has conditions on `{$message.payload.method}`, `{$channel.id}`, and `{$request.*}` (e.g. `{$request.query.tenant}` or `{$request.header.x-tenant}`) and an inbound HTTP or WS message supplies those values
- **THEN** the conditions are evaluated against the inbound message, channel parameters, and request context before selecting the example

#### Scenario RS.ATM.26: Raw WebSocket frames expose no message headers
- **WHEN** a raw WebSocket reply example references `{$message.headers.*}`
- **THEN** the expression source is unavailable and the condition fails closed; upgrade headers remain available only through `{$connection.header.*}` on WS/SignalR

#### Scenario RS.ATM.27: One-shot reply is global and atomic across connections
- **WHEN** two connections send messages matching the same `once` reply example concurrently
- **THEN** exactly one connection consumes and receives that reply example, the other falls through to the next matching example, and the same atomic rule applies to static spec reply examples

#### Scenario RS.ATM.28: Reply condition string templates are evaluated
- **WHEN** a reply condition contains a string template on either side, such as `{"pre-{$message.payload.kind}": "pre-1"}`, `{"type": "{$message.payload.type}"}`, `{"{$message.payload.type}": "type"}` with inbound payload `{"type":"type"}`, or `{"{$message.payload.type}": "subscribe"}` with payload `{"type":"subscribe"}`
- **THEN** every closed `{$...}` template is interpolated into the surrounding string, rendered string operands compare with exact string equality, and strings without `{$...}` are compared as literal strings rather than interpolation

#### Scenario RS.ATM.29: Non-match or evaluation failure does not consume once
- **WHEN** a `once` reply example's condition references an unavailable source (including an embedded template), evaluates false, and falls through to another example
- **THEN** the once example is not marked consumed; it remains eligible for a later matching request

#### Scenario RS.ATM.30: HTTP request fields populate the reply context
- **WHEN** an HTTP async request arrives with query parameter `tenant=acme`, header `X-Tenant: acme`, cookie `session=s1`, and JSON body `{"kind":"subscribe"}`
- **THEN** reply conditions can resolve `{$request.query.tenant}`, `{$request.header.x-tenant}`, `{$request.cookie.session}`, `{$request.body.kind}`, `{$message.payload.kind}`, and `{$message.headers.x-tenant}` consistently

#### Scenario RS.ATM.31: Embedded template reply conditions compare as strings
- **WHEN** a reply condition uses embedded templates on both sides with numerically equal but textually different payload values (e.g. payload `{"pad":"042","plain":"42"}` and condition `{"{$message.payload.pad}": "{$message.payload.plain}"}`), or compares a string with a number
- **THEN** rendered string operands use exact string equality (no match for `"042"` vs `"42"`), while string-vs-number keeps existing numeric coercion and matches

