# Spec Delta

## MODIFIED Requirements

### Requirement: Request-response delay
The mock server SHALL apply an effective delay before every mocked response or push message: HTTP responses, WS/SignalR replies, event/periodic pushes, and RPC calls. Global `--delay` defaults to 0 ms and is used when the matched example declares no local delay; a declared local delay overrides it in either direction, including explicit 0. Management endpoints (sync and async) SHALL NOT be delayed. An RPC batch SHALL wait the maximum effective delay across its calls.

#### Scenario RS.MSC.35: Default delay
- **WHEN** no `--delay` option is provided
- **THEN** the server introduces no global delay and responds immediately, subject only to any local example delay

#### Scenario RS.MSC.36: Custom delay
- **WHEN** the server is started with `--delay 500` and a mocked response has no local delay
- **THEN** the server waits approximately 500 ms before emitting that response

#### Scenario RS.MSC.64: Global delay applies to all mocked responses and pushes
- **WHEN** the server is started with a non-zero `--delay` and a mocked response or push without a local delay is emitted over HTTP, WS, SignalR, event/periodic delivery, or RPC
- **THEN** that emission is delayed by the global delay amount

#### Scenario RS.MSC.65: Management endpoints are never delayed by global delay
- **WHEN** the server is started with a non-zero `--delay` and a client calls any synchronous or asynchronous management endpoint under `/_mock/`
- **THEN** the management endpoint is processed without the global delay; explicit management request `delay` fields keep their own semantics

#### Scenario RS.MSC.66: Local delay overrides global delay in either direction
- **WHEN** a matched example declares a local delay and the server has a global `--delay`
- **THEN** the local delay replaces the global value: a larger local delay increases it, a smaller local delay reduces it, and an explicit `delay: 0` cancels it

## ADDED Requirements

### Requirement: HTTP connection drop
For an HTTP/1.1 reply or response whose matched example declares `drop`, the server SHALL send no HTTP status, headers, or body after waiting any effective delay. `reset` SHALL abort the connection so the client observes a reset/abrupt close (TCP RST where supported); `close` SHALL close the connection cleanly (FIN). Drop SHALL NOT block other requests, and pending delay/drop work SHALL be cancelled on request cancellation or server shutdown. HTTP/2 reset is best-effort.

#### Scenario RS.MSC.67: Reset drop on HTTP
- **WHEN** a matched HTTP response example declares `drop: reset`
- **THEN** the server sends no HTTP response and aborts the transport so the client observes a connection reset or abrupt EOF

#### Scenario RS.MSC.68: Close drop on HTTP
- **WHEN** a matched HTTP response example declares `drop: close`
- **THEN** the server sends no HTTP response and closes the connection cleanly so the client observes EOF

#### Scenario RS.MSC.69: Delayed drop and shutdown cancellation
- **WHEN** a matched HTTP example declares a delay before drop and either the client disconnects or the server shuts down before the delay elapses
- **THEN** the pending drop is cancelled without leaking a goroutine, and no response is sent after cancellation

#### Scenario RS.MSC.70: Drop does not block other requests
- **WHEN** one request matches a delayed or dropped example while another request matches a normal example
- **THEN** the normal request is served without waiting for the dropped request's delay or connection teardown
