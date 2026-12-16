# CLI Specification

## Command Overview

Starts an HTTP server that mocks endpoints defined in one or more OpenAPI files, using the extensions described in [extensions.md](./extensions.md).

### Syntax

```bash
oasmock [options]
```

### Options

| Option             | Type      | Default            | Description                                                              |
|--------------------|-----------|--------------------|--------------------------------------------------------------------------|
| `--from`           | string    | `src/openapi.yaml` | Source OpenAPI or AsyncAPI schema (autodetected by root key). Can be specified multiple times.                  |
| `--prefix`         | string    | `''`               | URI prefix for the schema. Can be specified for each `--from` parameter. |
| `--port`           | number    | `19191`            | Port to listen on. Use `0` to bind an OS-assigned (ephemeral) port; the actual bound port is logged under `port=` after startup. |
| `--delay`          | number    | `0`                | Global base delay in ms for mocked responses/pushes (local example delay overrides; management endpoints excluded). |
| `--verbose`        | boolean   | `false`            | Enable verbose logging.                                                  |
| `--nocors`         | boolean   | `false`            | Disable automatic CORS compliance.                                       |
| `--no-control-api` | boolean   | `false`            | Disable management HTTP API served at _mock/                             |
| `--history-size`   | number    | `1000`             | Maximum number of requests to keep in history.                           |
| `--tls-cert`       | string    | `''`               | Path to the PEM TLS certificate. Requires `--tls-key`.                    |
| `--tls-key`        | string    | `''`               | Path to the PEM TLS private key. Requires `--tls-cert`.                   |
| `--tls-port`       | number    | `8443`             | Port for the additional HTTPS listener. `0` binds an OS-assigned port.    |
| `--ws-read-idle`   | duration  | `60s`              | Idle read deadline for raw WebSocket channels. `0s` disables idle reaping. |
| `--ws-read-idle-extension` | duration | `0s`         | Extra grace added to the raw WebSocket idle deadline (clears the ping boundary). |
| `--ws-ping-interval` | duration | `0s`              | Server-initiated WebSocket ping interval for raw channels. `0s` disables.  |
| `--ws-write-extends-read` | boolean | `false`    | Refresh the raw WebSocket read deadline on every server write.            |
| `--version`, `-v`  | boolean   | `false`            | Show version information and exit.                                       |
| `--help`, `-h`     | boolean   | `false`            | Show global help and exit.                                               |

### Environment Variables

All values are overridable by their CLI option counterparts.

| Variable                 | Description                         |
|--------------------------|-------------------------------------|
| `OASMOCK_PORT`           | Port to listen on.                  |
| `OASMOCK_VERBOSE`        | If `true`, enables verbose logging. |
| `OASMOCK_NO_CORS`        | If `true`, disables CORS.           |
| `OASMOCK_NO_CONTROL_API` | Disable management HTTP API.        |
| `OASMOCK_HISTORY_SIZE`   | Maximum request history size.       |
| `OASMOCK_TLS_CERT`       | Path to the PEM TLS certificate.    |
| `OASMOCK_TLS_KEY`        | Path to the PEM TLS private key.    |
| `OASMOCK_TLS_PORT`       | Port for the HTTPS listener.        |
| `OASMOCK_WS_READ_IDLE`   | Raw WebSocket idle read deadline (duration). |
| `OASMOCK_WS_READ_IDLE_EXTENSION` | Extra grace for the raw WebSocket idle deadline (duration). |
| `OASMOCK_WS_PING_INTERVAL` | Server-initiated WebSocket ping interval (duration). |
| `OASMOCK_WS_WRITE_EXTENDS_READ` | Refresh the read deadline on server writes (boolean). |

### Configuration File

The CLI can read configuration from a `.oasmock.yaml` file in the current working directory (or user's home directory as a fallback). Configuration file values are overridden by environment variables, which are overridden by command‑line arguments.

**Precedence:** CLI arguments > Environment variables > Configuration file > Defaults

**Location:**
- Current working directory (`.oasmock.yaml`)
- User's home directory (`~/.oasmock.yaml`)

**Format:** YAML with the following keys:

| Key               | Type                | Description                                                              |
|-------------------|---------------------|--------------------------------------------------------------------------|
| `schemas`         | list                | Multiple schemas (OpenAPI or AsyncAPI — autodetected), each either a string (path) or object with `src` and optional `prefix`. |
| `port`            | number              | Port to listen on.                                                       |
| `delay`           | number              | Global base delay in ms for mocked responses/pushes (management excluded). |
| `verbose`         | boolean             | Enable verbose logging.                                                  |
| `nocors`          | boolean             | Disable automatic CORS compliance.                                       |
| `history_size`    | number              | Maximum number of requests to keep in history.                           |
| `no_control_api`  | boolean             | Disable the management control API.                                      |
| `tls_cert`        | string              | Path to the PEM TLS certificate.                                         |
| `tls_key`         | string              | Path to the PEM TLS private key.                                        |
| `tls_port`        | number              | Port for the additional HTTPS listener (default `8443`).                 |
| `ws_read_idle`    | duration            | Raw WebSocket idle read deadline (default `60s`; `0s` disables reaping). |
| `ws_read_idle_extension` | duration     | Extra grace added to the idle deadline (default `0s`).                   |
| `ws_ping_interval` | duration           | Server-initiated WebSocket ping interval (default `0s`, disabled).       |
| `ws_write_extends_read` | boolean       | Refresh the read deadline on server writes (default `false`).            |

**Schema types:** each `--from`/`schemas` entry may reference an OpenAPI (`openapi:` root key) or AsyncAPI (`asyncapi:` root key, 3.0.0/3.1.0) file. Spec type is detected automatically from the root version key — no flags change. Mixed OpenAPI + AsyncAPI sources can be served together.

**Examples:**

**Multiple schemas with prefixes:**
```yaml
schemas:
  - src: api/v1/openapi.yaml
    prefix: /v1
  - api/v2/openapi.yaml
port: 8080
delay: 500
nocors: true
```

### Examples

**Start mock server with default params**:
```bash
oasmock
```

**Start on a custom port with two schemas**:
```bash
oasmock --port 8080 \
  --from api/v1/openapi.yaml \
  --prefix /v1 \
  --from api/v2/openapi.yaml \
  --prefix /v2
```

**Add delay and verbose output**:
```bash
oasmock --delay 500 --verbose
```

**Disable CORS**:
```bash
oasmock --nocors
```

**Serve HTTP and HTTPS simultaneously**:
```bash
oasmock --from api.yaml \
  --tls-cert ./certs/server.crt \
  --tls-key ./certs/server.key \
  --tls-port 8443
```

The plain HTTP listener stays on `--port` (default `19191`). The additional HTTPS listener uses `--tls-port` (default `8443`) and shares routes, state, history, `ws://`/`wss://` channels, and SignalR hubs with the HTTP listener.

**Use TLS configuration from the environment**:
```bash
export OASMOCK_TLS_CERT=./certs/server.crt
export OASMOCK_TLS_KEY=./certs/server.key
export OASMOCK_TLS_PORT=9443
oasmock --from api.yaml
```

TLS is enabled only when both `tls_cert`/`OASMOCK_TLS_CERT`/`--tls-cert` and the matching key are provided. Supplying only one, or setting a TLS port without the pair, is an error. The certificate and key must be a matching PEM pair; they are loaded before the listener starts. TLS 1.2 and TLS 1.3 are accepted, with TLS 1.3 negotiated when the client supports it.

### WebSocket keepalive

Raw AsyncAPI WebSocket channels use an idle read deadline so silently-dead peers are eventually reaped. Every inbound frame — including WebSocket control ping/pong frames — refreshes the deadline. SignalR sessions and the management `/_mock/stream` are not affected by these options.

- `ws_read_idle` (default `60s`) is the idle window. Set it to `0s` to disable reaping entirely.
- `ws_read_idle_extension` (default `0s`) adds grace to the effective deadline (`idle + extension`). Use it when a client pings at exactly the idle interval: for example, a client pinging every 60 seconds with `ws_read_idle: 60s` should set `ws_read_idle_extension: 5s` (or use a larger idle such as `90s`).
- `ws_ping_interval` (default `0s`, disabled) makes the server send its own WebSocket pings; a client pong refreshes the deadline. Useful for passive consumers that never initiate traffic.
- `ws_write_extends_read` (default `false`) refreshes the deadline on every server write. It keeps pure listeners connected while the server pushes data, but it can mask a dead reader, so it is opt-in.

All durations must be Go duration strings such as `90s` or `5m`; a bare number, an unparseable value, or a negative value is rejected before the server starts (exit code `2`).

Per-channel overrides are declared on an AsyncAPI channel with the extensions `x-ws-read-idle`, `x-ws-read-idle-extension`, `x-ws-ping-interval`, and `x-ws-write-extends-read`; a channel value overrides the global one (and `x-ws-read-idle: 0s` disables reaping for that channel only).

```yaml
channels:
  prices:
    address: /prices
    x-ws-read-idle: 90s
    x-ws-read-idle-extension: 5s
    x-ws-ping-interval: 30s
    bindings:
      ws:
        method: GET
```

```bash
# Keep clients that only ping every 60s connected across the ping boundary
oasmock --from api.yaml --ws-read-idle 60s --ws-read-idle-extension 5s
```

## Exit Codes

| Code | Meaning                               |
|------|---------------------------------------|
| 0    | Success                               |
| 1    | General error                         |
| 2    | Invalid command‑line arguments        |
| 3    | Schema loading or validation failed   |
| 4    | Port already in use                   |
| 5    | TLS certificate or key loading failed |

