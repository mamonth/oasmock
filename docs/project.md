# Project Context

## Tech Stack
- Golang (latest features, use `use-modern-go` skill after editing)
- gomock for generating mocks
- slog for logging
- Testify for test assertions

## Project structure
- `openspec/` - [OpenSpec](https://github.com/Fission-AI/OpenSpec) based project specifications
- `api/` - Management HTTP API docs (e.g. OpenAPI specs)
- `cmd/` - CLI entrypoints codebase
- `internal/` - Application codebase
  - `internal/asyncapi/` - Neutral AsyncAPI 3.x document view + structural validation
  - `internal/server/` - HTTP/WebSocket server (Controller), example engine + registry, SignalR hub manager, event bus, push scheduler, protocol adapters (http/ws), async-mocking management API
- `mock/` - Mocks generated from interfaces, duplicates codebase structure
- `scripts/` - Various automation scripts
- `test/` - Integration tests and test related codebase and resources
  - `test/_shared` - Common files for tests codebase including fixtures, helper functions, resources etc
    - `test/_shared/resources` - Various resources (e.g. yaml, json files incl. AsyncAPI fixtures)
- `third_party/` - Vendored dependencies (AsyncAPI parser `go-asyncapi`, wired via `go.mod` `replace`)
- `docs/` - Project documentation
  - `docs/diagrams` - PlantUML diagrams (container for extracted `.puml` files, e.g. `eventbus-boundary.puml` documenting the pure `internal/eventbus` coordinator package)

## Conventions

### Mock generation
- Generate mocks into separate `mock/` directory with package suffix according to interface origin (e.g., `mock_runtime`)
- Use `_mock.go` suffix (not `_test.go`) for importability
- Exclude `mock/` directory from coverage reports and checks

## Testing standarts
- Use Testify package for all test assertions
- Define multiple test scenarios using slice of structs
- Traceability is function-level: every `func Test*` and `func Benchmark*` under `internal/`, `cmd/` and `test/` MUST be preceded by its own adjacent block-comment Gherkin header (`/* ... */` or `/** ... */`, with conventional leading `*` decoration accepted) containing exactly one `Scenario:` marker, `When`/`Then` steps (`Given` optional), and a `Related spec scenarios:` line with comma-separated active scenario codes from [openspec's specs](`openspec/specs`) or active `openspec/changes/**/spec.md` files (never archived-only or unknown codes)
- Helper-only test files with no `Test*`/`Benchmark*` functions do not need headers; files under `mock/` and `third_party/` are skipped
- Benchmarks can be unit or integrative, and MUST comply with the corresponding header/metadata rules, but benchmarks NEVER count as requirement scenario coverage
- Only non-benchmark `Test*` functions satisfy coverage: internal/ and cmd/ count as unit tests, test/ counts as integration tests
- **Unit tests** - checking one interface at the time
  - SHOULD be placed near tested module with `_test.go` suffix
  - MUST call one interface per test exclusively
  - All dependencies including public interfaces calls within project codebase MUST be mocked or stubbed
  - Private interfaces SHOULD NOT be tested directly, although they coverage MUST be implemented indirectly
  - MUST be placed near tested module
  - SHOULD use parralel execution when conflicts completely impossible
  - SHOULD contain one assertion (or one logical group of assertions) per test
- **Integration tests** - checks ready-to-ship application as a complete system
  - SHOULD be placed under `test/` directory, skip when `testing.Short()`
  - MUST check gaps in unit test cases and system integration result 
  - SHOULD NOT call any internal interfaces directly (only bundled system as black box)
  - MUST be placed at test/ or it's subdirectories

## Coverage Policy
- **Code coverage**: Minimum threshold (currently 70%) that must not regress
  - Excludes `mock/` directory (generated code) and `test/` directory (integration tests)
  - Threshold updated manually via PR when intentional coverage improvements are made
- **Requirement scenario coverage**: Must remain at 100%
  - All active OpenSpec scenarios (baseline `openspec/specs/**/spec.md` plus active `openspec/changes/**/spec.md`, excluding archive paths) must be referenced by at least one non-benchmark test function header
  - Unknown, malformed or archived-only references and spec/header integrity errors fail the coverage check and never inflate coverage
  - Coverage report generated as CI artifact (`coverage_report.md`)

## Quality gates & scripts
- Shared spec/test auditing logic lives in `scripts/spec_audit.py`; it is also runnable directly:
  `python3 scripts/spec_audit.py [--root DIR]`
- `make test-headers` — validates Gherkin headers, Related metadata, and active spec integrity (`scripts/check_test_headers.py`)
- `make spec-coverage` — checks 100% requirement scenario coverage and writes `coverage_report.md` (`scripts/analyze_scenario_coverage.py`)
- `make test-scripts` — runs Python unit tests for the audit scripts (`scripts/test_spec_audit.py`)
- `make test-race` — runs the server lifecycle race regression test with `-race`
- Run these gates (or at least `make test-headers` and `make spec-coverage`) after changing tests or OpenSpec specs.

