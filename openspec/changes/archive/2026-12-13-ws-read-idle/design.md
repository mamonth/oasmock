# Design

## Context

See `proposal.md` for motivation and `specs/ws-keepalive/spec.md` + `specs/cli/spec.md` for the behavior contract.

Current state that shapes the approach:

- The raw WebSocket handler in `internal/server/ws_adapter.go` sets an absolute read deadline from the constant `wsReadIdleBounds = 60s` (`:304`) and refreshes it only after `conn.ReadMessage()` returns a frame (`:310`).
- gorilla/websocket v1.5.3 consumes control frames inside `advanceFrame` and never returns them from `ReadMessage`; the default ping handler replies with a pong but does not touch the deadline. Therefore the `if messageType == websocket.PingMessage` branches (`ws_adapter.go:311`, `signalr_conn.go:24`, `manage_ws.go:316`) are unreachable, and a client that only pings is closed after 60s.
- The same constant bounds SignalR (`signalr_conn.go:17,23`) and the management stream (`manage_ws.go:82,307`). The management stream also runs a 30s server ping (`servePings`, `manage_ws.go:253-273`).
- Configuration is resolved in `cmd/oasmock/mock.go` through Viper (flags bound with `BindPFlag`, `AutomaticEnv` with the `OASMOCK` prefix, `.oasmock.yaml`). `mockConfig` maps into `server.Config` in `serverConfig()`; durations are currently expressed as integers (e.g. `delay` in ms).
- The neutral AsyncAPI model (`internal/asyncapi/document.go`) has no channel extension map, and the vendored backing parser (`third_party/go-asyncapi/channel.go`) does not expose `x-*` on channels. Root extensions are recovered by re-parsing the raw document in `captureSignalR` (`internal/asyncapi/parse.go:134-155`).
- AsyncAPI routes become `loader.RouteMapping` values (`internal/loader/router.go:15-29,131-166`) that the adapter receives in `Handler(mapping, handler)`, so per-channel options can travel on the mapping.

## Goals / Non-Goals

**Goals:**

- Keep healthy control-only clients connected without changing the default 60s reaping behavior for silent peers.
- Make idle, grace, server ping, and write-triggered extension configurable globally and per channel, with a single precedence rule.
- Keep SignalR and the management stream behavior identical.
- Fail fast on invalid configuration or invalid channel extensions.

**Non-Goals:**

- No change to SignalR or `/_mock/stream` timing.
- No automatic `$ref` channel-extension resolution; overrides are read from inline channel objects only in this change.
- No change to write deadlines or broadcast semantics beyond the optional read-deadline touch.

## Decisions

### 1. Refresh the deadline from ping/pong handlers, not from returned control frames

Install `SetPingHandler` and `SetPongHandler` that call `conn.SetReadDeadline(now + effective)`; the ping handler also must send the pong (the default handler is replaced) via `conn.WriteControl(websocket.PongMessage, payload, now+wsWriteDeadline)`, which gorilla permits concurrently with data writes. Keep the existing per-data-frame refresh in the loop.

- Alternative: refresh only on `ReadMessage` returns — rejected, because control frames never return.
- Alternative: a background ticker that refreshes every `idle/2` — rejected, it would defeat reaping of silent peers.

The dead `PingMessage` branch in the raw adapter loop is removed. The handler also closes the socket on exit (`defer`), so an idle-timeout is observable to the client instead of leaving a hijacked connection open.

### 2. Effective deadline is `idle + extension`; `idle == 0` disables reaping

`ws_read_idle` is the nominal window; `ws_read_idle_extension` is additive slack to clear the boundary when a client pings at exactly the idle interval. When the resolved idle is `0`, no deadline is set and no handlers are installed (the default gorilla ping handler still pongs), so the connection is never reaped by idleness.

- Alternative: a multiplier grace — rejected as harder to reason about than a fixed offset.
- Alternative: only extend on control frames by a separate amount — rejected; a uniform `idle + extension` window is simpler and stays declarative.

### 3. One pointer-based `WSKeepalive` model shared by config, channel overrides, and mapping

Add `asyncapi.WSKeepalive` with nil-able fields:

```go
type WSKeepalive struct {
    ReadIdle          *time.Duration
    ReadIdleExtension *time.Duration
    PingInterval      *time.Duration
    WriteExtendsRead  *bool
}
```

It is reused as `server.Config.WSKeepalive *asyncapi.WSKeepalive` (global defaults) and `loader.RouteMapping.WSKeepalive *asyncapi.WSKeepalive` (channel overrides). Pointers distinguish "not set" (inherit) from an explicit zero (`0s` disable / `false`).

Resolution in the adapter per connection: start from built-in defaults (`60s`, `0s`, `0s`, `false`), overlay the global config, then overlay the non-nil channel fields. This keeps a single precedence rule: channel > global > default.

- Alternative: plain values plus a sentinel — brittle for explicit zero.
- Alternative: separate global and per-channel types — duplicates the shape and invites drift.

### 4. Capture channel extensions by re-parsing the raw document

Add a `captureChannelKeepalive(doc, data) error` step in `asyncapi.Parse`, mirroring `captureSignalR`: decode the raw YAML into `map[string]any`, walk `channels.<id>`, and read `x-ws-read-idle`, `x-ws-read-idle-extension`, `x-ws-ping-interval`, `x-ws-write-extends-read`. Durations use `time.ParseDuration`, booleans use `strconv.ParseBool`; any parse failure returns an error so schema loading fails at startup.

- Alternative: patch the vendored parser to keep `x-*` on channels — more invasive and couples the change to `third_party`.
- Limitation: only inline channel objects are inspected; `$ref` channels are out of scope.

### 5. Server pings use a WriteControl ticker

When the resolved `PingInterval > 0`, start a connection-bound ping ticker that sends `WriteControl(PingMessage, ...)` until a stop channel closes. Pongs refresh the deadline via the pong handler from Decision 1; the option is meaningful only when idle reaping is enabled.

- Alternative: reuse the management stream's `servePings` loop — rejected because that loop writes through `wsWriter.writeMessage`, whose empty-payload guard silently drops `PingMessage` with a nil payload. Fixing the guard globally would also start pinging on the management stream, violating the "unchanged" scope. A dedicated control-frame ticker keeps control frames on `WriteControl`, which gorilla permits concurrently with data writes.


### 6. Write-triggered extension via a `wsWriter` touch callback

Give `wsWriter` an optional `touch func()` invoked after each successful frame write. When `ws_write_extends_read` is enabled and the connection has a positive idle, the adapter sets `touch = func() { conn.SetReadDeadline(now + effective) }` before registering the connection, so no write can race an unset callback. `net.Conn.SetReadDeadline` is safe concurrently with reads and other writes.

- Kept opt-in because writing to a half-open peer does not prove liveness; enabling it can mask dead readers.

### 7. CLI parsing uses duration strings uniformly across sources

Register the duration flags as strings (`StringVar`) with defaults `"60s"`, `"0s"`, `"0s"`, and `--ws-write-extends-read` as a `BoolVar`; bind all to Viper keys `ws_*` (so `OASMOCK_WS_*` and YAML resolve through the existing precedence). Resolve durations with `time.ParseDuration(viper.GetString(key))` and booleans with a strict parse, mapping failures and negative durations to `validationError` (exit code 2) before any listener is bound.

- Alternative: `DurationVar` + `viper.GetDuration` — rejected because Viper's `cast.ToDuration` silently yields 0 for invalid strings, violating "invalid value fails startup".

### 8. Scope the change to the raw WebSocket adapter

Only `ws_adapter.go` consumes the new options. `signalr_conn.go` and `manage_ws.go` keep `wsReadIdleBounds`. This preserves the "SignalR works as before" contract and avoids changing the management stream's existing ping policy.

## Risks / Trade-offs

- [Setting `ws_read_idle: 0s` removes reaping] → documented; operators can combine a server ping with a positive idle for liveness.
- [Default `60s` plus pings exactly at 60s can race] → provide `ws_read_idle_extension`; document setting it (or a larger idle) for boundary-timed clients.
- [Write-triggered extension masks half-open readers] → off by default, opt-in only.
- [Channel `$ref` overrides are ignored] → documented limitation; inline channels are the supported form.
- [More knobs increase config surface] → defaults preserve current behavior, so existing setups are unaffected.
- [Known limitation, deliberately out of scope] → SignalR and the management `/_mock/stream` keep their existing behavior, including the unreachable `PingMessage` branch and `writeMessage`'s empty-payload guard that silently drops nil-payload pings. These are pre-existing and unchanged by this change; fixing them is a separate change.

## Migration Plan

No migration required: defaults (`60s` idle, no extension, no server ping, no write extension) plus control-frame refresh keep existing behavior and fix the control-only client case. Rollback is reverting the change; configuration keys are additive.

## Open Questions

None. `$ref` channel-extension support can be added later without changing the specs.
