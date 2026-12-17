package server

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mamonth/oasmock/internal/asyncapi"
	"github.com/mamonth/oasmock/internal/extensions"
)

// wsUpgrader upgrades incoming HTTP requests to WebSocket connections.
var wsUpgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	// The mock accepts connections from any origin.
	CheckOrigin: func(r *http.Request) bool { return true },
}

// wsReadIdleBounds is how long a consumer may go without sending any frame
// before the connection is considered dead and the read loop exits. It bounds
// the lifetime of silently-dead peers so their goroutines and registrations
// are not leaked. It remains the default for raw ws channels and the fixed
// bound for SignalR and the management stream.
const wsReadIdleBounds = asyncapi.DefaultWSReadIdle

// wsKeepaliveSettings is the resolved, concrete keepalive policy for one
// connection. It is derived from the built-in defaults, overlaid with the
// global configuration and then with per-channel overrides.
type wsKeepaliveSettings struct {
	readIdle          time.Duration
	readIdleExtension time.Duration
	pingInterval      time.Duration
	writeExtendsRead  bool
}

// deadline returns the effective idle deadline (idle plus extension). A value
// of zero means idle reaping is disabled for the connection.
func (s wsKeepaliveSettings) deadline() time.Duration {
	if s.readIdle <= 0 {
		return 0
	}
	return s.readIdle + s.readIdleExtension
}

// resolveWSKeepalive overlays the global and per-channel keepalive settings on
// top of the built-in defaults (60s idle, no extension, no server ping, no
// write-triggered extension).
func resolveWSKeepalive(global, channel *asyncapi.WSKeepalive) wsKeepaliveSettings {
	s := wsKeepaliveSettings{readIdle: wsReadIdleBounds}
	applyWSKeepalive(&s, global)
	applyWSKeepalive(&s, channel)
	return s
}

// applyWSKeepalive overlays the non-nil fields of one override set.
func applyWSKeepalive(s *wsKeepaliveSettings, o *asyncapi.WSKeepalive) {
	if o == nil {
		return
	}
	if o.ReadIdle != nil {
		s.readIdle = *o.ReadIdle
	}
	if o.ReadIdleExtension != nil {
		s.readIdleExtension = *o.ReadIdleExtension
	}
	if o.PingInterval != nil {
		s.pingInterval = *o.PingInterval
	}
	if o.WriteExtendsRead != nil {
		s.writeExtendsRead = *o.WriteExtendsRead
	}
}

// armWSKeepalive installs the ping/pong handlers that refresh the read
// deadline and sets the initial deadline. When effective is zero the deadline
// and handlers are left at their defaults (the default ping handler still
// answers pings with pongs). Pongs are written with WriteControl, which
// gorilla permits concurrently with data writes.
func armWSKeepalive(conn *websocket.Conn, wr *wsWriter, effective time.Duration, writeExtendsRead bool) {
	if effective <= 0 {
		return
	}
	refresh := func() { _ = conn.SetReadDeadline(time.Now().Add(effective)) }
	conn.SetPingHandler(func(appData string) error {
		refresh()
		return conn.WriteControl(websocket.PongMessage, []byte(appData), time.Now().Add(wsWriteDeadline))
	})
	conn.SetPongHandler(func(string) error {
		refresh()
		return nil
	})
	if writeExtendsRead && wr != nil {
		wr.touch = refresh
	}
	refresh()
}

// serveRawPings sends a WebSocket ping on the given interval until stop closes.
// Pings are control frames, so they go through WriteControl (concurrency-safe
// with data writes) rather than the serialized data writer.
func serveRawPings(conn *websocket.Conn, interval time.Duration, stop <-chan struct{}) {
	if interval <= 0 {
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			_ = conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(wsWriteDeadline))
		}
	}
}

// wsWriter serializes writes to a WebSocket connection. gorilla/websocket
// permits a single writer goroutine; management pushes, event delivery and
// the adapter's own replies all write through this lock.
type wsWriter struct {
	mu   sync.Mutex
	conn *websocket.Conn
	// touch, when set, refreshes the connection's read deadline after a
	// successful write (the optional write-triggered idle extension). It is
	// assigned before the connection becomes reachable through the registry.
	touch func()
	// writeHook, when set, replaces the network write (test seam for blocked
	// writers and frame capture).
	writeHook func(messageType int, data []byte)
	// closeMu protects close metadata observed for consumer lifecycle events.
	closeMu     sync.Mutex
	closeCode   int
	closeReason string
}

// setCloseInfo records a server-initiated close code/reason so lifecycle
// observers can report it on disconnect (RS.AMG.45).
func (w *wsWriter) setCloseInfo(code int, reason string) {
	if w == nil {
		return
	}
	w.closeMu.Lock()
	w.closeCode = code
	w.closeReason = reason
	w.closeMu.Unlock()
}

// closeInfo returns the server-initiated close metadata when set.
func (w *wsWriter) closeInfo() (int, string) {
	if w == nil {
		return 0, ""
	}
	w.closeMu.Lock()
	defer w.closeMu.Unlock()
	return w.closeCode, w.closeReason
}

// newWSWriter wraps a connection so every write goes through its mutex.
func newWSWriter(conn *websocket.Conn) *wsWriter { return &wsWriter{conn: conn} }

// wsWriteDeadline bounds each write so a stalled peer does not block the
// connection's writer forever.
const wsWriteDeadline = 10 * time.Second

// writeFrame serializes all writes behind the connection's write mutex (the
// gorilla/websocket single-writer rule). It reports whether a frame was
// actually written.
func (w *wsWriter) writeFrame(messageType int, data []byte) bool {
	if w == nil || (w.conn == nil && w.writeHook == nil) || len(data) == 0 {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.writeFrameLocked(messageType, data)
}

// writeFrameLocked writes a frame while the caller already holds the write
// mutex, or when the writer is nil (test doubles). It reports whether the
// frame write succeeded.
func (w *wsWriter) writeFrameLocked(messageType int, data []byte) bool {
	if w == nil || (w.conn == nil && w.writeHook == nil) || len(data) == 0 {
		return false
	}
	if w.writeHook != nil {
		w.writeHook(messageType, data)
		return true
	}
	_ = w.conn.SetWriteDeadline(time.Now().Add(wsWriteDeadline))
	if err := w.conn.WriteMessage(messageType, data); err != nil {
		return false
	}
	if w.touch != nil {
		w.touch()
	}
	return true
}

// writeFrameAfter runs update while holding the connection's write mutex,
// then writes the frame under the same lock. This makes a state change atomic
// with the frame that announces it: a concurrent push that observes the state
// change cannot write its own frame ahead of the announcement. It reports
// whether the frame was written.
func (w *wsWriter) writeFrameAfter(update func() bool, messageType int, data []byte) bool {
	if w != nil {
		w.mu.Lock()
		defer w.mu.Unlock()
	}
	if update != nil && !update() {
		return false
	}
	return w.writeFrameLocked(messageType, data)
}

// write sends a text frame and reports whether it was written.
func (w *wsWriter) write(data []byte) bool {
	return w.writeFrame(websocket.TextMessage, data)
}

// writeMessage sends a raw frame (used for pong replies).
func (w *wsWriter) writeMessage(messageType int, data []byte) {
	w.writeFrame(messageType, data)
}

// writeError sends a JSON-encoded error object on the connection and reports
// whether it was written.
func (w *wsWriter) writeError(err error) bool {
	data, _ := json.Marshal(map[string]string{"error": err.Error()})
	return w.write(data)
}

// writeClose sends a normal close frame with a reason.
func (w *wsWriter) writeClose(code int, reason string) {
	w.writeFrame(websocket.CloseMessage, websocket.FormatCloseMessage(code, reason))
}

// abort closes the connection without a close frame (simulated abrupt drop,
// RS.AMG.17).
func (w *wsWriter) abort() {
	w.close()
}

// dropReset closes the connection without a close frame, forcing a TCP RST
// where the underlying transport supports SO_LINGER.
func (w *wsWriter) dropReset() {
	if w == nil || w.conn == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if tcp := unwrapTCPConn(w.conn.UnderlyingConn()); tcp != nil {
		_ = tcp.SetLinger(0)
	}
	_ = w.conn.Close()
}

// dropClose sends a normal WebSocket close frame (code 1000) and closes the
// connection.
func (w *wsWriter) dropClose() {
	if w == nil || w.conn == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = w.conn.SetWriteDeadline(time.Now().Add(wsWriteDeadline))
	_ = w.conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
	_ = w.conn.Close()
}

// applyWSDrop executes a declared drop mode on an ordered connection scheduler
// and cancels pending actions on that scheduler.
func applyWSDrop(wr *wsWriter, scheduler *replyScheduler, mode extensions.DropMode) {
	switch mode {
	case extensions.DropReset:
		wr.dropReset()
	case extensions.DropClose:
		wr.dropClose()
	}
	if scheduler != nil {
		scheduler.close()
	}
}

// close closes the connection.
func (w *wsWriter) close() {
	if w == nil || w.conn == nil {
		return
	}
	_ = w.conn.Close()
}

// wsConnection is a single registered WebSocket consumer connection. Metadata
// (query, headers, path) is captured at upgrade for {$connection.*} evaluation.
type wsConnection struct {
	id        string
	channel   string
	writer    *wsWriter
	query     map[string][]string
	headers   map[string][]string
	path      string
	scheduler *replyScheduler
}

// connectionRegistry tracks active WebSocket consumer connections per channel,
// enabling broadcast push (D9), discovery (RS.AMG.8-9) and lifecycle control
// (RS.AMG.14-17).
type connectionRegistry struct {
	mu     sync.RWMutex
	byID   map[string]*wsConnection
	byChan map[string]map[string]*wsConnection
	autoID int
}

func newConnectionRegistry() *connectionRegistry {
	return &connectionRegistry{
		byID:   make(map[string]*wsConnection),
		byChan: make(map[string]map[string]*wsConnection),
	}
}

// register adds a connection and returns a fresh connection id.
func (r *connectionRegistry) register(channel, id string, wr *wsWriter, query, headers map[string][]string) string {
	return r.registerFull(channel, id, wr, query, headers, "", nil)
}

// registerFull adds a connection with the upgrade path and reply scheduler.
func (r *connectionRegistry) registerFull(channel, id string, wr *wsWriter, query, headers map[string][]string, path string, scheduler *replyScheduler) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if id == "" {
		r.autoID++
		id = "conn-" + strconv.Itoa(r.autoID)
	}
	c := &wsConnection{id: id, channel: channel, writer: wr, query: query, headers: headers, path: path, scheduler: scheduler}
	r.byID[id] = c
	if r.byChan[channel] == nil {
		r.byChan[channel] = make(map[string]*wsConnection)
	}
	r.byChan[channel][id] = c
	return id
}

// unregister removes a connection by id.
func (r *connectionRegistry) unregister(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ws, ok := r.byID[id]
	if !ok {
		return
	}
	delete(r.byChan[ws.channel], id)
	if len(r.byChan[ws.channel]) == 0 {
		delete(r.byChan, ws.channel)
	}
	delete(r.byID, id)
}

// connections returns all connections for a channel.
func (r *connectionRegistry) connections(channel string) []*wsConnection {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*wsConnection, 0, len(r.byChan[channel]))
	for _, ws := range r.byChan[channel] {
		out = append(out, ws)
	}
	return out
}

// allConnections returns every registered connection across all channels.
func (r *connectionRegistry) allConnections() []*wsConnection {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*wsConnection, 0, len(r.byID))
	for _, ws := range r.byID {
		out = append(out, ws)
	}
	return out
}

// connection returns a single connection by id.
func (r *connectionRegistry) connection(id string) (*wsConnection, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	ws, ok := r.byID[id]
	return ws, ok
}

// Has reports whether a connection with the given id is registered.
func (r *connectionRegistry) Has(id string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.byID[id]
	return ok
}

// lowerHeaderKeys lowercases header keys so {$connection.header.<key>} lookups
// are case-insensitive.
func lowerHeaderKeys(h http.Header) map[string][]string {
	out := make(map[string][]string, len(h))
	for k, v := range h {
		out[strings.ToLower(k)] = v
	}
	return out
}

// broadcast sends a payload to every connected consumer of a channel address.
func (a *wsProtocolAdapter) broadcast(address string, payload []byte) {
	if a == nil || a.registry == nil {
		return
	}
	for _, ws := range a.registry.connections(address) {
		ws.writer.write(payload)
	}
}

// builtInHooks carries the optional built-in trigger and lifecycle callbacks
// the Server wires in so the adapter never reaches into Server (D5, RS.EVT.24-25).
type builtInHooks struct {
	// Connect fires the connect built-in schema-local for a just-connected
	// consumer with its connection context as the recipient.
	Connect func(channel string, connID string, info ConsumerInfo)
	// Receive fires the receive built-in schema-local with the inbound message
	// exposed in the event context.
	Receive func(channel string, in InboundMessage)
	// OnConnect/OnDisconnect notify consumer lifecycle observers.
	OnConnect    func(channel string, connID string, info ConsumerInfo)
	OnDisconnect func(channel string, connID string, info ConsumerInfo, closeInfo ConsumerClose)
	// OnAccept/OnResponse publish request.accepted and response.sent at the
	// transport acceptance and actual write-completion boundaries.
	OnAccept   func(exchangeRequest) *exchangeContext
	OnResponse func(*exchangeContext, responseObservation)
}

// wsProtocolAdapter serves AsyncAPI ws channels as raw WebSockets (RS.ASP.2,
// RS.ASP.6-7, RS.ASP.9). When the document declares root x-signalr the session
// is handed to the SignalR overlay instead (design D7).
type wsProtocolAdapter struct {
	registry *connectionRegistry
	hooks    builtInHooks
	// keepalive holds the global raw ws keepalive defaults, overlaid with
	// per-channel overrides from the route mapping.
	keepalive *asyncapi.WSKeepalive
}

func newWSProtocolAdapter(keepalive *asyncapi.WSKeepalive) *wsProtocolAdapter {
	return &wsProtocolAdapter{registry: newConnectionRegistry(), keepalive: keepalive}
}

// shutdown cancels all pending delayed reply writes on every live connection.
func (a *wsProtocolAdapter) shutdown() {
	if a == nil || a.registry == nil {
		return
	}
	for _, ws := range a.registry.allConnections() {
		ws.scheduler.close()
	}
}

// Protocol implements ProtocolAdapter.
func (a *wsProtocolAdapter) Protocol() string { return asyncapi.ProtocolWS }

// Handler builds the WebSocket upgrade handler for an AsyncAPI ws channel. It
// is a lifecycle state machine (upgrade, registry, connect hooks, send/receive
// handling, reply dispatch, read loop) whose branches are interleaved by
// protocol.
//
//nolint:gocognit,gocyclo // intentional WebSocket lifecycle state machine
func (a *wsProtocolAdapter) Handler(mapping *RouteMapping, handler MessageHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		conn, err := wsUpgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		wr := newWSWriter(conn)
		defer wr.close()
		channel := mapping.Path
		settings := resolveWSKeepalive(a.keepalive, mapping.WSKeepalive)
		effective := settings.deadline()
		armWSKeepalive(conn, wr, effective, settings.writeExtendsRead)
		scheduler := newReplyScheduler(maxPendingReplyWrites, func() {
			wr.writeClose(websocket.CloseTryAgainLater, "reply queue full")
			wr.close()
		})
		defer scheduler.close()
		connQuery := r.URL.Query()
		connHeaders := lowerHeaderKeys(r.Header)
		connPath := r.URL.Path
		id := a.registry.registerFull(channel, "", wr, connQuery, connHeaders, connPath, scheduler)
		defer a.registry.unregister(id)

		slog.Debug("WebSocket consumer connected", "connectionId", id, "channel", channel)

		info := ConsumerInfo{
			ConnectionID: id,
			Channel:      channel,
			Query:        connQuery,
			Headers:      connHeaders,
			Path:         connPath,
			Protocol:     asyncapi.ProtocolWS,
		}
		if a.hooks.OnConnect != nil {
			a.hooks.OnConnect(channel, id, info)
		}
		if a.hooks.Connect != nil {
			a.hooks.Connect(channel, id, info)
		}

		pathParams := addressParams(r)
		resolvedPath := resolvePathPattern(mapping.Path, pathParams)
		// Receive-operation emission on connect (RS.ASP.7).
		if mapping.Action == "receive" {
			res, herr := handler.HandleMessage(r.Context(), InboundMessage{
				ConnectionID:      id,
				PathParams:        pathParams,
				Protocol:          asyncapi.ProtocolWS,
				ResolvedPath:      resolvedPath,
				Intent:            RenderIntentReceiveSnapshot,
				ConnectionChannel: channel,
				ConnectionQuery:   connQuery,
				ConnectionHeaders: connHeaders,
				ConnectionPath:    connPath,
			})
			if herr == nil && res.Produced {
				if res.Drop != extensions.DropNone {
					if !scheduler.submitAction(res.DelayMs, func() { applyWSDrop(wr, scheduler, res.Drop) }) {
						return
					}
				} else if res.DelayMs > 0 {
					if !scheduler.submit(res.DelayMs, func() { wr.write(res.Payload) }) {
						return
					}
				} else {
					wr.write(res.Payload)
				}
			}
		}

		// Optional server-initiated ping keeps responsive peers alive (WSK.6-7).
		stopPings := make(chan struct{})
		defer close(stopPings)
		go serveRawPings(conn, settings.pingInterval, stopPings)

		// Read loop: send-operation acceptance + reply (RS.ASP.6, RS.ASP.9).
		// The read deadline (armed above) bails out of a silently-dead peer so
		// the read-loop goroutine and the connection registration are not
		// leaked. Every inbound frame, including control frames consumed by
		// gorilla, refreshes it.
		var readErr error
		for {
			_, payload, rerr := conn.ReadMessage()
			if rerr != nil {
				readErr = rerr
				break
			}
			if effective > 0 {
				_ = conn.SetReadDeadline(time.Now().Add(effective))
			}
			in := InboundMessage{
				Payload:           payload,
				ConnectionID:      id,
				PathParams:        pathParams,
				Protocol:          asyncapi.ProtocolWS,
				ResolvedPath:      resolvedPath,
				ConnectionChannel: channel,
				ConnectionQuery:   connQuery,
				ConnectionHeaders: connHeaders,
				ConnectionPath:    connPath,
			}
			ex := a.acceptFrame(mapping, r, id, channel, resolvedPath, payload)
			in.Exchange = ex
			if a.hooks.Receive != nil {
				a.hooks.Receive(channel, in)
			}
			res, herr := handler.HandleMessage(r.Context(), in)
			if herr != nil {
				errVal := herr
				body := errorFrameBody(errVal)
				if !scheduler.submit(0, func() {
					if wr.writeError(errVal) {
						a.emitResponse(ex, responseObservation{Body: body})
					}
				}) {
					break
				}
				continue
			}
			if !res.Produced {
				// A send with no reply messages back an ack frame (RS.ASP.9).
				if !scheduler.submit(0, func() {
					if wr.write([]byte("{}")) {
						a.emitResponse(ex, responseObservation{Body: []byte("{}")})
					}
				}) {
					break
				}
				continue
			}
			if res.Drop != extensions.DropNone {
				if !scheduler.submitAction(res.DelayMs, func() { applyWSDrop(wr, scheduler, res.Drop) }) {
					break
				}
				continue
			}
			replyPayload := res.Payload
			delayMs := res.DelayMs
			if !scheduler.submit(delayMs, func() {
				if wr.write(replyPayload) {
					a.emitResponse(ex, responseObservation{Body: replyPayload, DelayMs: delayMs})
				}
			}) {
				break
			}
		}

		if a.hooks.OnDisconnect != nil {
			a.hooks.OnDisconnect(channel, id, info, closeInfoFromReadError(readErr, wr))
		}
	}
}

// acceptFrame publishes request.accepted for an inbound ws frame before the
// message handler runs.
func (a *wsProtocolAdapter) acceptFrame(mapping *RouteMapping, r *http.Request, id, channel, resolvedPath string, payload []byte) *exchangeContext {
	if a.hooks.OnAccept == nil {
		return nil
	}
	headers := http.Header{}
	for k, values := range lowerHeaderKeys(r.Header) {
		for _, v := range values {
			headers.Add(k, v)
		}
	}
	return a.hooks.OnAccept(exchangeRequest{
		Protocol:     asyncapi.ProtocolWS,
		Method:       mapping.Method,
		Path:         mapping.Path,
		ResolvedPath: resolvedPath,
		Query:        r.URL.Query().Encode(),
		Headers:      headers,
		RawBody:      payload,
		ParsedBody:   jsonPayload(payload),
		ConnectionID: id,
		Channel:      channel,
	})
}

// emitResponse publishes response.sent at the actual write completion.
func (a *wsProtocolAdapter) emitResponse(ex *exchangeContext, obs responseObservation) {
	if ex != nil && a.hooks.OnResponse != nil {
		a.hooks.OnResponse(ex, obs)
	}
}

// errorFrameBody returns the JSON body writeError writes for an error.
func errorFrameBody(err error) []byte {
	body, _ := json.Marshal(map[string]string{"error": err.Error()})
	return body
}
