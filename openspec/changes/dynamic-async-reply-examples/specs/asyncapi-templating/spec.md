# Spec Delta

## ADDED Requirements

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
