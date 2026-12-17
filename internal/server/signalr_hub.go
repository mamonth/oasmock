package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"

	"github.com/gorilla/websocket"
	"github.com/mamonth/oasmock/internal/asyncapi"
	"github.com/mamonth/oasmock/internal/extensions"
	"github.com/mamonth/oasmock/internal/loader"
)

// signalRNegotiate is the negotiate endpoint response (RS.SHR.8-9).
type signalRNegotiate struct {
	ConnectionToken     string                      `json:"connectionToken"`
	ConnectionID        string                      `json:"connectionId"`
	NegotiateVersion    int                         `json:"negotiateVersion"`
	AvailableTransports []signalRAvailableTransport `json:"availableTransports"`
}

type signalRAvailableTransport struct {
	Transport       string   `json:"transport"`
	TransferFormats []string `json:"transferFormats"`
}

// signalRHub is the SignalR overlay serving a single AsyncAPI document
// declared with root-level x-signalr (design D7). It owns the HTTP transport
// (negotiate/upgrade), the protocol framing and the document model; connection
// and open-stream state lives in the signalRConnRegistry it delegates to.
type signalRHub struct {
	renderer MessageRenderer
	path     string // hub path, e.g. "/hub"
	doc      *asyncapi.Document
	prefix   string
	channels map[string]*asyncapi.Channel
	ops      map[string]*asyncapi.Operation

	// hooks is wired by the Server for built-in triggers and consumer
	// lifecycle notifications (D5).
	hooks builtInHooks

	// conns owns tokens, connections and open streams.
	conns *signalRConnRegistry

	// record, when set, records inbound exchanges in request history with
	// protocol="signalr" (RS.ATM.22).
	record exchangeRecorder
}

// exchangeRecorder records a transport-level exchange. It is the narrow hook
// the SignalR hub uses so it never depends on the Server or the history store.
type exchangeRecorder func(in InboundMessage, address string, status int, responseBody []byte, meta exchangeMeta)

// setHooks wires built-in trigger and lifecycle callbacks into the hub.
func (h *signalRHub) setHooks(hooks builtInHooks) {
	h.hooks = hooks
}

// setExchangeRecorder installs the inbound exchange recorder.
func (h *signalRHub) setExchangeRecorder(record exchangeRecorder) {
	h.record = record
}

// recordInbound records a successful inbound SignalR exchange. It is a no-op
// when no recorder is installed.
func (h *signalRHub) recordInbound(sc *signalRConnection, address string, payload []byte, res ReplyResult, ex *exchangeContext) {
	if h.record == nil {
		return
	}
	headers := make(map[string]string, len(sc.headers))
	for k, v := range sc.headers {
		if len(v) > 0 {
			headers[k] = v[0]
		}
	}
	status := 200
	body := res.Payload
	if res.Drop != extensions.DropNone {
		status = 0
		body = nil
	}
	h.record(InboundMessage{
		Payload:      payload,
		Headers:      headers,
		ConnectionID: sc.id,
		Protocol:     asyncapi.ProtocolSignalR,
		ResolvedPath: sc.path,
		Exchange:     ex,
	}, address, status, body, exchangeMeta{Delay: res.DelayMs, Drop: res.Drop})
}

// signalRExchangePayload returns the JSON payload of an inbound invocation: a
// single argument directly, an array for several, or an empty object.
func signalRExchangePayload(args []any) []byte {
	if len(args) == 1 {
		data, _ := json.Marshal(args[0])
		return data
	}
	if len(args) > 1 {
		data, _ := json.Marshal(args)
		return data
	}
	return []byte("{}")
}

// signalRConnection is a single SignalR client connection.
type signalRConnection struct {
	id        string
	token     string
	conn      *websocket.Conn
	writer    *wsWriter
	scheduler *replyScheduler
	streams   map[string]*signalRStream // invocationId -> open stream
	// query/headers capture the upgrade-time metadata for {$connection.*}
	// evaluation (RS.EXT.27).
	query   map[string][]string
	headers map[string][]string
	// path is the concrete upgrade path (including any path-parameter values,
	// e.g. a per-account {accountId} segment) for per-account addressing
	// (RS.SHR.26).
	path       string
	pathParams map[string]string
}

// signalRStream is an open client-initiated stream over a channel.
type signalRStream struct {
	invocationID string
	channelID    string
	connID       string
	// pending is true until the initial snapshot has been written; pending
	// streams still route pushes behind the snapshot on the ordered scheduler
	// but are not reported as open streams until the snapshot write begins.
	pending  atomic.Bool
	canceled atomic.Bool
}

// newSignalRHub creates a hub for a document with root x-signalr.
func newSignalRHub(renderer MessageRenderer, doc *asyncapi.Document, prefix string) *signalRHub {
	hub := &signalRHub{
		renderer: renderer,
		doc:      doc,
		prefix:   prefix,
		channels: make(map[string]*asyncapi.Channel),
		ops:      make(map[string]*asyncapi.Operation),
		conns:    newSignalRConnRegistry(),
	}
	if doc != nil {
		hub.path = signalRPath(doc)
		for _, ch := range doc.Channels {
			hub.channels[ch.ID] = ch
		}
		for _, op := range doc.Operations {
			hub.ops[op.ID] = op
		}
	}
	return hub
}

// newSignalRHubAtPath creates a hub at an explicit path (used by tests and
// when the caller controls the hub path directly).
func newSignalRHubAtPath(s *Server, path, prefix string, doc *asyncapi.Document) *signalRHub {
	hub := newSignalRHub(s.engine, doc, prefix)
	hub.path = normalizeHubPath(path)
	return hub
}

// signalRPath extracts the hub path from the root x-signalr extension.
func signalRPath(doc *asyncapi.Document) string {
	if doc == nil || doc.SignalR == nil {
		return ""
	}
	if p, ok := doc.SignalR.Raw["path"].(string); ok && p != "" {
		return normalizeHubPath(p)
	}
	return ""
}

// normalizeHubPath ensures the hub path starts with "/" and has no trailing "/".
func normalizeHubPath(path string) string {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return strings.TrimRight(path, "/")
}

// prefixPath applies the schema prefix to a hub-relative path.
func (h *signalRHub) prefixPath(rel string) string {
	prefix := strings.TrimSuffix(h.prefix, "/")
	if prefix == "" {
		return rel
	}
	return prefix + rel
}

// negotiatePath is the full negotiate endpoint URL.
func (h *signalRHub) negotiatePath() string {
	return h.prefixPath(h.path + "/negotiate")
}

// upgradePath is the full WebSocket upgrade URL.
func (h *signalRHub) upgradePath() string {
	return h.prefixPath(h.path)
}

// negotiate handles POST {hubPath}/negotiate (RS.SHR.8-10).
func (h *signalRHub) negotiate(w http.ResponseWriter, r *http.Request) {
	// Reject negotiate requests for a transport this server cannot serve
	// (RS.SHR.10): only WebSockets is offered, anything else is HTTP 400.
	if transport := r.URL.Query().Get("transport"); transport != "" && !isSignalRWebSockets(transport) {
		writeJSONError(w, http.StatusBadRequest, "unsupported transport "+transport)
		return
	}
	token, connID := h.conns.issueToken()
	resp := signalRNegotiate{
		ConnectionToken:  token,
		ConnectionID:     connID,
		NegotiateVersion: 1,
		AvailableTransports: []signalRAvailableTransport{
			// Only the Text transfer format is offered: the handshake rejects
			// binary frames (RS.SHR.8, RS.SHR.15), so advertising Binary would
			// promise a capability the server then disconnects.
			{Transport: "WebSockets", TransferFormats: []string{"Text"}},
		},
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

// isSignalRWebSockets reports whether the transport name is the WebSockets
// transport (case-insensitive), which is the only one this server offers.
func isSignalRWebSockets(transport string) bool {
	return strings.EqualFold(transport, "webSockets") || strings.EqualFold(transport, "websockets")
}

// serveUpgrade handles a WebSocket upgrade to the hub path (RS.SHR.11-13).
func (h *signalRHub) serveUpgrade(w http.ResponseWriter, r *http.Request) {
	// Only the WebSockets transport can upgrade (RS.SHR.10).
	if transport := r.URL.Query().Get("transport"); transport != "" && !isSignalRWebSockets(transport) {
		writeJSONError(w, http.StatusBadRequest, "unsupported transport "+transport)
		return
	}
	idParam := r.URL.Query().Get("id")
	connID := ""
	token := idParam
	if idParam != "" {
		var ok bool
		connID, ok = h.conns.consumeToken(idParam)
		if !ok {
			writeJSONError(w, http.StatusNotFound, "unknown connection token")
			return
		}
	} else {
		// Fresh internally generated connection id (RS.SHR.13).
		_, connID = h.conns.freshToken()
		token = connID + "-t"
	}

	conn, err := wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}

	wr := newWSWriter(conn)
	scheduler := newReplyScheduler(maxPendingReplyWrites, func() {
		wr.writeClose(websocket.CloseTryAgainLater, "reply queue full")
		wr.close()
	})

	pathParams := addressParams(r)
	if len(pathParams) == 0 {
		pathParams = extractPatternParams(h.upgradePath(), r.URL.Path)
	}
	sc := &signalRConnection{
		id:         connID,
		token:      token,
		conn:       conn,
		writer:     wr,
		scheduler:  scheduler,
		streams:    make(map[string]*signalRStream),
		query:      r.URL.Query(),
		headers:    lowerHeaderKeys(r.Header),
		path:       r.URL.Path,
		pathParams: pathParams,
	}
	h.conns.register(sc)

	channel := hubDefaultChannel(h)
	info := ConsumerInfo{
		ConnectionID: connID,
		Channel:      channel,
		Query:        sc.query,
		Headers:      sc.headers,
		Path:         sc.path,
		Protocol:     asyncapi.ProtocolSignalR,
	}
	if h.hooks.OnConnect != nil {
		h.hooks.OnConnect(channel, connID, info)
	}
	if h.hooks.Connect != nil {
		h.hooks.Connect(channel, connID, info)
	}

	var readErr error
	defer func() {
		// Capture the consumer's open streams and metadata before unregistering
		// so the disconnected envelope carries full identity (RS.AMG.44-45).
		info.Streams = h.snapshotStreams(sc)
		// The connection's open streams are discarded with the connection
		// object: unregistering makes them undiscoverable (openStreamsForChannel
		// iterates the registry), so no separate stream cleanup is needed.
		scheduler.close()
		h.conns.unregister(connID)
		wr.close()
		if h.hooks.OnDisconnect != nil {
			h.hooks.OnDisconnect(channel, connID, info, closeInfoFromReadError(readErr, wr))
		}
	}()

	readErr = h.runConnection(sc)
}

// shutdown cancels pending delayed reply writes on every live hub connection.
func (h *signalRHub) shutdown() {
	if h == nil || h.conns == nil {
		return
	}
	for _, sc := range h.conns.connections() {
		sc.scheduler.close()
	}
}

// buildSignalRHubs constructs a SignalR hub for each AsyncAPI document
// declaring root x-signalr (design D7).
func buildSignalRHubs(renderer MessageRenderer, schemas []SchemaInfo) []*signalRHub {
	var hubs []*signalRHub
	for _, schema := range schemas {
		if schema.Kind != loader.KindAsyncAPI || schema.Async == nil || schema.Async.SignalR == nil {
			continue
		}
		hub := newSignalRHub(renderer, schema.Async, schema.Prefix)
		if hub.path == "" {
			continue
		}
		hubs = append(hubs, hub)
	}
	return hubs
}

// registerSignalRHubs registers negotiate + upgrade endpoints for all hubs.
func (s *Server) registerSignalRHubs(r interface {
	Post(string, http.HandlerFunc)
	Get(string, http.HandlerFunc)
}) {
	for _, hub := range s.hubMgr.hubs {
		r.Post(hub.negotiatePath(), hub.negotiate)
		r.Get(hub.upgradePath(), hub.serveUpgrade)
	}
}

// snapshotStreams captures a connection's non-pending open streams for
// consumer lifecycle metadata before it is unregistered (RS.AMG.44-45).
func (h *signalRHub) snapshotStreams(sc *signalRConnection) []map[string]string {
	if sc == nil {
		return nil
	}
	h.conns.mu.Lock()
	defer h.conns.mu.Unlock()
	var out []map[string]string
	for invocationID, st := range sc.streams {
		if st.pending.Load() {
			continue
		}
		out = append(out, map[string]string{
			"connectionId": sc.id,
			"invocationId": invocationID,
			"streamId":     st.channelID,
		})
	}
	return out
}
