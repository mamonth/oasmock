# Design

## Context

See `proposal.md` for motivation and the specs under `specs/` for requirements.

Today the request body is handled in two independent places:

- `requestHistoryMiddleware` (`internal/server/server_http.go`) reads the raw bytes, stores them on `RequestRecord.Body`, and restores the reader.
- `buildRequestSource` (`internal/server/server_http.go`) re-reads the body and JSON-decodes it into `runtime.RequestSource.Body`, which drives `{$request.body.*}` expressions.
- `recordsToAPIResponse` (`internal/server/server_requests.go`) later converts `RequestRecord.Body` for `GET /_mock/requests`, trying JSON and otherwise keeping a raw string.

Constraints that shape the approach:

- `RequestSource.Body` is `any` and `getNested` already traverses `map[string]any` and arrays, so the runtime package needs no change.
- The history middleware runs before routing and has no access to the matched OpenAPI operation, so it cannot apply schema typing by itself.
- The mock handler (`selectAndGenerateResponse`) does have `RouteMapping.Operation`, which exposes the request-body schema.
- JSON-RPC passes a pre-decoded `callBody` and must remain untouched. Async exchanges build their own records and must remain untouched.

## Goals / Non-Goals

**Goals:**

- Decode form-urlencoded bodies for expressions and history using one shared parser.
- Apply OpenAPI-schema type hints to form fields with a string fallback.
- Make history show the same typed parse the templates see, plus the original text as `rawBody`.
- Keep JSON, RPC, async, and body-less behavior unchanged.

**Non-Goals:**

- `multipart/form-data` and nested object form notation (`a[b]=c`).
- Schema validation of form bodies (typing is best-effort coercion only).
- Changing JSON number typing (encoding/json behavior stays as-is).

## Decisions

### D1: One shared pure parser, dispatched by `Content-Type`

Add `internal/server/request_body.go` with pure helpers:

- `mediaTypeOf` / `isFormURLEncoded` using `mime.ParseMediaType` — case-insensitive media type, ignore charset and other parameters. A missing or unparseable `Content-Type` is not form.
- `parseFormValues(raw)` using `url.ParseQuery` — single value → string, repeated key → `[]any` of strings, empty value → `""`. On malformed percent-encoding, use the partial map `url.ParseQuery` returns; return nil only when nothing could be parsed. Callers handle empty or absent bodies before parsing.
- `parseFormBody(raw, op, mediaType)` = `parseFormValues` + `coerceFormValues`.

Both `buildRequestSource` and `recordsToAPIResponse` call this parser, so parsing logic exists once (avoids drift between templates and history).

*Alternative:* parse form only in `buildRequestSource` and duplicate in history — rejected (duplicated rules, easy to diverge).

### D2: Schema type hints with S2 fallback

Resolve the schema in `formSchemaFor(op, mediaType)`:

1. `op.RequestBody.Value.Content[mediaType].Schema.Value` when present.
2. Fallback (S2): `application/json` schema.
3. Fallback: the first declared request-body media type in sorted key order that has a schema.

Rationale: Binance-style specs often describe the order as JSON while clients send form; JSON-schema types still describe the same scalar fields.

Coercion (`coerceFormValues`) is applied only to form bodies, never to JSON (which is already typed):

| Schema type | Result | On failure |
|---|---|---|
| integer | `int64` | string |
| number | `float64` | string |
| boolean | `bool` | string |
| string / no type / object / oneOf / anyOf | string | — |
| array | `[]any` with items coerced by `items` | string items |

- Multi-type schemas (e.g. `["integer","null"]`) use `Types.Includes`, not `Types.Is`.
- A single value for an array-typed field stays a string, preserving the parse-shape rule "one value → string"; arrays are coerced only when the request repeated the key.
- `$ref` schemas are read through `SchemaRef.Value` (already resolved by the loader).

### D3: Consistent typed history via a request-context cell

The history middleware installs a mutable `requestBodyCell` into the request context before calling `next`. `buildRequestSource` writes the parsed `RequestSource.Body` into that cell when it decodes the real HTTP body (not the RPC `callBody`). After `next` returns, the middleware copies the cell into a new `RequestRecord.ParsedBody` field.

`recordsToAPIResponse` then uses:

- `body = rec.ParsedBody` when set;
- otherwise a read-time fallback keyed on `rec.Headers` `Content-Type`: form → `parseFormValues` (no schema available), else JSON, else raw string. This covers records that never pass through `buildRequestSource` (async, RPC, management requests).

Rationale: the parse result is computed once and history matches what templates see. The fallback keeps non-OpenAPI records working.

*Alternative:* read-time-only structural parse for history — rejected (history would show strings where templates show typed numbers, violating the "consistent" decision).

### D4: History fields — `body` parsed, `rawBody` raw

`GET /_mock/requests` items gain `rawBody = string(rec.Body)` when a body exists. For form requests `body` becomes a map instead of the raw string; this is the intended, documented behavior change and `rawBody` preserves the original text. JSON `body` and body-less `body: null` are unchanged. Adding `rawBody` is additive for existing consumers.

## Risks / Trade-offs

- [Form `body` changes type in history from string to map] → documented; `rawBody` retains the original; JSON/plain/no-body unaffected.
- [Schema fallback to JSON may coerce a field the form spec treats differently] → conversion only succeeds for well-formed scalars; failures fall back to string, so worst case is a string value.
- [Context cell adds a small coupling between middleware and handler] → the cell is optional; `buildRequestSource` and history both work when it is absent (fallback path).
- [Malformed percent-encoding] → best-effort partial parse; unresolvable body falls back to current behavior.
- [Extra parse per request] → bounded by the existing 1 MB body limit and skipped for body-less requests.

## Migration Plan

Purely additive at the API level (`rawBody`). No data migration. Rollback is removing the new field/behavior; stored history holds raw bytes only, so no persisted state is affected.
