package server

//go:generate mockgen -destination=interfaces_mock_test.go -package=server . RouteProvider,StateStore,HistoryStore,RpcProtocol

import (
	"github.com/mamonth/oasmock/internal/eventbus"
	"github.com/mamonth/oasmock/internal/extensions"
	"github.com/mamonth/oasmock/internal/history"
	"github.com/mamonth/oasmock/internal/loader"
	"github.com/mamonth/oasmock/internal/runtime"
)

// RouteProvider builds route mappings from OpenAPI schemas.
type RouteProvider interface {
	// BuildRouteMappings creates route mappings from loaded schemas.
	BuildRouteMappings(schemas []SchemaInfo) ([]RouteMapping, error)
}

// RouteMapping is a route mapping for a single OpenAPI operation or AsyncAPI
// channel/operation. It aliases loader.RouteMapping so the server never owns a
// mirror copy of the loader's routing model (single source of truth).
type RouteMapping = loader.RouteMapping

// SchemaInfo holds a loaded spec (OpenAPI or AsyncAPI) and its path prefix. It
// aliases loader.SchemaInfo; the server consumes the loader's model directly.
type SchemaInfo = loader.SchemaInfo

// StateStore manages state per namespace.
type StateStore interface {
	// Get returns the value for the given path in the namespace. An unescaped
	// dot is a nested separator; `\.` is a literal dot.
	Get(namespace, key string) (any, bool)
	// Set sets a value at the given path in the namespace, creating
	// intermediate objects as needed.
	Set(namespace, key string, value any)
	// Increment increments a numeric value at the given path in the namespace.
	// If the path does not exist, it is initialized to delta.
	// Returns the new value.
	Increment(namespace, key string, delta float64) (float64, error)
	// Delete removes the value at the given path from the namespace.
	Delete(namespace, key string)
	// Mutate atomically transforms the value at path under the write lock.
	// exists reports whether the path is present (distinguishing an explicit
	// null value from an absent key). On fn error the state is left unchanged.
	Mutate(namespace, path string, fn func(current any, exists bool) (any, error)) (any, error)
	// GetNamespace returns all key-value pairs in the namespace.
	GetNamespace(namespace string) map[string]any
	// GetAll returns all state across all namespaces.
	GetAll() map[string]map[string]any
	// ClearNamespace removes all state for a namespace.
	ClearNamespace(namespace string)
	// ClearAll removes all state across every namespace.
	ClearAll()
}

// HistoryStore stores request history records.
type HistoryStore interface {
	// Add adds a request record to the store and returns its assigned sequence.
	Add(record RequestRecord) uint64
	// GetAll returns all request records.
	GetAll() []RequestRecord
	// Count returns the number of records in the store.
	Count() int
	// Capacity returns the maximum capacity of the store.
	Capacity() int
	// Clear removes all records from the store.
	Clear()
}

// RequestRecord captures details of an HTTP request served by the mock. It
// aliases history.RequestRecord so the server and store share one record type.
type RequestRecord = history.RequestRecord

// ResponseRecord captures details of the HTTP response. It aliases
// history.ResponseRecord.
type ResponseRecord = history.ResponseRecord

// RpcProtocol parses RPC request bodies and formats error responses.
type RpcProtocol interface {
	// ParseBody parses a request body into an ordered sequence of entries. A
	// valid call yields an entry with Call set; a malformed batch element
	// yields an entry with Error set (code -32600) and does not abort the
	// other elements. It returns a fatal error only when the body itself is
	// unparseable JSON or is neither an object nor an array; the error carries
	// a JSON-RPC code (see rpcErrorCode).
	ParseBody(body []byte) ([]RpcEntry, error)
	ErrorResponse(code int, message string, id any) []byte
	ContentType() string
}

// RpcEntry is one slot of a parsed JSON-RPC body: either a valid call or a
// per-element protocol error, preserving the request order for batch responses.
type RpcEntry struct {
	Call  *RpcCall        // non-nil for a valid call
	Error *RpcParsedError // non-nil for a malformed element
}

// RpcParsedError is a per-element JSON-RPC error captured during batch
// parsing (for example a batch element missing the jsonrpc or method field).
// Per the JSON-RPC 2.0 spec, a malformed element is answered with -32600 and
// does not abort the other elements.
type RpcParsedError struct {
	Code int
	ID   any
}

// RpcCall represents a single parsed RPC call.
type RpcCall struct {
	Procedure string
	Raw       any
	ID        any
	HasID     bool
}

// Dependencies holds all dependencies for the Server. Only the stores and the
// route provider are injected; the example engine owns runtime-expression
// evaluation, data-source construction and extension processing directly.
type Dependencies struct {
	RouteProvider RouteProvider
	StateStore    StateStore
	HistoryStore  HistoryStore
}

// MessageRenderer is the message-rendering surface consumed by the SignalR
// hub, the event bus and the async protocol adapters. It narrows the
// dependencies of those subsystems to the example-selection/templating core
// instead of the whole Server. exampleEngine implements it.
type MessageRenderer interface {
	// SelectAsyncExample selects a message example using the shared x-mock-*
	// semantics.
	SelectAsyncExample(message *loader.MessageSpec, evaluator runtime.Evaluator, opID string) (*MessageExampleView, string)
	// RenderMessageSpecs renders the first selectable example across the given
	// message specs.
	RenderMessageSpecs(messages []*loader.MessageSpec, prefix, opID string, in InboundMessage) (int, []byte, error)
	// RenderAsyncPayload evaluates runtime expressions in an example payload.
	RenderAsyncPayload(example *MessageExampleView, evaluator runtime.Evaluator) ([]byte, error)
	// ApplySetState applies x-mock-set-state against a schema namespace.
	ApplySetState(stateMap map[string]any, eval runtime.Evaluator, prefix string)
	// NewStateSource builds the runtime state source for a schema namespace.
	NewStateSource(prefix string) *runtime.StateSource
	// NewEnvSource builds the runtime environment-variable source.
	NewEnvSource() *runtime.EnvSource
}

// ConsumerInfo is a delivery candidate: a raw ws consumer or a SignalR
// connection with open streams, carrying the connection context captured at
// upgrade for {$connection.*} evaluation.
type ConsumerInfo struct {
	ConnectionID string
	Channel      string
	Query        map[string][]string
	Headers      map[string][]string
	Streams      []map[string]string
	// Path is the concrete upgrade path of a SignalR connection (including
	// captured path-parameter values such as a per-account {accountId} segment)
	// for per-account recipient selection (RS.SHR.26, RS.AMG.32).
	Path string
	// Protocol is the consumer transport: "ws" for raw WebSocket consumers or
	// "signalr" for SignalR connections (design D7).
	Protocol string
}

// ConsumerBus emits rendered payloads to channel consumers (SignalR open
// streams and/or raw ws broadcast) and enumerates delivery candidates for
// per-connection recipient partitioning. hubManager implements it.
type ConsumerBus interface {
	// SignalRPush emits a payload into a SignalR hub channel's open streams or
	// as a server invocation when none are open (RS.SHR.18-19).
	SignalRPush(address string, payload []byte)
	// WSBroadcast sends a payload to every connected raw ws consumer of a
	// channel address.
	WSBroadcast(address string, payload []byte)
	// Candidates returns every consumer of a channel address (raw ws and
	// SignalR) with the connection context captured at upgrade.
	Candidates(address string) []ConsumerInfo
	// PushTo delivers a payload to one candidate consumer (its open streams,
	// falling back to a server invocation on the same connection).
	PushTo(consumer ConsumerInfo, address string, payload []byte)
}

// asyncDriver is the event/interval-driven delivery surface the HTTP pipeline
// consumes. It is implemented by eventBus so the server and its tests can
// depend on a narrow contract instead of the concrete bus.
type asyncDriver interface {
	fire(name string, payload map[string]any, schema string, global bool, delay *eventbus.DelaySchedule)
	fireManagement(name string, payload map[string]any, schema string, global bool, delayMs int)
	fireTargeted(name string, payload map[string]any, schema string, recipient ConsumerInfo)
	hasSubscribers(name, schema string) bool
	doneChannel() <-chan struct{}
	registerEventSubscriptions(schemas []SchemaInfo) error
	shutdown()
	registerRuntimeExample(id, address, prefix string, spec *loader.MessageExampleSpec) (extensions.TriggerKind, string, error)
	removeIntervalJob(jobID string)
	removeEventSubscription(prefix, id string)
}
