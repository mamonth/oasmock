# Spec Delta

## ADDED Requirements

### Requirement: Reply-path match context and rendering
AsyncAPI reply `x-mock-match` SHALL evaluate reply contexts against inbound message/request, channel params, request context, and (WS/SignalR) connection metadata; raw WS frames do not invent message headers. HTTP async requests expose query, cookies, headers, path, and body. Full-expression condition values are evaluated before comparison; missing sources fail closed without consuming `once`. One-shot consumption is atomic and global across connections.

#### Scenario RS.ATM.19: Reply-path conditions resolve inbound contexts
- **WHEN** a reply example has conditions on `{$message.payload.method}`, `{$channel.id}`, and `{$request.*}` (e.g. `{$request.query.tenant}` or `{$request.header.x-tenant}`) and an inbound HTTP or WS message supplies those values
- **THEN** the conditions are evaluated against the inbound message, channel parameters, and request context before selecting the example

#### Scenario RS.ATM.20: Raw WebSocket frames expose no message headers
- **WHEN** a raw WebSocket reply example references `{$message.headers.*}`
- **THEN** the expression source is unavailable and the condition fails closed; upgrade headers remain available only through `{$connection.header.*}` on WS/SignalR

#### Scenario RS.ATM.21: One-shot reply is global and atomic across connections
- **WHEN** two connections send messages matching the same `once` reply example concurrently
- **THEN** exactly one connection consumes and receives that reply example, the other falls through to the next matching example, and the same atomic rule applies to static spec reply examples

#### Scenario RS.ATM.22: Reply condition value expressions are evaluated
- **WHEN** a reply condition value is a full runtime-expression string such as `{"type": "{$message.payload.type}"}` and the inbound payload is `{"type":"subscribe"}`
- **THEN** the server evaluates the value expression and compares `"subscribe"` to the evaluated payload value, rather than comparing the literal expression text

#### Scenario RS.ATM.23: Non-match or evaluation failure does not consume once
- **WHEN** a `once` reply example's condition references an unavailable source or evaluates false, and it falls through to another example
- **THEN** the once example is not marked consumed; it remains eligible for a later matching request

#### Scenario RS.ATM.24: HTTP request fields populate the reply context
- **WHEN** an HTTP async request arrives with query parameter `tenant=acme`, header `X-Tenant: acme`, cookie `session=s1`, and JSON body `{"kind":"subscribe"}`
- **THEN** reply conditions can resolve `{$request.query.tenant}`, `{$request.header.x-tenant}`, `{$request.cookie.session}`, `{$request.body.kind}`, `{$message.payload.kind}`, and `{$message.headers.x-tenant}` consistently
