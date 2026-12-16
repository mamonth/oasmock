# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added
- Dynamic AsyncAPI reply examples via `POST /_mock/examples`: reply-context conditions (`{$request.*}`, `{$message.*}`, `{$channel.*}`), connection conditions on WS/SignalR, or no conditions now register a dynamic reply selected before static spec examples; HTTP async requests expose query, cookies, headers, path parameters, and parsed body, and SignalR `Invocation`/initial `StreamInvocation` snapshots participate in replies while subsequent stream pushes remain emission.
- Reply delivery timing and bounds: match-time payload/header rendering with delayed transport writes, atomic global one-shot consumption for dynamic and static reply examples, per-connection ordered WS/SignalR reply schedulers, per-connection pending reply cap `1024`, max reply delay `86,400,000 ms` (24h), and WebSocket close code `1013` with reason `reply queue full` on overflow; pending writes cancel on disconnect/shutdown and HTTP cancellation.
- Configurable raw WebSocket keepalive: the idle read deadline is now refreshed by every inbound frame, including control ping/pong frames, so clients that only ping (for example Binance private streams) stay connected. New options `--ws-read-idle`/`OASMOCK_WS_READ_IDLE`/`ws_read_idle` (default `60s`, `0s` disables), `--ws-read-idle-extension`, `--ws-ping-interval`, and `--ws-write-extends-read`, plus per-channel `x-ws-*` overrides. SignalR and the management stream keep their existing behavior.
- Optional HTTPS listener served alongside plain HTTP, configured with `--tls-cert`, `--tls-key`, `--tls-port` (default `8443`), `OASMOCK_TLS_*` environment variables, or flat `tls_cert`/`tls_key`/`tls_port` config keys; both listeners share routes, state, history, `wss://` channels and SignalR hubs, and TLS 1.3 is negotiated when available (TLS 1.2 minimum). TLS certificate/key loading failures exit with the new code `5`.
- Protocol-neutral async management prefix `/_mock/async/{push,consumers,disconnect}`
- Spectral-based CI validation for both management API specs (`api/openapi.yaml` sync REST + `api/asyncapi.yaml` async stream)
- Unified example injection: `POST /_mock/examples` gains `match`/`interval`/`delay` for AsyncAPI targets (runtime mirror of `x-mock-match`/`x-mock-interval`/`x-mock-delay`), with strict context-aware validation, plus `DELETE /_mock/examples/{exampleId}` to remove and cancel recurrence
- Single event resource `POST /_mock/events` firing a named event by its `name` identity (the `{$event.name}` matched by event-driven examples)
- Management WebSocket stream `/_mock/stream` with connect-time `events`/`channels` filters; pushes `event`/`push`/`consumer`/`schedule` envelopes
- Event-context matching: `{$event.name}` (identity), `{$event.data}` (whole payload) alongside `{$event.<field>}`; `{$connection.*}` per-connection recipient partition (id/channel/query/header) with broadcast fast path
- Timing extensions `x-mock-interval` (periodic emission) and `x-mock-delay` (delayed emission); `cron` is no longer an event
- Actually-fired built-in triggers `connect` (on consumer connection) and `receive` (on inbound traffic), gated by a cheap `hasSubscribers` check
- Consumers listable without a `channel` filter — flat union across all channels (raw ws + SignalR streams)

### Changed
- **BREAKING** AsyncAPI reply-context conditions (`{$request.*}`/`{$message.*}`/`{$channel.*}`, optionally with `{$connection.*}` on WS/SignalR) previously rejected with HTTP 400 now register a dynamic reply example; dynamic replies take precedence over static spec replies, so a newly accepted dynamic example can mask static examples.
- **BREAKING** Reply `delay`/`x-mock-delay` previously accepted but ignored now delays the transport write (static spec replies carrying `x-mock-delay` now delay too); reply payloads and headers (including static `x-mock-headers`/example headers) render at match time. Reply delays outside `0..86,400,000 ms`, negative, or fractional are rejected at registration/load.
- **BREAKING** HTTP AsyncAPI dynamic replies now apply validated `response.code` (100..599) and rendered `response.headers` instead of always returning 200 and ignoring headers; a user-supplied `Content-Type` wins case-insensitively over the default `application/json`, and header templates render into a fresh map per match. HTTP/WS/SignalR examples are isolated by protocol + method + channel/route pattern.
- **BREAKING** Condition keys and string values are now string templates: every closed `{$...}` token (whole-string or embedded in literal text) is interpolated before comparison; unmatched/unclosed `{$` remains literal. Rendered string operands compare with exact string equality (so `"042"` and `"42"` no longer match), while string-vs-number keeps existing numeric coercion and JSON-schema condition objects keep typed-key validation (embedded-template keys render a string). Context classification uses the same template grammar, so malformed/literal text is no longer misclassified, and unavailable sources fail closed in verbose-logged warnings without consuming one-shot examples.
- **BREAKING** `{$event.name}` identity values containing any closed `{$...}` template (whole-string or embedded, e.g. `{$state.envName}` or `order-{$state.tenant}`) are now rejected at spec load and `POST /_mock/examples` registration (HTTP 400) instead of subscribing under the literal template text or a wildcard; event conditions without a `{$event.name}` pin still use wildcard identity and may evaluate embedded templates at delivery time.
- **BREAKING** One-shot reply consumption is atomic and global across connections for dynamic and static reply examples; render errors, HTTP cancellation, and WS/SignalR disconnect/shutdown keep a selected one-shot consumed without automatic fallback.
- Request history remains inbound-oriented: async exchange records are created before any reply delay/write and are not rewritten after dynamic status/header application, cancellation, or disconnect.
- **BREAKING** Request history (`GET /_mock/requests`) now orders by a monotonic `seq` and returns newest first by default (`order=desc`; pass `order=asc` for the previous oldest-first order). `from_seq` is an exclusive direction-aware cursor, and the new `path_glob`/`path_prefix`, `protocol`, `response_code`, `body.<field>`, and `query.<field>` filters are validated with HTTP 400 on malformed input.
- **BREAKING** Management requests under `/_mock/*` are no longer recorded in request history; history items gain `seq`, `protocol`, `direction`, `resolvedPath`, and `responseCode`, and async HTTP exchanges are recorded once instead of twice.
- `AddExampleRequest` refactored into an abstract `NewExampleRequestBase` plus concrete `NewExampleRequestSync`/`NewExampleRequestAsync` schemas composed through `allOf`, selected by a `oneOf` on `AddExampleRequest` — same rejection semantics, cleaner target-kind partitioning
- The Go runtime validator for `POST /_mock/examples` is no longer hand-written: it is generated from `api/openapi.yaml` (`components.schemas.AddExampleRequest`) by `gen-control-schema`, keeping the OpenAPI document the single source of truth (regenerate with `make generate`, freshness enforced in CI)
- Each RPC procedure's own path is now mounted as a route, so a procedure may
  be invoked at `/rpc/users/123` as well as at the gateway; path parameters
  resolve through chi via the procedure's brace-form pattern (RS.JRP.34)
- Recurring delivery moved off the schedule endpoint onto `interval` on `/_mock/examples`
- `AddExampleRequest` is now a `oneOf` two-branch schema (sync `path` vs async `channel`) rejecting mixed targeting
- Delivered/scheduled messages are templated at emission time so `{$event.*}`/`{$state.*}`/`{$env.*}` resolve against current state
- **BREAKING** `POST /_mock/events` drops the required `type: "fire"` discriminator and renames the identity field `event` → `name` (request becomes `{name, payload, delay, global}`, success response becomes `{success, name}`); a body missing `name` is rejected with 400
- **BREAKING** `POST /_mock/async/push` → `POST /_mock/async/messages` (same body `{channel, connectionId, payload, delay}`)
- **BREAKING** `POST /_mock/async/disconnect` → `DELETE /_mock/async/consumers/{connectionId}`; the consumer id moves from the body to the path and the optional close control (`code`, `reason`, `abrupt`) becomes query parameters (no request body)

### Removed
- Deprecated alias endpoints `POST /_mock/ws/push`, `GET /_mock/ws/consumers`, `POST /_mock/ws/disconnect` and `POST /_mock/events/fire`; the canonical `/_mock/async/*` and `POST /_mock/events` surface is the only way to reach those behaviors and any legacy `/_mock/ws/*` path answers a plain 404
- The schedule 410 stubs `POST /_mock/ws/schedule` and `DELETE /_mock/ws/schedule/{pushId}`
- The `x-send-events` extension mapping shim — a message example is classified solely by its `x-mock-match`/`x-mock-interval`/reply trigger; a spec still carrying the key loads without error and the key is silently ignored

### Changed
- Global `--delay` now defaults to `0 ms`, applies to every mocked response/push (HTTP, WS, SignalR, event/periodic emissions, RPC) as a base value, is overridden by a declared local delay in either direction (including explicit `0`), and no longer applies to sync or async management endpoints; RPC batches wait the maximum effective delay across calls.
- `x-mock-delay` and management `delay` accept Go duration strings (`1500ms`, `2s`, `1m`) rounded to whole milliseconds in addition to integer milliseconds; `delay` works on sync OpenAPI/RPC examples too. Reply/response examples support `x-mock-drop` / top-level `drop` (`reset|close`), with delay running before drop and drop suppressing status/headers/body.
- Request history items expose `delay` (ms) when applied and record `responseCode: 0` for dropped exchanges; no `durationMs`/`responseWritten`/`drop` fields are added and request-stream remains out of scope.

### Fixed
- `x-mock-delay` now actually delays an async emission and a send-reply write (it was parsed but never applied); a `connect` welcome honors it too
- Dynamic example rendering no longer mutates or leaks stored response headers across requests (fresh rendered header map per match)
- WS receive connect snapshots are not replaced by conditioned dynamic reply examples while unconditional dynamic examples retain the legacy override
- Raw WebSocket frames do not invent per-message headers; `{$message.headers.*}` fails closed there and upgrade metadata remains under `{$connection.*}`
- A runtime async `match` without an `{$event.*}` reference is rejected with 400 instead of silently registering nothing
- `DELETE /_mock/examples/{exampleId}` now also removes sync (OpenAPI) dynamic examples, not only async-driven ones
- The `/_mock/stream` ping keepalive goroutine no longer leaks past the connection's lifetime
- Schema registration is atomic: a load/classification error from any example aborts the whole schema without leaking already-started interval jobs
- A periodically driven example is single-trigger — declaring `x-mock-interval` together with any `x-mock-match` is rejected at load (previously the match was silently dropped at delivery), and period examples honor `x-mock-skip`
- An `{$event.name}` identity whose value is itself a runtime expression is rejected at load instead of registering a subscription key that could never match (matches without an identity pin stay wildcard)
- Timing extensions require integer milliseconds: fractional `x-mock-interval`/`x-mock-delay` values are load errors rather than silently truncated
- A panicking interval delivery is recovered: the job is unregistered and logged instead of silently losing its cadence
- SignalR built-in `connect`/`receive` use a deterministic default channel address instead of map-iteration order for multi-channel hubs
- Periodic deliveries now emit `push` envelopes and built-in `connect` fires emit `event` envelopes to `/_mock/stream` subscribers; `schedule` `started`/`stopped` envelopes carry the same example identity, channel and interval so clients can correlate them
- SignalR upgrades now capture query/headers so `{$connection.query.*}`/`{$connection.header.*}` resolve for hub connections too
- `{$event.*}`/`{$connection.*}` condition values pre-resolve at delivery; condition keys and string values are string templates in every context (including reply), with closed `{$...}` tokens interpolated, unmatched/unclosed `{$` kept literal, rendered strings compared exactly, and unavailable sources failing closed
- Docker image `/app/oasmock` is now marked executable — GitHub artifact downloads strip exec bits, breaking `ENTRYPOINT` in the published image
- CI-built binaries are now statically linked (`CGO_ENABLED=0`) — previously `linux/amd64` was dynamically linked against glibc, causing `exec /app/oasmock: no such file or directory` in the `distroless/static` image
- Release Docker image is now smoke-tested (starts and serves the control API) before it is pushed to Docker Hub, via a shared `smoke-test-image` action also used by the PR `docker-build` check
- `api/openapi.yaml` was an invalid OpenAPI document (array schemas missing `items`), causing the server to exit at startup and the Docker smoke test to fail with connection refused; now fixed and covered by a loader test
- Docker smoke test now waits for server readiness with a retry loop and dumps container logs on failure for diagnosis

## [0.1.0] - Initial Release

### Added
- Initial release of OASMock - OpenAPI mock server
- Support for OpenAPI 3.0 schemas with custom extensions
- Runtime expression evaluation with modifiers
- CLI with environment variable support
- Management HTTP API for dynamic examples and request history
- State management and request history recording
- CORS support and configurable request delays