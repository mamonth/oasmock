# Spec Delta

## ADDED Requirements

### Requirement: WebSocket keepalive command-line options

The mock command SHALL accept `--ws-read-idle` (default `60s`), `--ws-read-idle-extension` (default `0s`), `--ws-ping-interval` (default `0s`), and `--ws-write-extends-read` (default `false`) to configure raw WebSocket keepalive behavior.

#### Scenario RS.CLI.45: WebSocket keepalive defaults
- **WHEN** user runs `oasmock` without any WebSocket keepalive option
- **THEN** raw WebSocket channels use a `60s` idle deadline with control-frame refresh, no grace extension, no server ping, and no write-triggered extension

#### Scenario RS.CLI.46: Custom WebSocket keepalive options
- **WHEN** user runs `oasmock --ws-read-idle 90s --ws-read-idle-extension 5s --ws-ping-interval 30s --ws-write-extends-read`
- **THEN** the server uses those values for raw WebSocket channels

### Requirement: WebSocket keepalive configuration sources

The CLI SHALL read the keepalive options from `OASMOCK_WS_READ_IDLE`, `OASMOCK_WS_READ_IDLE_EXTENSION`, `OASMOCK_WS_PING_INTERVAL`, and `OASMOCK_WS_WRITE_EXTENDS_READ` environment variables and from the `ws_read_idle`, `ws_read_idle_extension`, `ws_ping_interval`, and `ws_write_extends_read` configuration-file keys, using the existing precedence: CLI arguments > environment variables > configuration file > defaults.

#### Scenario RS.CLI.47: WebSocket keepalive from configuration file
- **WHEN** `.oasmock.yaml` contains WebSocket keepalive keys
- **THEN** the server uses those values unless overridden

#### Scenario RS.CLI.48: Environment overrides configuration and flag overrides environment
- **WHEN** a WebSocket keepalive value is defined in the configuration file, the environment, and a CLI flag
- **THEN** the environment overrides the configuration file and the CLI flag overrides the environment

### Requirement: WebSocket keepalive validation

The CLI SHALL interpret every WebSocket keepalive duration option as a Go duration string (for example `90s` or `5m`) and SHALL reject, before starting the server with exit code 2, any value that is not a valid duration or that is negative.

#### Scenario RS.CLI.49: Invalid duration string
- **WHEN** a WebSocket keepalive duration is set to an unparseable value such as `abc`
- **THEN** the CLI reports an error and exits with code 2 before binding any listener

#### Scenario RS.CLI.50: Bare number is rejected
- **WHEN** a WebSocket keepalive duration is set to a bare number without a unit such as `90`
- **THEN** the CLI reports an error and exits with code 2

#### Scenario RS.CLI.51: Negative duration is rejected
- **WHEN** a WebSocket keepalive duration is set to a negative value such as `-5s`
- **THEN** the CLI reports an error and exits with code 2
