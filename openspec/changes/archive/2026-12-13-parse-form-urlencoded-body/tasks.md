# Tasks

## 1. Shared form parser

- [x] 1.1 Add `internal/server/request_body.go` with `mediaTypeOf`/`isFormURLEncoded` (via `mime.ParseMediaType`, case-insensitive, charset ignored) and `parseFormValues` (`url.ParseQuery`; single → string, repeated → `[]any`, empty → `""`, best-effort on malformed escapes). Verify with unit tests for `+`/`%XX`, repeated keys, `k=`, mixed-case `Content-Type`, `charset` parameter, and malformed encoding.
- [x] 1.2 Add `internal/server/request_body_test.go` table-driven tests (Gherkin comments + `RS.MSC.54`–`RS.MSC.57`) covering the parse-shape and content-type rules; run `go test ./internal/server/ -run TestParseForm` and confirm green.

## 2. Schema type coercion (S2)

- [x] 2.1 Implement `formSchemaFor(op, mediaType)` with the S2 fallback order (request media type → `application/json` → sorted first declared media with a schema) and `coerceFormValues`/`coerceScalar` for integer (`int64`), number (`float64`), boolean (`bool`), and array items, using `Types.Includes` for multi-type schemas. Verify with unit tests covering each type, unconvertible values → string, missing type → string, and schema fallback (`RS.MSC.58`–`RS.MSC.60`).
- [x] 2.2 Verify a single value for an array-typed field stays a string and that `$ref` schemas resolve via `SchemaRef.Value`; run `go test ./internal/server/ -run TestCoerceForm` and confirm green.

## 3. Wire parsing and typed history capture

- [x] 3.1 Change `buildRequestSource` (`internal/server/server_http.go`) to accept `*RouteMapping`, branch on `isFormURLEncoded` → `parseFormBody`, keep JSON/empty behavior, and write the parsed body into an optional request-context cell. Add the cell type/accessors and install it in `requestHistoryMiddleware`; pass `mapping` from `selectAndGenerateResponse`. Verify with unit tests for form → typed map, JSON → object, no body → nil, and cell population.
- [x] 3.2 Add `ParsedBody any \`json:"-"\`` to `internal/history/history.go` `RequestRecord` and set it from the cell in the middleware after `next.ServeHTTP`; confirm JSON-RPC (`callBody` path) and async records remain unaffected via existing tests (`go test ./internal/server/ -run 'TestHandle|TestRecords|TestRPC'`).

## 4. History API output

- [x] 4.1 Update `recordsToAPIResponse` (`internal/server/server_requests.go`) to emit `body` from `ParsedBody` with a read-time fallback (form structural parse by stored `Content-Type`, else JSON, else string) and add `rawBody` when a body exists. Verify by extending `TestRecordsToAPIResponse` with a form record asserting parsed fields and `rawBody`, while JSON/plain/no-body assertions still pass; run `go test ./internal/server/ -run TestRecordsToAPIResponse`.
- [x] 4.2 Confirm body-less history omits `rawBody` and JSON `body` is unchanged (`RS.MAPI.40`–`RS.MAPI.42`); run the management history tests and `go test ./internal/server/`.

## 5. Integration and validation

- [x] 5.1 Add an integration test (under `test/`, skipped in short mode per project standards) that registers a dynamic example using `{$request.body.newClientOrderId}` and `{$request.body.quantity}` on a POST route, sends `newClientOrderId=abc&quantity=1.5&side=SELL`, and asserts the rendered values; then queries `GET /_mock/requests` and asserts parsed `body` fields and `rawBody`. Verify with `make test-integration` (or `go test ./test/...`).
- [x] 5.2 Run `make lint` and `go vet ./...`; fix any findings. Confirm all new spec scenarios `RS.MSC.54`–`RS.MSC.60` and `RS.MAPI.40`–`RS.MAPI.42` have corresponding tests.
- [x] 5.3 Run `openspec validate parse-form-urlencoded-body --strict` and confirm the change validates.

## Workflow follow-up

- Archive the change after review and a green full test run.
