# OASMock Architecture Documentation

## Table of Contents
- [OASMock Architecture Documentation](#oasmock-architecture-documentation)
  - [Table of Contents](#table-of-contents)
  - [Overview](#overview)
    - [Diagram Conventions](#diagram-conventions)
  - [1. Component Architecture](#1-component-architecture)
  - [2. Component Details](#2-component-details)
    - [2.1 CLI Component (`cmd/oasmock/`)](#21-cli-component-cmdoasmock)
    - [2.2 Server Component (`internal/server/`)](#22-server-component-internalserver)
    - [2.3 Runtime Component (`internal/runtime/`)](#23-runtime-component-internalruntime)
    - [2.4 Extensions Component (`internal/extensions/`)](#24-extensions-component-internalextensions)
    - [2.5 Loader Component (`internal/loader/`)](#25-loader-component-internalloader)
    - [2.6 State Component (`internal/state/`)](#26-state-component-internalstate)
    - [2.7 History Component (`internal/history/`)](#27-history-component-internalhistory)
    - [2.8 Mock Component (`mock/`)](#28-mock-component-mock)
  - [3. Sequence Flows](#3-sequence-flows)
    - [3.1 CLI Initialization Flow](#31-cli-initialization-flow)
    - [3.2 HTTP Mock Request Flow](#32-http-mock-request-flow)
    - [3.3 Management API - Dynamic Example Addition](#33-management-api---dynamic-example-addition)
  - [4. Interface Definitions](#4-interface-definitions)
    - [4.1 Server Interfaces (`internal/server/interfaces.go`)](#41-server-interfaces-internalserverinterfacesgo)
    - [4.2 Runtime Interfaces (`internal/runtime/expression.go`)](#42-runtime-interfaces-internalruntimeexpressiongo)
    - [4.3 Extension Functions (`internal/extensions/extract.go`)](#43-extension-functions-internalextensionsextractgo)
  - [5. Data Flow Summary](#5-data-flow-summary)
    - [5.1 Initialization Flow](#51-initialization-flow)
    - [5.2 Request Handling Flow](#52-request-handling-flow)
    - [5.3 State Management Flow](#53-state-management-flow)
    - [5.4 History Tracking Flow](#54-history-tracking-flow)
    - [5.5 Dynamic Example Flow](#55-dynamic-example-flow)
  - [6. Design Patterns](#6-design-patterns)
    - [6.1 Dependency Injection](#61-dependency-injection)
    - [6.2 Adapter Pattern](#62-adapter-pattern)
    - [6.3 Factory Pattern](#63-factory-pattern)
    - [6.4 Strategy Pattern](#64-strategy-pattern)
    - [6.5 Observer Pattern](#65-observer-pattern)
  - [7. Testing Architecture](#7-testing-architecture)
    - [7.1 Mock Generation](#71-mock-generation)
    - [7.2 Unit Testing Strategy](#72-unit-testing-strategy)
    - [7.3 Integration Testing](#73-integration-testing)
  - [8. Extension Points](#8-extension-points)
    - [8.1 Custom Data Sources](#81-custom-data-sources)
    - [8.2 Custom Extension Processing](#82-custom-extension-processing)
    - [8.3 Custom State/History Stores](#83-custom-statehistory-stores)
  - [9. Performance Considerations](#9-performance-considerations)
    - [9.1 Memory Management](#91-memory-management)
    - [9.2 Concurrency](#92-concurrency)
    - [9.3 Runtime Evaluation](#93-runtime-evaluation)

## Overview

OASMock is an OpenAPI-based mock server with a modular architecture built in Go. This document describes the system's architecture, components, interfaces, and data flows using PlantUML diagrams for visual clarity.

### Diagram Conventions

All diagrams in this document use Mermaid syntax for broad compatibility across Git SaaS platforms and IDEs:

- **Node styling**: Nodes use `classDef` and `class` for consistent color-coded layers matching the four-layer architecture.
- **Sequence diagrams**: Use `box` for participant grouping, `autonumber` for step numbering, `alt/else` for branching, and `loop` for iterative processes.
- **Flowcharts**: Use `flowchart` with `subgraph` for structural grouping and `classDef` for color-coded node styles.
- **Activation/deactivation**: Sequence diagrams balance every activation with a corresponding deactivation to show processing scope.
- **Figure captions**: Diagrams include figure captions for reference numbering.
- **Unicode symbols**: Emojis and symbols (🎯, ⚙️, 🔧) provide visual semantics.

## 1. Component Architecture

```mermaid
flowchart LR
    subgraph PRES["🎯 Presentation Layer"]
        CLI["CLI<br/>cmd/oasmock/"]
    end
    subgraph APP["⚙️ Application Layer"]
        Server["Server<br/>internal/server/"]
    end
    subgraph DOM["🔧 Domain Layer"]
        Runtime["Runtime<br/>internal/runtime/"]
        Extensions["Extensions<br/>internal/extensions/"]
    end
    subgraph INF["🛠️ Infrastructure Layer"]
        Loader["Loader<br/>internal/loader/"]
        State["State<br/>internal/state/"]
        History["History<br/>internal/history/"]
        Mock["Mock<br/>mock/"]
    end
    subgraph LEGEND["Legend"]
        direction LR
        L1["Presentation"]
        L2["Application"]
        L3["Domain"]
        L4["Infrastructure"]
    end

    CLI -->|Load schemas| Loader
    CLI -->|Start server| Server

    Server -->|"RouteProvider.BuildRouteMappings()"| Loader
    Server -->|ExpressionEvaluator, DataSource factories| Runtime
    Server -->|ExtensionProcessor| Extensions
    Server -->|StateStore operations| State
    Server -->|HistoryStore operations| History

    Extensions -->|Uses Evaluator for param matching| Runtime

    Mock -.->|Mocks all server interfaces| Server
    Mock -.->|Mocks runtime interfaces| Runtime

    classDef green fill:#E8F5E9,stroke:#2E7D32,color:#1B5E20
    classDef blue fill:#E3F2FD,stroke:#1565C0,color:#0D47A1
    classDef purple fill:#F3E5F5,stroke:#7B1FA2,color:#4A148C
    classDef orange fill:#FFF3E0,stroke:#F57C00,color:#E65100
    classDef yellow fill:#FFF8E1,stroke:#FF8F00,color:#FF6F00
    classDef pink fill:#FFEBEE,stroke:#C2185B,color:#880E4F
    classDef teal fill:#E0F2F1,stroke:#00897B,color:#004D40
    classDef gray fill:#F5F5F5,stroke:#616161,color:#424242
    classDef leg fill:none,stroke:#ccc,color:#424242

    class CLI green
    class Server blue
    class Runtime purple
    class Extensions orange
    class Loader yellow
    class State pink
    class History teal
    class Mock gray
    class L1 green
    class L2 blue
    class L3 purple
    class L4 yellow
```

*Figure 1: High-level component architecture*

## 2. Component Details

### 2.1 CLI Component (`cmd/oasmock/`)
**Purpose**: Command-line interface using Cobra framework.
- **Key Files**:
  - `root.go` - Root command setup and error handling
  - `mock.go` - Main mock server command with configuration parsing
  - `main.go` - Application entry point
- **Responsibilities**:
  - Parse command-line flags and environment variables
  - Validate configuration (ports, paths, etc.)
  - Load OpenAPI schemas via Loader component
  - Initialize and start Server component
  - Handle interrupt signals for graceful shutdown
- **Dependencies**: Server, Loader

### 2.2 Server Component (`internal/server/`)
**Purpose**: Core HTTP/WebSocket server and component coordination.
- **Key Files**:
  - `server.go` - Main server implementation (Controller) + HTTP handlers
  - `tls.go` - Optional HTTPS listener lifecycle (`ListenTLS`/`ServeTLS`), certificate loading and TLS version policy
  - `interfaces.go` - All public interfaces and dependency definitions
  - `engine.go` - `exampleEngine`: selection, templating, state, async rendering (implements `MessageRenderer`)
  - `registry.go` - `exampleRegistry`: x-mock-once markers, dynamic examples, TTL sweep
  - `convert.go` - Single loader↔server route/type conversion points
  - `hubmanager.go` - `hubManager` (implements `ConsumerBus`): SignalR hubs + ws broadcast
  - `event_server.go` - `eventBus`: event broker coordination on `MessageRenderer` + `ConsumerBus`; classification, partition delivery, management-stream observer
  - `event_broker.go` - `eventBroker`: subscription registry + dispatch (pure)
  - `job_scheduler.go` - `jobScheduler`: per-example interval jobs (pure)
  - `manage_ws.go` - management WebSocket live event hub (`/_mock/stream`): global `seq`, filter-matched bounded subscriber queues, writer goroutines, overflow close, lifecycle envelopes
  - `stream_filter.go` - plural multi-value stream filter parsing/validation and envelope matching (request-context aware, shared history field helpers)
  - `exchange.go` - per-exchange lifecycle context (`requestId`, `acceptedSeq`, request filter view), `request.accepted`/`response.sent` publication and example-pick hook
  - `builtin_triggers.go` - connect/receive built-in firing + consumer lifecycle notifications
  - `server_management.go` - Management API endpoints
  - `server_example.go` / `server_eval.go` / `server_state.go` - Thin Server forwarders (selection/templating/state)
  - `jsonrpc.go` - JSON-RPC handler (gateway requests)
  - `jsonrpc_protocol.go` - JSON-RPC 2.0 protocol parsing and error responses
  - `wrappers.go` - dependency wrapper implementations (stores, factories, processors)
  - `protocol.go` - Protocol adapter interface + registry (http/ws)
  - `pathparams.go` - chi route param extraction for `{$channel.*}`
  - `http_adapter.go` - AsyncAPI http channel serving
  - `ws_adapter.go` - WebSocket serving + connection registry
  - `signalr_hub.go` - SignalR hub overlay (negotiate, handshake, framing)
  - `async_message.go` - AsyncAPI message selection/rendering
- **Public Interfaces**:
  - `RouteProvider` - Builds route mappings from OpenAPI/AsyncAPI schemas
  - `ProtocolAdapter` - Per-protocol serving strategy (http/ws)
  - `MessageHandler` - AsyncAPI message rendering via shared pipeline
  - `StateStore` - Manages namespaced state with CRUD operations
  - `HistoryStore` - Stores request/response history records
  - `RpcProtocol` - Parses JSON-RPC bodies and formats error responses (gateway)
  - `MessageRenderer` - Narrow rendering surface (engine) consumed by hub/event bus/adapters
  - `ConsumerBus` - Payload emission to SignalR streams + ws consumers (hub manager)
  - **Note:** runtime-expression evaluation, data-source construction and
    `x-mock-*` extension processing are owned by the example engine
    (`internal/extensions`/`internal/runtime`) and are not exposed as server
    interfaces.
- **Responsibilities**:
  - HTTP request routing using Chi router
  - Optional HTTPS listener sharing the router, state, history and event runtime
  - WebSocket upgrades and connection lifecycle
  - SignalR hub serving for documents with root `x-signalr`
  - Event-driven push bus decoupling REST producers from ws consumers
  - Middleware stack (CORS, logging, history); effective response delay is applied at mock emission/reply boundaries, never on management routes
  - Response generation and example selection (OpenAPI + AsyncAPI)
  - Runtime expression evaluation coordination
  - Extension processing and state updates
   - Management API endpoints (`/_mock/examples`, `/_mock/requests`, async-mocking surface)
   - RPC gateway dispatch (JSON-RPC to operation mapping via `x-rpc`)
- **Dependencies**: Loader, Runtime, Extensions, State, History, AsyncAPI, Gorilla WebSocket

### 2.3 Runtime Component (`internal/runtime/`)
**Purpose**: Runtime expression evaluation engine.
- **Key Files**:
  - `expression.go` - Core expression parsing and evaluation
- **Public Interfaces**:
  - `DataSource` - `Get(path string) (any, bool)` interface
  - `Evaluator` - `AddSource(name, source)`, `Evaluate(expr) (any, error)`
- **Implementations**:
  - `RequestSource` - Access to HTTP request data (path params, query, headers, body, cookies)
  - `StateSource` - Access to namespaced server state
  - `EnvSource` - Access to environment variables
  - `MessageSource` - AsyncAPI message payload/headers (`{$message.*}`)
  - `ChannelSource` - AsyncAPI channel parameters (`{$channel.*}`)
  - `EventSource` - Event bus payload (`{$event.*}`)
- **Responsibilities**:
  - Parse dot-separated paths with escape support (`path.id`, `query.page`)
  - Evaluate runtime expressions (`{$request.path.id | default:0}`)
  - Apply modifiers (`default:`, `getByPath:`, `toJWT`)
- **Dependencies**: None (self-contained)

### 2.4 Extensions Component (`internal/extensions/`)
**Purpose**: OpenAPI/AsyncAPI extension processing for advanced mock behavior.
- **Key Files**:
  - `extract.go` - Extension extraction utilities
  - `match.go` - Parameter matching with JSON schema validation
  - `example_value.go` - `ExampleValue` wrapper abstracting both example sources
- **Supported Extensions**:
  - `x-mock-set-state` - Set server state after response
  - `x-mock-skip` - Skip example from selection
  - `x-mock-once` - Use example only once
  - `x-mock-match` - Conditional example selection (legacy alias: `x-mock-params-match`)
  - `x-mock-headers` - Custom response headers
  - `x-mock-interval` / `x-mock-delay` / `x-mock-drop` - Periodically driven / delayed / transport-dropped example behavior
  - `x-event-trigger` - Fire a named event from an OpenAPI example
- **Functions**:
  - `ExtractSetState()`, `ExtractParamsMatch()`, `ExtractHeaders()`, `ExtractEventTriggers()`
  - `EvaluateParamsMatch()` - Uses Runtime.Evaluator for expression evaluation
  - `ExtractSkip()`, `ExtractOnce()`
  - `ClassifyTrigger()` - classifies an example into event-driven / periodic / reply
  - `OpenAPIExampleValue()` / `NewExampleValue()` - source-agnostic wrappers
- **Responsibilities**:
  - Extract extension values from OpenAPI and AsyncAPI examples
  - Validate JSON schemas for parameter matching
  - Evaluate runtime expressions in match conditions
  - Uniform example selection behavior across spec kinds (parity)
- **Dependencies**: Runtime (for expression evaluation)

### 2.5 Loader Component (`internal/loader/`)
**Purpose**: OpenAPI/AsyncAPI schema loading and route mapping.
- **Key Files**:
  - `schema.go` - Schema loading, detection, and validation
  - `router.go` - Route mapping construction
  - `decode.go` - YAML/JSON generic decoding for spec-type detection
  - `asyncapi/` - Neutral AsyncAPI document view + structural validation
- **Key Types**:
  - `SchemaInfo` - Loaded spec (OpenAPI or AsyncAPI) with prefix and `Kind`
  - `RouteMapping` - Route information for server routing (protocol/action/messages)
- **Functions**:
  - `LoadSchemas(sources, prefixes) ([]SchemaInfo, error)` - Load multiple schemas
  - `detectKind(data)` - Dispatch on root key (`openapi` vs `asyncapi`)
  - `BuildRouteMappings(infos)` - OpenAPI + AsyncAPI route construction
  - `OpenAPIPatternToChi(pattern) string` - Convert OpenAPI patterns to Chi format
- **Responsibilities**:
  - Autodetect spec type by root version key (no extra flags)
  - Load and validate OpenAPI 3.0 and AsyncAPI 3.0.0/3.1.0 files
  - Map AsyncAPI channels to `http`/`ws` routes by protocol binding
  - Handle path/address prefixing for multi-schema scenarios
- **Dependencies**: `kin-openapi` (OpenAPI), `internal/asyncapi` (AsyncAPI)

### 2.6 State Component (`internal/state/`)
**Purpose**: Thread-safe, namespaced key-value state management.
- **Key Files**:
  - `state.go` - Thread-safe state manager implementation
  - `internal/statepath/path.go` - Shared dot-path rules (`Split`/`Get`/`Set`/`Delete`, `\.` escaping) used by both state writes and runtime reads
- **Key Type**:
  - `Manager` - Main state manager with sync.RWMutex
- **Operations**:
  - `Get(namespace, path) (any, bool)` - Retrieve value at a dot-path
  - `Set(namespace, path, value)` - Set a value, creating intermediate objects
  - `Increment(namespace, path, delta) (float64, error)` - Atomic increment at a path
  - `Delete(namespace, path)` - Remove a leaf at a path
  - `Mutate(namespace, path, fn) (any, error)` - Atomic read-modify-write under the write lock; `fn` errors leave state unchanged
  - `ClearNamespace(namespace)` - Remove one namespace
  - `ClearAll()` - Remove every namespace
  - `GetNamespace(namespace) map[string]any` - Get all namespace data (deep copy)
  - `GetAll() map[string]map[string]any` - Get all state (deep copy)
- **Responsibilities**:
  - Thread-safe concurrent access management
  - Namespace isolation for multi-schema support
  - Identical dot-path semantics for writes and runtime-expression reads
  - JSON-serializable value storage
- **Dependencies**: `internal/statepath` (path rules only)

### 2.7 History Component (`internal/history/`)
**Purpose**: Request/response history storage with fixed-size ring buffer.
- **Key Files**:
  - `history.go` - Ring buffer implementation
- **Key Types**:
  - `RequestRecord` - Exchange details (method, path, headers, body) plus the monotonic `Seq`, `Protocol`, `Direction` and `ResolvedPath` metadata
  - `ResponseRecord` - HTTP response details (status, headers, body, duration)
  - `RingBuffer` - Fixed-size circular buffer
- **Operations**:
  - `Add(record RequestRecord) uint64` - Add request record (overwrites oldest when full). A non-zero preassigned `Seq` (the live stream's accepted sequence) is preserved and advances the fallback counter so later auto-assigned records never collide; zero still auto-assigns. The counter is not reset by `Clear`.
  - `GetAll() []RequestRecord` - Get all records (chronological)
  - `Count() int` - Current record count
  - `Capacity() int` - Buffer capacity
  - `Clear()` - Remove all records
- **Responsibilities**:
  - Efficient storage with memory bounds
  - Chronological record retrieval
  - Thread-safe concurrent access
- **Dependencies**: None (self-contained)

### 2.8 RPC Protocol Subsystem (`internal/server/` and `internal/loader/`)
**Purpose**: JSON-RPC 2.0 gateway enabling procedure dispatch by body field instead of URL path.
- **Key Files**:
  - `internal/server/jsonrpc.go` - RPC handler (batch support, notification handling)
  - `internal/server/jsonrpc_protocol.go` - JSON-RPC 2.0 protocol (parse, error responses)
  - `internal/loader/rpc.go` - `x-rpc` extension parsing
  - `internal/loader/rpc_config.go` - RPC configuration types
- **Key Interfaces**:
  - `RpcProtocol` - `ParseBody()`, `ErrorResponse()`, `ContentType()`
  - `RpcCall` - Parsed call representation (Procedure, ID, Raw body)
- **Responsibilities**:
  - Parse batch and single JSON-RPC request bodies
  - Dispatch each call through the example selection pipeline
  - Handle notifications (no response entry)
  - Generate standard JSON-RPC 2.0 error responses
- **Dependencies**: Extensions (for x-mock-* processing), Runtime (expression evaluation)

### 2.9 Mock Component (`mock/`)
**Purpose**: Generated interface mocks for unit testing.
- **Packages**:
  - `mock_runtime` - Mocks for runtime interfaces (`DataSource`, `Evaluator`)
  - `mock_server` - Mocks for server interfaces (`RouteProvider`, `StateStore`, etc.)
- **Generation**:
  - Generated via `go:generate mockgen` directives
  - Separate packages for importability in tests
  - `_mock.go` suffix (not `_test.go`)
- **Responsibilities**:
  - Provide mock implementations for interface testing
  - Enable clean unit testing with dependency injection
  - Support test-driven development
- **Dependencies**: All interface packages (generated from them)

### 2.10 AsyncAPI Subsystem

OASMock autodetects AsyncAPI 3.0.0/3.1.0 files (root key `asyncapi`, version major 3) and serves them alongside OpenAPI. The AsyncAPI subsystem adds:

- **Loader autodetect** (`internal/loader/schema.go`): `detectKind` dispatches on the root version key; no new CLI flags.
- **Neutral document view** (`internal/asyncapi/`): channels, operations, messages, bindings, examples with `x-mock-*` extensions; root `x-signalr` capture. The vendored `benelser/go-asyncapi` parser is isolated behind this package.
- **Protocol adapters** (`internal/server/protocol.go`): `ProtocolAdapter` strategies registered keyed by protocol. `httpAdapter` reuses the HTTP pipeline; `wsAdapter` upgrades WebSockets and tracks a connection registry.
- **SignalR overlay** (`internal/server/signalr_hub.go`): a document with root `x-signalr` is served as one SignalR hub — `POST {hubPath}/negotiate`, token-correlated ws upgrade, `\x1e` framing, handshake. Streams map to channels (`StreamInvocation` → held-open `StreamItem`); one-shot invocations map to operations (`Invocation` → `Completion`); event-driven items append into open streams via the open-stream registry.
- **Event broker** (`internal/server/event_broker.go`): OpenAPI examples fire named events via `x-event-trigger`; AsyncAPI message examples are classified at load (event-driven via closed `{$event.*}` templates in `x-mock-match`, periodically driven via `x-mock-interval`, or reply) and registered keyed by match identity + schema scope. Classification uses the shared template parser (malformed/unclosed `{$` text stays literal) and is strict and atomic: mixed closed event/reply templates, an interval alongside any `x-mock-match`, a templated `{$event.name}` identity (whole or embedded), or fractional timing values are load errors, and a failed schema never partially registers. Delivery runs the shared selection pipeline against the event context and narrows to per-connection recipients via a two-phase `{$connection.*}` partition (broadcast fast path otherwise). `POST /_mock/events` (a `name`-based fire; the event identity is the required `name` field) fires events ad-hoc; built-ins `connect`/`receive` are actually fired from ws/SignalR lifecycle and inbound hooks gated by a cheap `hasSubscribers` check.
- **Scheduler** (`internal/server/job_scheduler.go`): per-example `{id, interval, deliver func()}` interval jobs drive periodically driven examples, with per-delivery templating against current state/env; shutdown cancels all jobs, `DELETE /_mock/examples/{id}` cancels individual ones.
- **Async mocking management API**: `/_mock/async/{messages,consumers}` plus `DELETE /_mock/async/consumers/{connectionId}` (canonical, protocol-neutral resource model), `/_mock/events` (name-based fire), `/_mock/examples` (unified sync/async injection with strict oneOf validation and runtime `conditions`/`interval`/`delay`, plus `DELETE /_mock/examples/{id}`), `/_mock/stream` (management WebSocket notifications). The removed `/_mock/ws/*`, `/_mock/events/fire`, `/_mock/async/push` and `/_mock/async/disconnect` surface answers plain 404 like any unknown route.
- **Management live stream** (`internal/server/manage_ws.go`, `stream_filter.go`, `exchange.go`): `/_mock/stream` is a live-only event stream (no replay). After registration the first frame is a `subscribed` control frame with `ts` and no `seq`; domain envelopes (`event`, `push`, `consumer`, `schedule`, `request`, `response`, `example`) each carry one global monotonically increasing `seq` assigned atomically with timestamp assignment, per-subscriber filter evaluation and bounded-queue enqueue under one hub lock. The sequence advances even with zero subscribers. `request.accepted` is emitted after body capture and before handling/response delay with unique `requestId`, protocol, method/path/resolvedPath, query, headers, parsed/raw body and connectionId when applicable; management routes under `/_mock/` and outbound server push deliveries emit no request lifecycle events (pushes carry only `push` envelopes with global `seq`). `response.sent` carries only response-phase data (status code where applicable, headers, parsed/raw body, duration and effective delay) and is emitted at the actual transport write-completion boundary for sync HTTP/RPC, AsyncAPI HTTP, raw WS replies/acks/errors and SignalR completions/errors; drops, cancellations and disconnects without a written response emit none. `example.picked` is emitted for every static/dynamic OpenAPI/AsyncAPI selection with stable public `exampleId`, route/channel, protocol, `once`/`consumed` and request/connection correlation; one-shot events publish only after atomic consumption/released registry lock and only for the winner. Consumer lifecycle envelopes carry full captured metadata (connectionId, channel, actual protocol, path, query, headers, open streams) plus close code/reason when known; reconnect is observed as a disconnected/connected pair with no synthesized event. Connect-time filters include legacy `events`/`channels` globs plus plural multi-value `types` (canonical `type.action`/`type` globs), `methods`, `paths`, `path_globs`, `path_prefixes`, `protocols`, `response_codes`, `body.<field>` and `query.<field>` (OR within a parameter, AND across; comma-separated and repeated keys); request filters gate `request.accepted`, `response.sent` and request-correlated `example.picked` via captured exchange context, `response_codes` gates only `response.sent`, and inapplicable fields never exclude an envelope. Invalid filter values return HTTP 400 before upgrade while non-upgrade requests stay HTTP 405; only `protocols` (http/ws/signalr) and integer `response_codes` are validated at upgrade, other filter values match literally. Each subscriber has a bounded queue drained by its own writer goroutine; publishing never blocks request handling, and overflow closes that subscriber with WebSocket code 1013 without affecting other subscribers. Request history remains independent of stream subscriptions/backpressure and `GET /_mock/requests` stays the authoritative snapshot: history `seq` is the accepted live-event sequence (sparse, opaque, acceptance-ordered), `from_seq` remains exclusive and direction-aware, and outbound push history records allocate from the same global counter.
- **Templating parity**: `{$message.*}`, `{$channel.*}`, `{$event.*}` data sources; `ExampleValue` wrapper unifies selection across OpenAPI/AsyncAPI; state/history integration uses each schema's isolated namespace.
- **Dynamic async reply pipeline**: `POST /_mock/examples` classifies AsyncAPI conditions into exactly one plane—emission (closed `{$event.*}` templates or `interval`) or dynamic reply (closed `{$request.*}`/`{$message.*}`/`{$channel.*}` templates, optionally `{$connection.*}` on WS/SignalR, or no conditions). Condition keys and string values are string templates: closed `{$...}` tokens (whole or embedded) are interpolated, unmatched/unclosed `{$` stays literal, rendered strings compare with exact string equality (string-vs-number keeps numeric coercion; JSON-schema objects keep typed keys), and templated `{$event.name}` identities are rejected. Reply examples are keyed by protocol + method + full channel/route pattern and selected dynamically before static spec examples, with atomic global `once`, match-time `ttl`, and match-time payload/header rendering. `MessageHandler` returns a transport-neutral `ReplyResult` (`Produced`, payload, optional HTTP status/headers, delay). HTTP applies dynamic status/headers (user `Content-Type` wins) and waits on context-aware timers; WS and SignalR use a per-connection FIFO reply scheduler (cap 1024 pending writes, max delay 86,400,000 ms, overflow closes with code 1013 reason `reply queue full`, pending writes cancel on close/shutdown). WS receive connect snapshots skip conditioned reply examples; SignalR inbound invocations and initial stream snapshots use the reply path while subsequent pushes remain emission. Request history stays inbound-oriented: async records are written before any reply delay or transport write and are not rewritten after cancellation/disconnect; items expose the effective `delay` and record `responseCode: 0` for dropped exchanges.
- **Unified delay and drop fault model**: global `--delay` defaults to 0 and applies as a base to all mocked HTTP/WS/SignalR/event/RPC emissions, overridden by a declared local delay (including explicit 0) and excluded from sync/async management endpoints; RPC batches wait the maximum effective delay. Reply/response examples may declare `drop: reset|close`: a shared HTTP executor hijacks and resets/closes without writing, while WS/SignalR enqueue ordered drop actions on the per-connection scheduler. Shutdown cancels pending delays/drops and closes affected sockets.
- **Unsupported protocols** (`amqp`, `kafka`, ...) fail startup with exit code 3.

## 3. Sequence Flows

### 3.1 CLI Initialization Flow

```mermaid
sequenceDiagram
    autonumber

    actor User as 👤 User
    box 🎯 CLI Component
        participant CLI as 🖥️ CLI<br/>(cmd/oasmock)
    end
    box 🛠️ Loader Component
        participant Loader as 📚 loader.LoadSchemas
    end
    box ⚙️ Server Component
        participant ServerNew as 🏗️ server.New
        participant RouteProvider as 🔧 RouteProvider
        participant ServerStart as 🚀 Server.Start
        participant HTTPServer as 🌐 http.Server
    end
    box 💾 Infrastructure Components
        participant StateStore as 💾 StateStore
        participant HistoryStore as 📜 HistoryStore
        participant RuntimeFactories as ⚙️ Runtime Factories
    end

    Note over User,CLI: === Configuration Phase ===
    User->>+CLI: Execute `oasmock mock --from ...`
    CLI->>CLI: Parse flags & config (viper)
    CLI-->>User: Validate configuration

    Note over CLI,Loader: === Schema Loading ===
    CLI->>+Loader: LoadSchemas(sources, prefixes)
    loop for each source
        Loader->>Loader: loadSingleSchema()
        Loader->>Loader: openapi3.NewLoader().LoadFromData()
        Loader->>Loader: spec.Validate()
    end
    Loader-->>-CLI: []loader.SchemaInfo

    Note over CLI,ServerNew: === Server Initialization ===
    CLI->>+ServerNew: New(config, schemas)
    ServerNew->>ServerNew: Convert schemas to server.SchemaInfo
    ServerNew->>ServerNew: Create default dependencies
    ServerNew->>+RouteProvider: BuildRouteMappings(schemas)
    RouteProvider->>RouteProvider: Process OpenAPI paths/operations
    RouteProvider-->>-ServerNew: []server.RouteMapping
    ServerNew->>StateStore: Initialize state manager
    ServerNew->>HistoryStore: Initialize ring buffer
    ServerNew->>RuntimeFactories: Create data source factories
    ServerNew->>ServerNew: Initialize routeMap, onceExamples
    ServerNew->>ServerNew: setupRouter() with middleware
    ServerNew-->>-CLI: *Server instance

    Note over CLI,HTTPServer: === Server Startup ===
    CLI->>+ServerStart: Listen() (binds the HTTP port)
    ServerStart-->>-CLI: Bound port (OS-assigned when --port 0)
    opt TLS configured
        CLI->>+ServerStart: ListenTLS() (loads cert/key, binds the TLS port)
        ServerStart-->>-CLI: Bound TLS port (OS-assigned when --tls-port 0)
    end
    CLI->>+ServerStart: Serve(listener) and ServeTLS(tlsListener) (goroutines)
    ServerStart->>+HTTPServer: Serve(ln) / ServeTLS(tlsLn)
    ServerStart-->>-CLI: Server running
    CLI->>CLI: Wait for interrupt signal
    CLI-->>-User: Server ready message
```

*Figure 2: CLI startup sequence*

**Description**:
1. **User Interaction**: CLI component parses command-line arguments and validates configuration
2. **Schema Loading**: Loader component loads and validates OpenAPI schemas from files
3. **Server Creation**: Server component initializes with dependencies including RouteProvider for route mapping
4. **Dependency Setup**: Infrastructure components (StateStore, HistoryStore, RuntimeFactories) are initialized
5. **Server Startup**: HTTP server starts listening on configured port

### 3.2 HTTP Mock Request Flow

```mermaid
sequenceDiagram
    autonumber

    actor Client as 👤 HTTP Client
    box ⚙️ Server Component
        participant Router as 🛣️ Server Router
        participant Mapping as 📍 RouteMapping
        participant ResponseGen as 📄 Response Generator
    end
    box 🔧 Runtime Component
        participant Evaluator as ⚡ Runtime.Evaluator
        participant RequestSource as 📤 RequestSource
        participant StateSource as 💾 StateSource
        participant EnvSource as 🌍 EnvSource
    end
    box 🔌 Extensions Component
        participant ExtProcessor as 🔌 ExtensionProcessor
    end

    Note over Client,Router: === Request Reception & Middleware ===
    Client->>+Router: GET /v1/users/123
    Router->>Router: Middleware stack execution

    Note over Router,Mapping: === Route Lookup ===
    Router->>+Mapping: Route lookup via routeKey()
    Mapping-->>-Router: RouteMapping struct

    Note over Router,Evaluator: === Runtime Environment Setup ===
    Router->>+Evaluator: runtime.NewEvaluator()
    Evaluator->>+RequestSource: AddSource("request", source)
    RequestSource->>RequestSource: Parse path/query/headers/body
    RequestSource-->>-Evaluator: DataSource ready
    Evaluator->>+StateSource: AddSource("state", source)
    StateSource->>StateSource: Get namespace data
    StateSource-->>-Evaluator: DataSource ready
    Evaluator->>+EnvSource: AddSource("env", source)
    EnvSource->>EnvSource: Read OS environment
    EnvSource-->>-Evaluator: DataSource ready
    Evaluator-->>-Router: Configured evaluator

    Note over Router,Router: === Response Selection & Processing ===
    Router->>Router: selectResponse(mapping, evaluator)
    Router->>Router: selectMediaType(response)
    Router->>Router: selectDynamicExample() / selectExample()

    Router->>+ExtProcessor: ExtractSetState(example)
    ExtProcessor-->>Router: map[string]any
    Router->>ExtProcessor: ExtractParamsMatch(example)
    ExtProcessor-->>Router: ParamsMatch
    Router->>ExtProcessor: EvaluateParamsMatch(params, evaluator)
    ExtProcessor->>ExtProcessor: Evaluate runtime expressions
    ExtProcessor-->>-Router: bool match result

    Note over Router,ResponseGen: === Response Generation ===
    Router->>+ResponseGen: generateResponse(example, evaluator)
    ResponseGen->>ResponseGen: Evaluate runtime expressions
    ResponseGen->>ResponseGen: Apply state updates via StateStore
    ResponseGen-->>-Router: body, headers, statusCode

    Note over Client,Router: === Final Response ===
    Router->>Client: HTTP Response (200 OK)
    deactivate Router
```

*Figure 3: HTTP request handling sequence*

**Description**:
1. **Request Reception**: Server component receives HTTP request and processes middleware
2. **Route Resolution**: RouteMapping lookup finds matching OpenAPI operation
3. **Runtime Setup**: Runtime component creates evaluator with data sources (Request, State, Env)
4. **Response Selection**: Server selects appropriate response based on operation and examples
5. **Extension Processing**: Extensions component processes x-mock-* extensions and evaluates conditions
6. **Response Generation**: Final response generated with evaluated runtime expressions

### 3.3 Management API - Dynamic Example Addition

```mermaid
sequenceDiagram
    autonumber

    actor Client as 👤 HTTP Client
    box ⚙️ Server Component
        participant Router as 🛣️ Server Router
        participant Validator as ✅ Request Validator
        participant Mapping as 📍 RouteMapping
        participant DynStore as ➕ Dynamic Examples Store
        participant ResponseBuilder as 📤 Response Builder
    end

    Note over Client,Router: === Request Reception ===
    Client->>+Router: POST /_mock/examples<br/>Content-Type: application/json
    Router->>Router: Parse JSON body

    Note over Router,Validator: === Request Validation ===
    Router->>+Validator: validateAddExampleRequest(body)
    Validator->>Validator: JSON schema validation (gojsonschema)
    alt Invalid Schema
        Validator-->>Router: Validation error
        Router-->>Client: 400 Bad Request<br/>{"error": "..."}
    else Valid Schema
        Validator-->>-Router: Validation passed
    end

    Note over Router,Mapping: === Route Matching ===
    Router->>+Mapping: Find matching route<br/>(Pattern, Method)
    Mapping->>Mapping: Search through []RouteMapping
    alt No Match Found
        Mapping-->>Router: nil
        Router-->>Client: 400 No matching route
    else Match Found
        Mapping-->>-Router: *RouteMapping
    end

    Note over Router,DynStore: === Dynamic Example Creation ===
    Router->>+DynStore: Create dynamicExample struct
    DynStore->>DynStore: Parse conditions, response
    DynStore->>DynStore: Generate unique ID
    DynStore-->>-Router: dynamicExample ready

    Note over Router,DynStore: === Storage Operation ===
    Router->>DynStore: Store under routeKey
    DynStore->>DynStore: Append to examples slice
    DynStore-->>Router: Success

    Note over Client,Router: === Success Response ===
    Router->>+ResponseBuilder: Build success response
    ResponseBuilder->>ResponseBuilder: JSON encoding
    ResponseBuilder-->>-Router: Success message
    Router-->>Client: 200 OK<br/>{"success": true, "id": "dynex-...", "message": "Example added"}
    deactivate Router
```

*Figure 4: Dynamic example addition via management API*

**Description**:
1. **API Request**: Client sends POST request to management API endpoint
2. **Request Validation**: Server validates JSON payload against schema
3. **Route Matching**: Find existing RouteMapping for the specified path/method
4. **Example Creation**: Create dynamic example with conditions and response
5. **Storage**: Store example in Server's dynamic examples map
6. **Response**: Return success message with generated example ID

## 4. Interface Definitions

### 4.1 Server Interfaces (`internal/server/interfaces.go`)

```go
// RouteProvider builds route mappings from OpenAPI schemas
type RouteProvider interface {
    BuildRouteMappings(schemas []SchemaInfo) ([]RouteMapping, error)
}

// StateStore manages state per namespace
type StateStore interface {
    Get(namespace, key string) (any, bool)
    Set(namespace, key string, value any)
    Increment(namespace, key string, delta float64) (float64, error)
    Delete(namespace, key string)
    Mutate(namespace, path string, fn func(current any) (any, error)) (any, error)
    GetNamespace(namespace string) map[string]any
    GetAll() map[string]map[string]any
    ClearNamespace(namespace string)
    ClearAll()
}

// HistoryStore stores request history records
type HistoryStore interface {
    Add(record RequestRecord) uint64
    GetAll() []RequestRecord
    Count() int
    Capacity() int
    Clear()
}

// DataSource represents a source of data for runtime expressions
type DataSource interface {
    Get(path string) (any, bool)
}

// Runtime-expression evaluation, data-source construction and x-mock-*
// extension processing are owned by the example engine (`internal/extensions`)
// and are not dependency-injected interfaces. The engine's `MessageRenderer`
// surface (below) is the narrow contract the async subsystems consume.

// Dependencies holds all dependencies for the Server. Only the stores and the
// route provider are injected; the example engine owns runtime-expression
// evaluation, data-source construction and extension processing directly.
type Dependencies struct {
    RouteProvider RouteProvider
    StateStore    StateStore
    HistoryStore  HistoryStore
}
```

### 4.2 Runtime Interfaces (`internal/runtime/expression.go`)

```go
// DataSource represents a source of data for runtime expressions
type DataSource interface {
    Get(path string) (any, bool)
}

// Evaluator evaluates runtime expressions using available data sources
type Evaluator interface {
    AddSource(name string, source DataSource)
    Evaluate(expr string) (any, error)
}

// RequestSource provides access to request data
type RequestSource struct {
    PathParams  map[string]string
    QueryParams map[string][]string
    Headers     map[string][]string
    Body        any
    Cookies     map[string]string
}

// StateSource provides access to server state
type StateSource struct {
    Data map[string]any
}

// EnvSource provides access to environment variables
type EnvSource struct {
    Env map[string]string
}
```

### 4.3 Extension Functions (`internal/extensions/extract.go`)

```go
// ExtractParamsMatch extracts the x-mock-match (or x-mock-params-match) extension from an example.
func ExtractParamsMatch(ex *openapi3.Example) (ParamsMatch, bool)

// ExtractSkip extracts x-mock-skip extension
func ExtractSkip(ex *openapi3.Example) bool

// ExtractOnce extracts x-mock-once extension
func ExtractOnce(ex *openapi3.Example) bool

// ExtractSetState extracts x-mock-set-state extension
func ExtractSetState(ex *openapi3.Example) (map[string]any, bool)

// ExtractHeaders extracts x-mock-headers extension
func ExtractHeaders(ex *openapi3.Example) (map[string]any, bool)

// EvaluateParamsMatch evaluates parameter matching conditions.
// The ParamsMatch type is an alias for map[string]any (defined in extensions/match.go).
func EvaluateParamsMatch(pm ParamsMatch, eval runtime.Evaluator) (bool, error)
```

## 5. Data Flow Summary

### 5.1 Initialization Flow
```
User → CLI → Load schemas → Build route mappings → Create Server → Start HTTP server
```

### 5.2 Request Handling Flow
```
HTTP Request → Server Router → RouteMapping lookup → Build data sources → 
Evaluate expressions → Select response/example → Process extensions → 
Generate response → Update state/history → Return HTTP response
```

### 5.3 State Management Flow
```
x-mock-set-state extension → ExtensionProcessor → StateStore operations
```

### 5.4 History Tracking Flow
```
Request/Response → HistoryStore (RingBuffer) → Management API queries
```

### 5.5 Dynamic Example Flow
```
Management API request → Validation → Route matching → Create dynamic example → 
Store in Server → Future requests can use dynamic example
```

### 5.6 JSON-RPC Flow
```
JSON-RPC request → RpcProtocol.ParseBody → Per-call dispatch (batch) →
RouteMapping lookup by procedure name → Expression evaluation →
Example selection → State / history / response collection
```

## 6. Design Patterns

### 6.1 Dependency Injection
- Server accepts `Dependencies` struct with all interfaces
- Enables testability and flexibility

### 6.2 Adapter Pattern
- Wrappers convert concrete types to interface implementations
- `wrappers.go` adapts `state.Manager` to `StateStore` interface

### 6.3 Factory Pattern
- Factories create data source instances (`RequestSourceFactory`, etc.)
- Enables runtime creation of data sources

### 6.4 Strategy Pattern
- Different data sources and evaluators can be plugged in
- Extension processing strategies for different x-mock-* extensions

### 6.5 History Tracking / State Exposure
- History ring buffer tracks all requests/responses for later inspection
- State is path-aware (dot-separated nested keys, `\.` literal dot) and queryable
  through the management API: `GET /_mock/state`, `GET/POST/DELETE
  /_mock/state/{namespace}` (raw schema prefix; empty prefix via `/_mock/state`
  or `/_mock/state/`), `DELETE /_mock/state`. State writes take a `values` map
  of plain values and `x-mock-set-state` operators, evaluate expressions in keys
  and values against a pre-apply namespace state + env snapshot, validate before
  mutating, and then apply keys independently (not a transaction; partial
  application on target conflicts); the request body is limited to 1 MiB. The
  store surface is `Get/Set/Increment/Delete`, atomic `Mutate`, and
  `ClearNamespace/ClearAll`.
- Middleware-based recording pattern decouples tracking from business logic

## 7. Testing Architecture

### 7.1 Mock Generation
- Generated via `go:generate mockgen` directives
- Separate `mock/` directory with package suffixes
- `_mock.go` files (not `_test.go`) for importability

### 7.2 Unit Testing Strategy
- Test interfaces with generated mocks
- Dependency injection enables isolated testing
- Example: Test `RouteProvider` without actual HTTP server

### 7.3 Integration Testing
- End-to-end tests in `test/` directory
- Test complete request/response cycles
- Management API integration tests

## 8. Extension Points

### 8.1 Custom Data Sources
- Implement `DataSource` interface for custom data access
- Register via `Evaluator.AddSource()`

### 8.2 Custom Extension Processing
- Implement `ExtensionProcessor` interface
- Add support for new x-mock-* extensions

### 8.3 Custom State/History Stores
- Implement `StateStore` or `HistoryStore` interfaces
- Replace default implementations via `Dependencies`

### 8.4 Custom RPC Protocols
- Implement `RpcProtocol` interface (`ParseBody`, `ErrorResponse`, `ContentType`)
- Configure via `x-rpc.protocolType` in the OpenAPI spec

## 9. Performance Considerations

### 9.1 Memory Management
- Ring buffer for history prevents unbounded growth
- State per namespace enables memory isolation
- Schema caching in loader reduces file I/O

### 9.2 Concurrency
- Thread-safe state manager with `sync.RWMutex`
- Concurrent request handling via Go HTTP server
- Read/write locks for efficient concurrent access

### 9.3 Runtime Evaluation
- Expression caching could be added for performance
- Simple path parsing algorithm with O(n) complexity
