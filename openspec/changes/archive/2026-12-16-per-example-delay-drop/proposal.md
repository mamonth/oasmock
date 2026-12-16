# Proposal

## Why

Tests need deterministic request-scoped latency and abrupt connection failures: a single example must delay an HTTP response, WS/SignalR reply, push, or RPC call; another must reset or cleanly close the transport. Today `x-mock-delay` applies only to AsyncAPI reply/emission paths, `POST /_mock/examples` rejects `delay` on OpenAPI targets, the global `--delay` is a blanket HTTP middleware that also delays management routes, and there is no way to drop a connection.

The recent dynamic-async-reply work already provides the reply scheduler and per-reply delay infrastructure; this change completes the unified delay model and adds drop semantics without breaking the existing external API.

## What Changes

- Unify delay: `x-mock-delay` in specs and top-level `delay` in `POST /_mock/examples` are one concept across HTTP responses, WS/SignalR replies, event/push emissions, and RPC calls. Accept integer milliseconds or a Go duration string (`1500ms`, `2s`, `1m`) rounded to whole milliseconds; keep the existing validation bounds.
- Local delay overrides global delay in either direction, including explicit `delay: 0` cancelling a non-zero global delay. Presence of local delay is tracked explicitly.
- Global `--delay` defaults to `0` and acts as the base delay for every mocked response/push message, but never for management endpoints (sync or async). RPC batches wait the maximum effective delay across calls.
- Add `drop: reset | close` (spec `x-mock-drop`, management top-level `drop`) for reply/response examples on HTTP, raw WS, SignalR, and RPC. `delay` runs before `drop`; drop suppresses status/body/headers. `reset` aborts without a close frame (TCP RST where possible), `close` performs a clean close (HTTP FIN, WS close frame). `hang` remains out of scope.
- Update request history minimally: expose the effective `delay`; a dropped exchange records `responseCode: 0`. No `durationMs`, `responseWritten`, `drop`, or request-stream changes.
- **BREAKING (behavioral):** global `--delay` default changes from 100 ms to 0; global delay no longer applies to management routes; global delay now also applies to mocked WS/SignalR/push emissions; `x-mock-delay` on OpenAPI sync/RPC examples becomes effective; top-level `delay` is accepted on sync targets (supersedes the old async-only rejection).

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `extensions`: duration-string delay parsing with ms rounding, `x-mock-drop` validation, and unified delay/drop semantics for OpenAPI and AsyncAPI examples.
- `mock-server-core`: global delay default 0 and scope over all mocked responses/pushes excluding management; local delay override including zero; HTTP drop reset/close transport behavior.
- `management-api`: top-level `delay` accepts duration strings and works for sync targets; top-level `drop`; validation; history `delay` field and `responseCode: 0` for drops.
- `asyncapi-protocols`: effective delay and drop reset/close for AsyncAPI HTTP, raw WS, and SignalR replies, ordered scheduling, and cancellation on disconnect/shutdown.
- `asyncapi-management`: global delay excluded from async management endpoints while explicit management `delay` fields keep their meaning.
- `event-driver`: global delay as base for event/push emissions with local `x-mock-delay` override.
- `json-rpc`: delay and drop behavior for RPC calls, including maximum delay and drop precedence for batches.
- `signalr-hub-runtime`: drop reset/close on inbound SignalR replies and initial stream snapshots, and effective delay behavior.

## Impact

- Code: `internal/extensions` (delay/drop parsing and validation), `internal/server` (response/reply pipelines, management validation, RPC handling, HTTP/WS/SignalR adapters, event delivery, history recorder, shutdown context), `cmd/oasmock/mock.go` (default delay 0), `api/openapi.yaml` and generated `add_example_request_schema_gen.go`.
- Docs/tests: `docs/extensions.md`, CLI/server tests for tighter delay windows, unit/integration coverage for delay override, drop, management exclusion, RPC batch, history fields, and shutdown cancellation.
- Prerequisite: the completed but not yet synced OpenSpec change `dynamic-async-reply-examples` should be archived/synced before this change, since its reply-delay infrastructure and spec deltas are already present in code.
- Out of scope: `hang`, `hangMs`, request-stream (`R9`), HTTP/2 RST specifics, and SDK implementation (`oasmock-sdk`).
