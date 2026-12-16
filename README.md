# OASMock – OpenAPI Mock Server

![CI](https://github.com/mamonth/oasmock/actions/workflows/go.yml/badge.svg)
![code coverage](https://img.shields.io/badge/coverage-70%25-yellow)
![spec coverage](https://img.shields.io/badge/spec_coverage-100%25-brightgreen)
![Go](https://img.shields.io/badge/go-1.23+-00ADD8)

A Go‑based mock server that leverages OpenAPI 3.0 schemas enhanced with custom extensions for conditional examples, state management, runtime expressions, and JSON-RPC 2.0 support.

## Features

- Loads one or more OpenAPI 3.0 YAML/JSON files (with optional path prefixes)
- Supports custom extensions (`x‑mock‑match`, `x‑mock‑skip`, `x‑mock‑once`, `x‑mock‑set‑state`, `x‑mock‑headers`; legacy `x‑mock‑params‑match` alias still supported)
- Runtime expressions (`{$request.path.id}`, `{$state.counter}`, `{$env.VAR}`) with modifiers (`default`, `getByPath`, `toJWT`)
- In‑memory state per namespace (get/set/increment/delete)
- Request history ring buffer with filtering via management API
- Dynamic example injection at runtime via HTTP API
- Per-example and global delay (default 0, local override), delay duration strings, drop reset/close, CORS, verbose logging
- Optional additional HTTPS listener with TLS 1.2/1.3, sharing state and `wss://` support with HTTP
- Single static binary, no runtime dependencies
- JSON‑RPC 2.0 gateway via `x‑rpc` extension (batch requests, notifications)

## Installation

### From source

```bash
git clone https://github.com/mamonth/oasmock
cd oasmock
go install ./cmd/oasmock
```

### Download binary

Pre‑built binaries for Linux, macOS and Windows are available on the [Releases](https://github.com/mamonth/oasmock/releases) page.

### Docker

```bash
docker pull itmamonth/oasmock:latest
```

Run with a mounted `.oasmock.yaml` config and your OpenAPI schemas:

```bash
docker run -v $(pwd)/.oasmock.yaml:/app/.oasmock.yaml \
           -v $(pwd)/schemas:/schemas:ro \
           -p 8080:8080 \
           itmamonth/oasmock:latest
```

See [docs/docker.md](./docs/docker.md) for configuration, Docker Compose, image tags, and multi‑platform usage.

## Quick Start

1. Create an OpenAPI schema (`api.yaml`) with at least one endpoint:

```yaml
openapi: 3.0.3
info:
  title: Sample API
  version: 1.0.0
paths:
  /hello:
    get:
      responses:
        200:
          description: OK
          content:
            application/json:
              examples:
                default:
                  value:
                    message: Hello, world!
```

2. Start the mock server:

```bash
oasmock --from api.yaml --port 8080 --verbose
```

3. Send a request:

```bash
curl http://localhost:8080/hello
# {"message":"Hello, world!"}
```

## OpenAPI Extensions

OASMock adds several custom extensions to OpenAPI example objects. Full reference: [extensions.md](./docs/extensions.md).

### Match Conditions (`x‑mock‑match`)

Selects the example when the request matches the given conditions (deprecated alias: `x‑mock‑params‑match`).

```yaml
examples:
  admin:
    x‑mock‑match:
      '{$request.header.role}': admin
    value:
      message: Welcome, admin!
```

### Other Extensions

| Extension | Purpose |
|---|---|
| `x‑mock‑skip` | Temporarily exclude an example |
| `x‑mock‑once` | One‑time example (removed after first match) |
| `x‑mock‑set‑state` | Update server‑side state (supports `increment`, `value`, `null` for delete) |
| `x‑mock‑headers` | Set response headers (runtime expressions in values) |

### JSON‑RPC Gateway (`x‑rpc`)

Route calls by body field instead of URL path. See [json-rpc.md](./docs/json-rpc.md).

## Runtime Expressions

Runtime expressions are enclosed in `{$...}` and resolved at request time. Data sources: `{$request.path.param}`, `{$request.query.param}`, `{$request.header.name}`, `{$request.body.field}`, `{$request.cookie.name}`, `{$state.key}`, `{$env.VARIABLE}`, AsyncAPI reply contexts `{$message.payload.<field>}`/`{$message.headers.<key>}`/`{$channel.<param>}`, and for async-driven examples `{$event.name}`/`{$event.data}`/`{$event.<field>}` plus per-connection `{$connection.id}`/`{$connection.channel}`/`{$connection.path}`/`{$connection.query.<key>}`/`{$connection.header.<key>}` (available on event delivery and WS/SignalR reply contexts; rejected on HTTP reply registration). Condition keys and string values are string templates in every context: closed `{$...}` tokens evaluate and interpolate into surrounding text, unmatched/unclosed `{$` stays literal, rendered string operands compare with exact string equality (string-vs-number keeps numeric coercion; JSON-schema objects keep typed keys), and unavailable sources fail closed without consuming one-shot examples.

Modifiers: `\|default:value` (fallback), `\|getByPath:path` (traverse nested objects), `\|toJWT` (stub).

Expressions can appear in extension keys, values, and response bodies. Full reference: [extensions.md](./docs/extensions.md#runtime-expressions).

## Management API

The server exposes a control HTTP API under the `/_mock` prefix. Full schema: [api/openapi.yaml](./api/openapi.yaml). The asynchronous control surface (the management WebSocket stream `/_mock/stream` and its envelopes) is described in [api/asyncapi.yaml](./api/asyncapi.yaml). Both specs are kept in sync with the implementation by contract tests in `internal/server/control_api_spec_sync_test.go`.

- `GET /_mock/requests` — request history ordered by monotonic `seq` (newest first by default, `order=asc|desc`), with `from_seq` cursor paging and `offset`/`limit`; filters: exact `path`, `path_glob` (`*` crosses `/`), `path_prefix`, `method` (HTTP verb or `async`), `protocol` (`http`/`ws`/`signalr`), `response_code`, `body.<field>` (JSON dotted or form literal), `query.<field>`, and inclusive `time_from`/`time_till`. Items include `seq`, `protocol`, `direction`, `resolvedPath`, `responseCode` (0 when no response was written, including drops), and `delay` when a delay was applied; management calls under `/_mock/*` are not recorded
- `POST /_mock/examples` — add a dynamic example to an existing route
  - sync (OpenAPI) targets use `path`; AsyncAPI targets use `channel` with optional `conditions`/`interval` mirroring `x-mock-match`/`x-mock-interval`. Top-level `delay` (integer ms or duration string rounded to whole ms) applies to both sync and async responses/pushes and overrides global `--delay` (including explicit 0); top-level `drop` (`reset|close`) drops a reply/response transport after any delay (management endpoints never inherit global delay). AsyncAPI conditions select one plane: event emission (`{$event.*}` or `interval`) or a dynamic reply (`{$request.*}`/`{$message.*}`/`{$channel.*}`, optionally `{$connection.*}` on WS/SignalR, or no conditions). Reply examples support atomic `once`, `ttl`, and `delay` (0..86400000 ms); condition keys and string values are string templates where closed `{$...}` tokens (whole or embedded) are interpolated, unmatched `{$` stays literal, rendered string operands compare exactly (string-vs-number keeps numeric coercion; JSON-schema objects keep typed keys), and templated `{$event.name}` identities are rejected with HTTP 400. All condition operand forms are valid; validation rejects only trigger/plane/identity constraints. HTTP replies apply validated `response.code` (100..599) and rendered `response.headers` (static `x-mock-headers`/example headers are applied too; user `Content-Type` wins), while WS/SignalR replies send `response.body` and ignore code/headers. Dynamic replies take precedence over static spec replies. WS/SignalR reply writes use an ordered per-connection queue capped at 1024 pending writes; overflow closes the connection with WebSocket code 1013 (`reply queue full`).
- `DELETE /_mock/examples/{exampleId}` — remove a dynamic example (including reply examples and their once marker) and cancel any recurring interval delivery
- `POST /_mock/events` — fire a named event ad-hoc with `{name, payload, delay, global}` (a POST to the events collection is the fire action; `name` is the `{$event.name}` matched by event-driven examples)
- `POST /_mock/async/messages` — post a message to channel consumers (immediate/delayed, targeted/broadcast; the payload is any JSON value — object, array, or scalar — delivered verbatim as the channel message / SignalR stream `item`)
- `GET /_mock/async/consumers` — list connected consumers (`channel` optional, all channels when omitted; SignalR consumer records include the upgrade `path`, enabling per-account targeting on parameterized hub paths)
- `DELETE /_mock/async/consumers/{connectionId}` — force-disconnect a consumer (`?code=&reason=&abrupt=` query parameters for close control)
- `GET /_mock/stream` — management WebSocket stream of runtime notifications (event/push/consumer/schedule envelopes, filtered at connect time)

## Command‑Line Interface

See [cli.md](./cli.md) for the complete CLI specification.

### Examples

```bash
# Multiple schemas with prefixes
oasmock \
  --from api/v1/openapi.yaml --prefix /v1 \
  --from api/v2/openapi.yaml --prefix /v2 \
  --port 19191 --delay 500 --verbose

# Disable CORS and management API
oasmock --from api.yaml --nocors --no-control-api

# Environment variable overrides
export OASMOCK_PORT=9999
export OASMOCK_VERBOSE=true
oasmock --from api.yaml

# Serve HTTP and HTTPS simultaneously
oasmock --from api.yaml \
  --tls-cert ./certs/server.crt \
  --tls-key ./certs/server.key \
  --tls-port 8443
```

The HTTPS listener is optional and shares routes, state, history, `wss://` channels and SignalR hubs with the plain HTTP listener. See [docs/cli.md](./docs/cli.md) for every TLS flag/environment/config option and [docs/docker.md](./docs/docker.md) for mounting certificates in Docker.

```bash
# Keep raw WebSocket clients that only ping connected past the 60s idle boundary
oasmock --from api.yaml --ws-read-idle 60s --ws-read-idle-extension 5s
```

The WebSocket idle deadline is refreshed by any inbound frame, including ping/pong control frames, and can be tuned globally or per AsyncAPI channel. See [docs/cli.md](./docs/cli.md#websocket-keepalive) for the `--ws-*` options and `x-ws-*` channel extensions.

## Development

### Building

```bash
go build ./cmd/oasmock
```

### Testing

```bash
go test ./...
make test-headers      # Gherkin headers, Related spec metadata, spec integrity
make spec-coverage     # 100% requirement scenario coverage report
make test-scripts      # Python unit tests for audit scripts
make test-race         # server lifecycle race regression test
python3 scripts/spec_audit.py   # shared spec/test audit entrypoint
```

### Linting

```bash
golangci-lint run
```

## Further Reading

- [CLI reference](./docs/cli.md) — all flags, env vars, config file (`.oasmock.yaml`)
- [Extensions & runtime expressions](./docs/extensions.md) — full `x‑mock‑*` / `x‑rpc` reference
- [JSON‑RPC 2.0](./docs/json-rpc.md) — protocol details, batch support, error codes
- [Architecture](./docs/architecture.md) — component diagrams, interfaces, data flows
- [CI/CD](./docs/ci-cd.md) — pipeline, quality gates, release process
- [Project standards](./docs/project.md) — tech stack, conventions, testing, coverage policy
- [Specifications (BDD)](./openspec/specs/) — requirement scenarios

## License

MIT
