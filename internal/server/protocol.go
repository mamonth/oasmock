package server

import (
	"context"
	"net/http"

	"github.com/mamonth/oasmock/internal/asyncapi"
	"github.com/mamonth/oasmock/internal/extensions"
)

// RenderIntent distinguishes an inbound reply evaluation from a connect-time
// receive snapshot emission (design D2). The zero value is the inbound reply
// path used by HTTP requests, WebSocket frames and SignalR invocations.
type RenderIntent int

const (
	// RenderIntentReply evaluates an inbound message/request as a reply.
	RenderIntentReply RenderIntent = iota
	// RenderIntentReceiveSnapshot renders a receive channel's connect snapshot;
	// conditioned dynamic reply examples are skipped for it.
	RenderIntentReceiveSnapshot
)

// InboundMessage is a message received from a client on an AsyncAPI channel.
type InboundMessage struct {
	// Payload is the raw message bytes received from the client.
	Payload []byte
	// Headers carries request headers (HTTP) or message headers (ws).
	Headers map[string]string
	// PathParams carries resolved channel address parameters.
	PathParams map[string]string
	// QueryParams carries request query parameters for HTTP async requests.
	QueryParams map[string][]string
	// Cookies carries parsed request cookies for HTTP async requests.
	Cookies map[string]string
	// ConnectionID identifies the ws consumer connection.
	ConnectionID string
	// Protocol is the transport that carried the message ("http", "ws" or
	// "signalr"). It is set by the protocol adapter that owns the exchange.
	Protocol string
	// ResolvedPath is the concrete request path with path parameters
	// substituted. It is recorded alongside the route pattern kept in Path.
	ResolvedPath string
	// Intent distinguishes an inbound reply from a connect-time receive
	// snapshot. The zero value is RenderIntentReply.
	Intent RenderIntent
	// Connection metadata captured at upgrade for {$connection.*} on WS and
	// SignalR reply contexts (HTTP has no persistent connection).
	ConnectionChannel string
	ConnectionQuery   map[string][]string
	ConnectionHeaders map[string][]string
	ConnectionPath    string
	// Exchange is the server-captured lifecycle context for this inbound
	// exchange (requestId, acceptedSeq, request filter view).
	Exchange *exchangeContext
}

// ReplyResult is the outcome of rendering an AsyncAPI inbound message through
// the shared reply pipeline. Produced distinguishes "no reply" from a produced
// reply whose payload is empty or null (design D5, task 3.1).
type ReplyResult struct {
	// Produced reports whether a reply example/message was rendered.
	Produced bool
	// Payload is the rendered reply payload bytes.
	Payload []byte
	// StatusCode is an optional HTTP status code (0 means the adapter default).
	StatusCode int
	// Headers are optional rendered HTTP response headers (fresh per match).
	Headers map[string]string
	// DelayMs is the effective reply write delay in milliseconds rendered at
	// match time (local delay when declared, otherwise the global default).
	DelayMs int
	// Drop is the declared transport drop outcome (empty when absent).
	Drop extensions.DropMode
}

// MessageHandler renders an AsyncAPI message example for a route through the
// shared selection pipeline and returns the transport-neutral reply result.
type MessageHandler interface {
	HandleMessage(ctx context.Context, in InboundMessage) (ReplyResult, error)
}

// MessageHandlerFunc adapts a function to the MessageHandler interface.
type MessageHandlerFunc func(ctx context.Context, in InboundMessage) (ReplyResult, error)

// HandleMessage implements MessageHandler.
func (f MessageHandlerFunc) HandleMessage(ctx context.Context, in InboundMessage) (ReplyResult, error) {
	return f(ctx, in)
}

// ProtocolAdapter serves AsyncAPI routes for one protocol binding (design D4).
// The adapter owns protocol-specific transport concerns; message rendering is
// delegated to the shared MessageHandler pipeline.
type ProtocolAdapter interface {
	// Protocol returns the binding name this adapter serves (e.g. "http", "ws").
	Protocol() string
	// Handler builds the HTTP handler that serves an AsyncAPI route mapping.
	Handler(mapping *RouteMapping, handler MessageHandler) http.HandlerFunc
}

// defaultProtocolAdapters is the set of adapters seeded for a new server.
func defaultProtocolAdapters(keepalive *asyncapi.WSKeepalive) map[string]ProtocolAdapter {
	return map[string]ProtocolAdapter{
		asyncapi.ProtocolHTTP: &httpProtocolAdapter{},
		asyncapi.ProtocolWS:   newWSProtocolAdapter(keepalive),
	}
}

// wsRegistry returns the ws protocol adapter's connection registry, or nil
// when the ws adapter is not registered.
func (s *Server) wsRegistry() *connectionRegistry {
	if a, ok := s.protocolAdapters[asyncapi.ProtocolWS].(*wsProtocolAdapter); ok && a != nil {
		return a.registry
	}
	return nil
}

// adapterForProtocol returns the registered protocol adapter for a binding.
func (s *Server) adapterForProtocol(protocol string) ProtocolAdapter {
	return s.protocolAdapters[protocol]
}
