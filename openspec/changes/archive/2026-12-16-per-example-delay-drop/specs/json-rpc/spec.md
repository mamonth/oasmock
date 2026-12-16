# Spec Delta

## ADDED Requirements

### Requirement: RPC effective delay
JSON-RPC calls SHALL honor `x-mock-delay` and management `delay` using the same effective delay rule as HTTP: a declared local delay (including zero) overrides the global `--delay`, otherwise the global delay applies. A single RPC response SHALL wait its effective delay before writing. A batch SHALL wait the maximum effective delay across its response-producing calls.

#### Scenario RS.JRP.37: RPC call applies effective delay
- **WHEN** a JSON-RPC call selects an example with a local delay, or without one while the server has a global `--delay`
- **THEN** the HTTP response is written after the effective delay while preserving JSON-RPC transport status and `X-Mock-Status` behavior

#### Scenario RS.JRP.38: Batch waits the maximum effective delay
- **WHEN** a JSON-RPC batch contains multiple response-producing calls with different effective delays
- **THEN** the batch HTTP response is written only after the largest effective delay among those calls

### Requirement: RPC drop behavior
If any response-producing JSON-RPC call selects an example with `drop: reset` or `drop: close`, the whole HTTP transport SHALL be dropped after the effective delay; `reset` aborts the connection and `close` closes it cleanly. No JSON-RPC response body SHALL be written. Notifications without responses do not produce response writes.

#### Scenario RS.JRP.39: Drop suppresses the JSON-RPC response
- **WHEN** a response-producing JSON-RPC call selects an example with `drop: reset` or `drop: close`
- **THEN** no JSON-RPC response body is written; `reset` aborts the HTTP connection and `close` closes it cleanly after any effective delay
