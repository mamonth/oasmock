# Proposal

## Why

Raw WebSocket channels use a hard-coded absolute read deadline (`wsReadIdleBounds = 60s`) that is refreshed only by data frames. gorilla/websocket never returns control frames from `ReadMessage`, so clients that only send WebSocket pings (for example Binance private streams pinging every 60s) are disconnected after roughly one minute even though they are perfectly healthy. SignalR avoids this only because it exchanges data frames.

## What Changes

- Make the raw WebSocket read-idle bound configurable, with a default of `60s`. `0s` explicitly disables idle reaping.
- Extend the read deadline on **any** inbound frame, including control ping/pong frames, by installing ping/pong handlers that refresh the deadline while still answering pings with pongs.
- Add an optional idle **extension/grace** value (`effective deadline = idle + extension`) to clear the boundary when a client pings at exactly the idle interval.
- Add an optional server-initiated WebSocket ping with a configurable interval; client pongs refresh the read deadline.
- Add an optional "server write extends read deadline" behavior, disabled by default (writing to a peer does not prove it is alive; enabling it keeps pure listeners connected while the server pushes data).
- Allow per-channel overrides on AsyncAPI channels via `x-ws-read-idle`, `x-ws-read-idle-extension`, `x-ws-ping-interval`, and `x-ws-write-extends-read`, parsed from the raw document. Precedence: channel extension > global config > built-in default.
- Expose every knob through YAML (`.oasmock.yaml`), environment variables (`OASMOCK_WS_*`), and CLI flags (`--ws-*`). Durations must be Go duration strings (`90s`, `5m`); unparseable, non-duration, or negative values fail startup.
- Leave SignalR connections (`signalr_conn.go`) and the management stream (`/_mock/stream`) on their existing 60s behavior.

## Capabilities

### New Capabilities

- `ws-keepalive`: Connection-liveness behavior for raw AsyncAPI WebSocket channels: configurable idle read deadline extended on every inbound frame (including control frames), optional grace extension, optional server ping, optional write-triggered extension, and per-channel overrides through `x-ws-*` extensions.

### Modified Capabilities

- `cli`: New `--ws-read-idle`, `--ws-read-idle-extension`, `--ws-ping-interval`, and `--ws-write-extends-read` options with matching `OASMOCK_WS_*` environment variables and flat `ws_*` configuration keys, plus validation that rejects invalid or negative durations before the server starts.

## Impact

- `internal/server`: `Config` gains a WebSocket keepalive section; `wsProtocolAdapter` resolves global defaults overlaid with per-channel values; `wsWriter` can refresh the read deadline on writes; the read loop installs ping/pong handlers instead of relying on unreachable control-frame branches.
- `internal/asyncapi`: neutral `Channel` model gains optional keepalive fields, captured by re-parsing the raw document (the backing parser does not expose channel extensions).
- `internal/loader`: `RouteMapping` carries the per-channel keepalive overrides to the adapter.
- `cmd/oasmock`: new flags, environment bindings, config keys, duration/bool parsing, validation, and mapping into `server.Config`.
- SignalR (`signalr_conn.go`) and management stream (`manage_ws.go`) remain unchanged.
- Tests: server adapter unit tests (scaled durations), AsyncAPI parse tests, loader mapping tests, CLI config tests, optional CLI integration tests.
- Documentation: `docs/cli.md`, `README.md`, `CHANGELOG.md`.
