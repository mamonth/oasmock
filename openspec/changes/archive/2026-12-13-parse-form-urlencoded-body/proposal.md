# Proposal

## Why

APIs such as Binance send request bodies as `application/x-www-form-urlencoded`, but the mock server only JSON-decodes bodies. As a result, runtime expressions like `{$request.body.newClientOrderId}` resolve to nothing for form requests, and `GET /_mock/requests` exposes the body as one opaque raw string instead of named fields. Mock authors cannot template form-based API responses today.

## What Changes

- Parse `application/x-www-form-urlencoded` request bodies into a `map[string]any` used by runtime expressions and request history. Detection is via `Content-Type` (case-insensitive media type, charset and other parameters ignored).
- Parsing rules: a single value becomes a string, a repeated key becomes an array, values are URL-decoded (`+` and `%XX`), and an empty value becomes `""`.
- Apply OpenAPI-schema-driven type coercion to parsed form fields (integer, number, boolean, array items). When no type is declared for a field, or the value cannot be converted, the value stays a string.
- Schema source: the operation's request-body schema for the request's media type; when absent, fall back to any declared request-body schema (for example `application/json`).
- Request history: `body` becomes the parsed representation (form map or JSON value), and a new additive `rawBody` field carries the original body text. JSON and body-less requests keep their current behavior; form `body` changes from a raw string to a parsed map (documented, non-silent change, compensated by `rawBody`).
- JSON requests, RPC (`callBody` pre-decoded), async exchanges, and body-less requests are unchanged.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `mock-server-core`: runtime expression evaluation gains form-urlencoded body parsing and schema-driven type coercion; request history recording notes the parsed form body.
- `management-api`: request history item structure gains a parsed form body and a `rawBody` field.

## Impact

- `internal/server/server_http.go`: `requestHistoryMiddleware` and `buildRequestSource` (form branch, schema lookup, capture typed parse for history).
- `internal/server/server_requests.go`: `recordsToAPIResponse` emits parsed `body` plus `rawBody`.
- `internal/history/history.go`: `RequestRecord` carries the typed parse for the history read path.
- New helper and unit tests under `internal/server/`; integration coverage under `test/`.
- No new dependencies (stdlib `mime`, `net/url`, `strconv`, existing `kin-openapi`).
