## Purpose

Core HTTP mock server that loads OpenAPI schemas, routes requests, selects examples based on conditions, evaluates runtime expressions, manages state, and generates responses.

## Requirements

### Requirement: OpenAPI schema loading
The mock server SHALL load one or more OpenAPI 3.x or AsyncAPI 3.x schemas (auto-detected by the loader) from files specified via the `--from` CLI option, pairing each with an optional path prefix.

#### Scenario RS.MSC.1: Loading a single schema
- **WHEN** the server starts with `--from api/openapi.yaml`
- **THEN** the server parses the YAML file and validates it as OpenAPI (3.1 or 3.0)

#### Scenario RS.MSC.2: Loading multiple schemas with prefixes
- **WHEN** the server starts with `--from v1.yaml --prefix /v1 --from v2.yaml --prefix /v2`
- **THEN** the server loads both schemas and routes requests under the respective path prefixes

#### Scenario RS.MSC.3: Schema validation failure
- **WHEN** the specified file is not a valid OpenAPI or AsyncAPI 3.x schema
- **THEN** the server fails to start and exits with code 3

#### Scenario RS.MSC.50: Loading an AsyncAPI schema alongside OpenAPI
- **WHEN** the server starts with `--from openapi.yaml --from asyncapi.yaml`
- **THEN** the server auto-detects and loads both specifications through their respective loaders

#### Scenario RS.MSC.51: AsyncAPI channels honor schema prefix
- **WHEN** an AsyncAPI schema is loaded with a prefix
- **THEN** its channel addresses are served under that prefix

### Requirement: Request routing
The mock server SHALL route incoming traffic to the matching OpenAPI path or AsyncAPI channel based on method and path pattern for HTTP, and channel address for ws, so that only defined operations are served.

#### Scenario RS.MSC.4: Routing to exact path
- **WHEN** a GET request arrives at `/users` and the schema defines a GET operation at `/users`
- **THEN** the server selects that operation for processing

#### Scenario RS.MSC.5: Routing with path parameters
- **WHEN** a GET request arrives at `/users/123` and the schema defines a GET operation at `/users/{id}`
- **THEN** the server extracts `id=123` and selects the operation

#### Scenario RS.MSC.6: Routing with prefix
- **WHEN** a schema is loaded with prefix `/v1` and a request arrives at `/v1/users`
- **THEN** the server matches the operation at `/users` within that schema

#### Scenario RS.MSC.7: No matching operation
- **WHEN** a request arrives at a path/method not defined in any loaded schema
- **THEN** the server responds with HTTP 404

#### Scenario RS.MSC.52: Routing an AsyncAPI HTTP channel
- **WHEN** an HTTP request arrives matching an AsyncAPI channel with an `http` binding
- **THEN** the server selects the corresponding operation for processing

#### Scenario RS.MSC.53: Routing an AsyncAPI ws channel
- **WHEN** a ws client connects to a channel address defined in an AsyncAPI schema
- **THEN** the server selects the corresponding receive/send operation for processing

### Requirement: Example selection
The mock server SHALL select an example from the operation's examples collection based on extension conditions.

#### Scenario RS.MSC.8: Selecting correct x-mock-match param when actual and deprecated are provided
- **WHEN** an example has `x-mock-match` parameter
- **AND** an example has `x-mock-params-match` parameter
- **THEN** consider only `x-mock-match` and ignore `x-mock-params-match`, write error message in stderr

#### Scenario RS.MSC.9: Selecting first example when no conditions
- **WHEN** an operation has multiple examples without `x-mock-match` or `x-mock-params-match`
- **THEN** the server selects the first example (by OpenAPI definition order)

#### Scenario RS.MSC.10: Selecting example matching conditions
- **WHEN** an example has `x-mock-match` or `x-mock-params-match` conditions that match the request
- **THEN** the server selects that example

#### Scenario RS.MSC.11: Skipping example with x-mock-skip
- **WHEN** an example has `x-mock-skip: true`
- **THEN** the server skips that example during selection

#### Scenario RS.MSC.12: One-time example removal
- **WHEN** an example with `x-mock-once: true` is selected
- **THEN** the server removes it from future consideration

### Requirement: Runtime expression evaluation
The mock server SHALL evaluate runtime expressions in extension keys and values using request data, state, and environment.

#### Scenario RS.MSC.13: Evaluating path parameter expression
- **WHEN** expression `{$request.path.userId}` appears
- **AND** the request path contains parameter `userId`
- **THEN** the expression evaluates to the parameter value

#### Scenario RS.MSC.14: Evaluating query parameter expression
- **WHEN** expression `{$request.query.page}` appears
- **THEN** the expression evaluates to the query parameter `page`

#### Scenario RS.MSC.15: Evaluating header expression
- **WHEN** expression `{$request.header.accept}` appears
- **THEN** the expression evaluates to the Accept header value

#### Scenario RS.MSC.16: Evaluating body expression
- **WHEN** expression `{$request.body.email}` appears
- **AND** the request body is JSON with property `email`
- **THEN** the expression evaluates to that property

#### Scenario RS.MSC.17: Evaluating cookie expression
- **WHEN** expression `{$request.cookie.session}` appears
- **THEN** the expression evaluates to the session cookie value

#### Scenario RS.MSC.18: Evaluating state expression
- **WHEN** expression `{$state.counter}` appears
- **AND** state contains key `counter`
- **THEN** the expression evaluates to the stored value

#### Scenario RS.MSC.19: Evaluating environment expression
- **WHEN** expression `{$env.NODE_ENV}` appears
- **THEN** the expression evaluates to the environment variable value

### Requirement: State management
The mock server SHALL maintain a mutable state that can be read and written via extensions.

#### Scenario RS.MSC.20: Setting state via x-mock-set-state
- **WHEN** an example with `x-mock-set-state` is matched
- **THEN** the server updates state according to the extension's key-value pairs

#### Scenario RS.MSC.21: Incrementing empty state value with number value
- **WHEN** one of `x-mock-set-state` properties value contains `{ increment: 1 }`
- **AND** previously saved state value for same key is empty (null)
- **THEN** the server sets the corresponding state value to 1 (as number)

#### Scenario RS.MSC.22: Incrementing number state value with positive number value
- **WHEN** one of `x-mock-set-state` properties value contains `{ increment: 1 }`
- **AND** previously saved state value for same key is a number (in string or number form)
- **THEN** the server increments the corresponding state value by 1

#### Scenario RS.MSC.23: Incrementing number state with negative number value
- **WHEN** one of `x-mock-set-state` properties value contains `{ increment: -1 }`
- **AND** previously saved state value for same key is a number (in string or number form)
- **THEN** the server decrements the corresponding state value by 1

#### Scenario RS.MSC.24: Incrementing string state value with positive number value
- **WHEN** one of `x-mock-set-state` properties value contains `{ increment: 1 }`
- **AND** previously saved state value for same key is a string (non convertable to number)
- **THEN** the server prints error message to stdout

#### Scenario RS.MSC.25: Deleting state key
- **WHEN** one of `x-mock-set-state` properties value contains `key: null`
- **THEN** the server removes `key` from state

#### Scenario RS.MSC.26: State isolation
- **WHEN** multiple schemas are loaded
- **THEN** each schema has its own isolated state namespace

### Requirement: Dynamic state path interpolation

Runtime expressions SHALL resolve nested `{$…}` expressions inside the
expression path before performing the lookup. A substituted value SHALL be
treated as a single path segment (dots in the substituted value escaped). A path
that is absent, or whose nested expression resolves to nothing, SHALL evaluate
to `null` without raising a request error.

#### Scenario RS.MSC.61: Reading state by a dynamic path

- **WHEN** expression `{$state.orders.{$request.path.accountId}}` is evaluated
- **AND** the request path parameter `accountId` is `account-1`
- **THEN** the expression evaluates to the value at
  `state[<namespace>]["orders"]["account-1"]`

#### Scenario RS.MSC.62: Unresolved dynamic state path

- **WHEN** the nested expression resolves to nothing, or the resulting path is
  absent
- **THEN** the expression evaluates to `null` (or a value supplied by a
  modifier) and the request is not failed

### Requirement: Atomic state operators

State mutations performed by `x-mock-set-state` operators SHALL be applied
atomically under the state store's write lock, so concurrent requests cannot
lose an append, merge, or increment.

#### Scenario RS.MSC.63: Concurrent appends preserve every item

- **WHEN** concurrent requests append to the same state array
- **THEN** every appended item is present in the final array

### Requirement: Response generation
The mock server SHALL generate HTTP responses based on the selected example.

#### Scenario RS.MSC.27: Response status code
- **WHEN** the selected example includes a `code` field
- **THEN** the server responds with that HTTP status code

#### Scenario RS.MSC.28: Response headers
- **WHEN** the selected example includes `x-mock-headers`
- **THEN** the server includes those headers in the response

#### Scenario RS.MSC.29: Response body
- **WHEN** the selected example includes a `body` field
- **THEN** the server sends that body as the response content respecting mime type

#### Scenario RS.MSC.30: Content-Type header
- **WHEN** the OpenAPI operation defines a response content type
- **THEN** the server adds a Content-Type header matching that type

### Requirement: Request history recording
The mock server SHALL record all processed requests for later retrieval via the management API.

#### Scenario RS.MSC.31: Recording request details
- **WHEN** a request is processed (regardless of match)
- **THEN** the server stores timestamp, URL, method, headers, and parsed body in history

#### Scenario RS.MSC.32: History size limit
- **WHEN** the number of recorded requests exceeds a configurable limit (default 1000)
- **THEN** the server discards oldest entries to stay within the limit

### Requirement: CORS support
The mock server SHALL include CORS headers in responses unless disabled via `--nocors` or environment.

#### Scenario RS.MSC.33: CORS headers present by default
- **WHEN** a request is processed and CORS is not disabled
- **THEN** the response includes appropriate CORS headers (Access-Control-Allow-Origin: * etc.)

#### Scenario RS.MSC.34: CORS disabled
- **WHEN** the server is started with `--nocors` or OASMOCK_NO_CORS=true
- **THEN** responses do not include CORS headers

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

### Requirement: Verbose logging
The mock server SHALL log detailed request/response information when verbose mode is enabled.

#### Scenario RS.MSC.37: Verbose mode enabled via CLI
- **WHEN** the server is started with `--verbose`
- **THEN** the server logs each request's method, path, headers, body, and response details

#### Scenario RS.MSC.38: Verbose mode enabled via environment
- **WHEN** OASMOCK_VERBOSE=true
- **THEN** the server enables verbose logging

### Requirement: Dynamic example TTL expiration
Dynamic examples added with a TTL SHALL be skipped during selection once the TTL has elapsed.

#### Scenario RS.MSC.39: Storing an example with TTL
- **WHEN** a dynamic example is added with a `ttl` in seconds
- **THEN** the server stores the example with its creation timestamp and the specified TTL

#### Scenario RS.MSC.40: Selecting a non-expired TTL example
- **WHEN** a dynamic example has a TTL that has not yet elapsed
- **AND** a request matches that example's route
- **THEN** the example is selected and returned normally

#### Scenario RS.MSC.41: Skipping an expired TTL example
- **WHEN** a dynamic example's TTL has elapsed
- **AND** a request matches that example's route
- **THEN** the expired example is skipped during selection and not returned

#### Scenario RS.MSC.42: TTL=0 means no expiration
- **WHEN** a dynamic example is added with `ttl: 0` or no TTL
- **THEN** the example never expires and behaves as before this change

#### Scenario RS.MSC.43: TTL and once combined
- **WHEN** a dynamic example has both a TTL and `once: true`
- **AND** the example is matched by a request before the TTL elapses
- **THEN** the example is consumed via the once flag and not returned again

### Requirement: Background TTL cleanup
The server SHALL periodically remove expired dynamic examples from memory via a background goroutine.

#### Scenario RS.MSC.44: Sweeping expired examples from storage
- **WHEN** a dynamic example with a TTL has expired
- **AND** the background sweep runs
- **THEN** the expired example is removed from the dynamic examples storage

#### Scenario RS.MSC.45: Cleaning onceExamples on sweep
- **WHEN** an expired TTL example is removed by the background sweep
- **THEN** its corresponding onceExamples entry (if any) is also removed

#### Scenario RS.MSC.46: Preserving non-expired examples
- **WHEN** the background sweep runs
- **AND** examples have not yet expired or have no TTL
- **THEN** those examples remain in storage

#### Scenario RS.MSC.47: Debug logging on removal
- **WHEN** an expired example is removed by the background sweep
- **AND** verbose mode is enabled
- **THEN** a debug-level log entry is emitted containing the route key and example details

#### Scenario RS.MSC.48: Sweep starts on server creation
- **WHEN** a server instance is created
- **THEN** the background goroutine for TTL sweeping is launched

#### Scenario RS.MSC.49: Sweep stops on server shutdown
- **WHEN** the server shuts down
- **THEN** the background goroutine for TTL sweeping is stopped

### Requirement: Form-urlencoded request body parsing
The mock server SHALL decode `application/x-www-form-urlencoded` request bodies into named fields for runtime expression evaluation. Media type matching SHALL be case-insensitive and SHALL ignore parameters such as charset. A single value SHALL become a string, a repeated key SHALL become an array, URL-encoding SHALL be decoded, and an empty value SHALL become an empty string.

#### Scenario RS.MSC.54: Evaluating form-urlencoded body expression
- **WHEN** expression `{$request.body.newClientOrderId}` appears
- **AND** the request body is `application/x-www-form-urlencoded` containing `newClientOrderId=abc`
- **THEN** the expression evaluates to `abc`

#### Scenario RS.MSC.55: Reading repeated form field as array
- **WHEN** the form body contains the same key more than once
- **THEN** `{$request.body.<key>}` evaluates to an array of the values in request order

#### Scenario RS.MSC.56: Decoding URL-encoded form values
- **WHEN** a form value contains `+` or `%XX` escapes
- **THEN** the expression evaluates to the decoded text

#### Scenario RS.MSC.57: Reading an empty form value
- **WHEN** a form field is present with an empty value
- **THEN** the expression evaluates to an empty string rather than an unresolved expression

#### Scenario RS.MSC.58: Coercing form value by request schema type
- **WHEN** a form field is declared as integer, number, boolean, or array in the operation's request-body schema
- **THEN** the expression evaluates to the converted typed value

#### Scenario RS.MSC.59: Falling back to string when no type or conversion applies
- **WHEN** a form field has no declared type, or its value cannot be converted to the declared type
- **THEN** the expression evaluates to the original string value

#### Scenario RS.MSC.60: Falling back to another request-body schema for type hints
- **WHEN** the operation declares no `application/x-www-form-urlencoded` schema
- **THEN** form field type hints are taken from another declared request-body media type such as `application/json`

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

### Requirement: Server lifecycle
The server SHALL support graceful startup and shutdown, including repeated, concurrent, or pre-start shutdown calls, without panicking or racing.

#### Scenario RS.MSC.71: Safe server startup and shutdown
- **WHEN** a server is started and `Shutdown` is called once, repeatedly, concurrently with `Start`, or before `Start`
- **THEN** `Shutdown` returns without error or panic, `Start` returns after shutdown, and concurrent start/shutdown does not race
