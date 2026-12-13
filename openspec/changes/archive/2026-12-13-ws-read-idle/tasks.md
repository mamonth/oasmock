# Tasks

## 1. Impact analysis and scaffolding

- [x] 1.1 Run GitNexus impact analysis (upstream) on `wsProtocolAdapter.Handler`, `newWSProtocolAdapter`, `defaultProtocolAdapters`, `buildAsyncRouteMappings`, and `asyncRoute`; record callers, processes, and risk in the change notes and confirm no unresolved HIGH/CRITICAL warning before editing
- [x] 1.2 Confirm the adapter-constructor call sites are limited to `server.go:150` and `protocol.go:48`; verify no test constructs `newWSProtocolAdapter`/`defaultProtocolAdapters` directly so a signature change stays contained

## 2. AsyncAPI keepalive model and channel extension parsing

- [x] 2.1 Add `asyncapi.WSKeepalive` (pointer fields for idle, extension, ping interval, write-extends) and an optional `Channel.WSKeepalive`; verify a unit test captures each `x-ws-*` field from a parsed document (WSK.10)
- [x] 2.2 Implement `captureChannelKeepalive` as a raw-document re-parse (mirroring `captureSignalR`) that parses durations with `time.ParseDuration` and booleans with `strconv.ParseBool`; verify invalid extension values fail `Parse` (WSK.12) and explicit `0s`/`false` are preserved rather than treated as unset (WSK.11)
- [x] 2.3 Add Gherkin-headed parse tests in `internal/asyncapi/parse_test.go` covering capture, explicit-zero, and invalid values; verify `go test ./internal/asyncapi` passes with scenario codes WSK.10, WSK.11, WSK.12

## 3. Loader route mapping

- [x] 3.1 Add `WSKeepalive *asyncapi.WSKeepalive` to `loader.RouteMapping` and populate it in `asyncRoute` from the channel; verify a loader unit test asserts channel overrides reach the mapping, including explicit zero and false (WSK.10, WSK.11)

## 4. Server adapter read path

- [x] 4.1 Add `Config.WSKeepalive` and thread it into the raw WebSocket adapter through `defaultProtocolAdapters(config)`/`newWSProtocolAdapter`; verify the adapter falls back to `60s/0s/0s/false` when the config is nil
- [x] 4.2 Resolve the effective per-connection config (channel overlay > global > built-in) and install ping/pong handlers that refresh the deadline, sending a pong via `WriteControl`; make the loop refresh conditional and remove the unreachable `PingMessage` branch; verify unit tests: silent peer closes near the idle window (WSK.1), `0s` disables reaping (WSK.2), control-only pings stay connected (WSK.3), pongs refresh (WSK.4), and grace clears the boundary (WSK.5)
- [x] 4.3 Start a server-initiated ping through a dedicated control-frame ticker (`serveRawPings`, writing via `WriteControl`) when the resolved interval is positive; verify a passive client that answers pongs stays connected (WSK.6) and no server pings are sent by default (WSK.7)
- [x] 4.4 Add an optional `wsWriter.touch` callback invoked after successful writes and wire it when write-triggered extension is enabled; verify server pushes keep a passive listener alive when enabled (WSK.8) and do not mask a silent peer by default (WSK.9)
- [x] 4.5 Verify per-channel precedence end-to-end in the adapter (channel overrides global, explicit `0s` disables only that channel) with Gherkin-headed unit tests (WSK.10, WSK.11)
- [x] 4.6 Run the existing SignalR and management-stream tests with keepalive options configured; verify their timing behavior is unchanged (WSK.13)

## 5. CLI configuration and documentation

- [x] 5.1 Add `--ws-read-idle`, `--ws-read-idle-extension`, `--ws-ping-interval` (string durations) and `--ws-write-extends-read` (bool), bound to Viper keys `ws_*`; verify `oasmock mock --help` lists them and defaults resolve to `60s/0s/0s/false` (CLI.45, CLI.46)
- [x] 5.2 Implement strict duration/bool parsing in `resolveMockConfig` and reject invalid, bare-number, and negative durations before binding any listener with exit code 2; verify unit tests for each rejection (CLI.49, CLI.50, CLI.51)
- [x] 5.3 Map the resolved values into `server.Config` and verify precedence unit tests: config file used, environment overrides config, flag overrides environment (CLI.47, CLI.48)
- [x] 5.4 Update `docs/cli.md` (flags, env vars, config keys, duration format, `0s` semantics, default `60s`, extension guidance) and add a `README.md` example and a `CHANGELOG.md` `Unreleased` entry; verify documented commands match the implementation

## 6. Integration verification

- [x] 6.1 Run `make test-unit`, `make lint`, and `make test-headers`; verify all pass and every new test has a Gherkin header with related scenario codes
- [x] 6.2 Run `make spec-coverage` and `make coverage-unit`; verify all new scenarios have tests and code coverage does not regress below 70%
- [x] 6.3 Add a scaled CLI integration test under `test/` (skipped with `testing.Short()`) where a control-only client survives multiple idle windows and a `ws_read_idle: 5s` client with no traffic closes near 5s; verify with `make test-integration`

## Workflow follow-up

- Run `openspec validate --strict ws-read-idle` and resolve warnings before archiving.
- Archive the change with `openspec-archive-change` after all tasks and verification pass.
