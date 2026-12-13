# ws-keepalive Specification

## Purpose

Configurable connection liveness for raw AsyncAPI WebSocket channels, so clients that exchange only control frames stay connected while silent dead peers can still be reaped, with global and per-channel timing controls.

## Requirements

### Requirement: Configurable idle read deadline

The server SHALL bound the lifetime of a raw WebSocket connection by a configurable idle window (`ws_read_idle`, default `60s`). A value of `0s` SHALL disable idle reaping for the connection.

#### Scenario RS.WSK.1: Silent peer is closed after the idle window
- **WHEN** `ws_read_idle` is `5s` and a connected client sends no frames of any kind
- **THEN** the connection is closed approximately 5 seconds after the last inbound frame

#### Scenario RS.WSK.2: Disabled idle does not reap a silent connection
- **WHEN** `ws_read_idle` is `0s` and a connected client sends nothing for longer than any nominal idle window
- **THEN** the connection remains open

### Requirement: Deadline refreshed by every inbound frame

The server SHALL refresh the idle deadline on every inbound frame, including control ping and pong frames that the WebSocket read API consumes internally, and MUST continue to answer client pings with pongs.

#### Scenario RS.WSK.3: Control-only pings keep the connection alive
- **WHEN** a client sends only WebSocket pings at an interval shorter than `ws_read_idle` and no data frames
- **THEN** the connection stays open across many ping cycles and continues to accept data frames afterwards

#### Scenario RS.WSK.4: Pong frames refresh the deadline
- **WHEN** a client sends pong frames (for example in response to server pings) at an interval shorter than `ws_read_idle`
- **THEN** the connection stays open

### Requirement: Idle grace extension

The server SHALL support an idle extension/grace value (`ws_read_idle_extension`, default `0s`) added to the effective idle deadline, so `effective = ws_read_idle + ws_read_idle_extension`. The extension SHOULD clear the boundary case where a client pings at exactly the idle interval.

#### Scenario RS.WSK.5: Grace lets boundary-timed pings survive
- **WHEN** `ws_read_idle` is `60s`, `ws_read_idle_extension` is greater than `0s`, and a client pings at an interval equal to the idle window
- **THEN** the connection survives consecutive ping cycles instead of being closed at the boundary

### Requirement: Optional server-initiated ping

The server SHALL support an optional server-initiated WebSocket ping with a configurable interval (`ws_ping_interval`, default `0s` meaning disabled). When enabled, the server sends a ping on that cadence and a client pong refreshes the idle deadline.

#### Scenario RS.WSK.6: Server ping keeps a passive responsive client alive
- **WHEN** `ws_read_idle` is greater than `0s`, `ws_ping_interval` is enabled, and a client sends no data but answers pings with pongs
- **THEN** the connection stays open across server ping cycles

#### Scenario RS.WSK.7: Server ping is disabled by default
- **WHEN** `ws_ping_interval` is `0s`
- **THEN** the server sends no keepalive pings of its own

### Requirement: Optional write-triggered extension

The server SHALL support an optional mode (`ws_write_extends_read`, default `false`) in which each successful write to a connection refreshes its idle read deadline, keeping purely passive consumers connected while the server pushes data.

#### Scenario RS.WSK.8: Server pushes keep a passive listener alive when enabled
- **WHEN** `ws_write_extends_read` is `true` and the server writes to a client that sends no frames
- **THEN** the connection stays open as long as the server keeps writing within the idle window

#### Scenario RS.WSK.9: Write-triggered extension is disabled by default
- **WHEN** `ws_write_extends_read` is `false` and a client sends nothing
- **THEN** server writes alone do not prevent the idle deadline from closing the connection

### Requirement: Per-channel keepalive overrides

The server SHALL read optional channel-level overrides from the AsyncAPI channel extensions `x-ws-read-idle`, `x-ws-read-idle-extension`, `x-ws-ping-interval`, and `x-ws-write-extends-read`. An override SHALL take precedence over the global setting, and the global setting SHALL take precedence over the built-in default.

#### Scenario RS.WSK.10: Channel override takes precedence over global
- **WHEN** a channel declares `x-ws-read-idle` and the same option is also configured globally with a different value
- **THEN** connections on that channel use the channel value

#### Scenario RS.WSK.11: Channel can explicitly disable a knob
- **WHEN** a channel declares `x-ws-read-idle: 0s` while the global `ws_read_idle` is positive
- **THEN** idle reaping is disabled only for that channel

#### Scenario RS.WSK.12: Invalid channel override fails startup
- **WHEN** a channel declares a keepalive extension value that is not a valid duration or boolean
- **THEN** the server fails to start and reports the invalid channel extension

### Requirement: Scope limited to raw WebSocket channels

The keepalive configuration SHALL apply only to raw AsyncAPI WebSocket channels. SignalR sessions and the management `/_mock/stream` SHALL retain their existing timing behavior.

#### Scenario RS.WSK.13: SignalR and management stream unaffected
- **WHEN** WebSocket keepalive options are configured
- **THEN** SignalR hub sessions and the management stream keep their existing behavior and existing tests continue to pass
