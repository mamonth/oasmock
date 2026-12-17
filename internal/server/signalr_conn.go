package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mamonth/oasmock/internal/asyncapi"
	"github.com/mamonth/oasmock/internal/extensions"
	"github.com/mamonth/oasmock/internal/loader"
)

// asyncReplyRenderer is the optional reply surface implemented by exampleEngine.
// It is kept separate from MessageRenderer so lightweight test doubles that only
// implement emission still work with the hub.
type asyncReplyRenderer interface {
	RenderAsyncReply(mapping *RouteMapping, in InboundMessage) (ReplyResult, error)
}

// runConnection drives the SignalR message loop for one connection. A read
// deadline bounds the lifetime of silently-dead peers (pings are answered, but
// a peer that stops sending entirely is reaped).
func (h *signalRHub) runConnection(sc *signalRConnection) error {
	handshaken := false
	_ = sc.conn.SetReadDeadline(time.Now().Add(wsReadIdleBounds))
	for {
		messageType, payload, err := sc.conn.ReadMessage()
		if err != nil {
			return err
		}
		_ = sc.conn.SetReadDeadline(time.Now().Add(wsReadIdleBounds))
		if messageType == websocket.PingMessage {
			sc.writer.writeMessage(websocket.PongMessage, payload)
			continue
		}
		// Handshake: the first frame must be the protocol handshake (RS.SHR.14-15).
		if !handshaken {
			if messageType != websocket.TextMessage {
				h.writeHandshakeError(sc, "binary frames are not supported")
				return nil
			}
			proto, version, hserr := parseSignalRHandshake(payload)
			if hserr != nil {
				h.writeHandshakeError(sc, hserr.Error())
				return nil
			}
			_, _ = proto, version
			sc.writer.write([]byte("{}" + string(recordSeparator)))
			handshaken = true
			continue
		}
		if messageType != websocket.TextMessage {
			continue
		}
		for _, chunk := range splitSignalRFrames(payload) {
			env, err := parseSignalREnvelope(chunk)
			if err != nil {
				continue
			}
			h.dispatch(sc, env)
		}
	}
}

// writeHandshakeError sends a handshake response then closes (RS.SHR.15). The
// frame is JSON-encoded so the message is escaped and cannot corrupt the frame.
func (h *signalRHub) writeHandshakeError(sc *signalRConnection, msg string) {
	sc.writer.write(encodeSignalRMessage(signalREnvelope{Error: msg}))
	sc.writer.close()
}

// dispatch routes a single parsed envelope.
func (h *signalRHub) dispatch(sc *signalRConnection, env signalREnvelope) {
	switch env.Type {
	case signalRTypePing:
		sc.writer.write(encodeSignalRMessage(signalREnvelope{Type: signalRTypePing}))
	case signalRTypeStreamInvocation:
		h.handleStreamInvocation(sc, env)
	case signalRTypeInvocation:
		// An inbound client invocation carries a payload; fire the receive
		// built-in (RS.EVT.25) before answering. A single argument is exposed
		// directly as the event payload (the common case for message mocks).
		if h.hooks.Receive != nil {
			ch := hubChannelAddress(h)
			if ch != "" {
				h.hooks.Receive(ch, h.inboundFor(sc, env, ch))
			}
		}
		h.handleInvocation(sc, env)
	case signalRTypeCancelInvocation:
		h.handleCancelInvocation(sc, env)
	}
}

// hubDefaultChannel returns the channel address a SignalR hub uses for
// connection-level built-ins (connect/receive) and recipient metadata. A hub
// may serve several channels, so selection is deterministic (the
// lexicographically smallest prefixed address) rather than relying on map
// iteration order. It is empty when the hub has no addressable channel.
func hubDefaultChannel(h *signalRHub) string {
	best := ""
	for _, ch := range h.channels {
		if ch.Address == "" {
			continue
		}
		addr := asyncAddressWithPrefix(h.prefix, ch.Address)
		if best == "" || addr < best {
			best = addr
		}
	}
	return best
}

// hubChannelAddress returns the default channel address of a hub (used by the
// receive built-in dispatch).
func hubChannelAddress(h *signalRHub) string {
	return hubDefaultChannel(h)
}

// inboundFor builds the inbound message context for a SignalR invocation:
// arguments become the message payload and upgrade metadata is exposed through
// the connection source (design D2/D7).
func (h *signalRHub) inboundFor(sc *signalRConnection, env signalREnvelope, address string) InboundMessage {
	return InboundMessage{
		Payload:           signalRExchangePayload(env.Arguments),
		PathParams:        sc.pathParams,
		ConnectionID:      sc.id,
		Protocol:          asyncapi.ProtocolSignalR,
		ResolvedPath:      sc.path,
		ConnectionChannel: address,
		ConnectionQuery:   sc.query,
		ConnectionHeaders: sc.headers,
		ConnectionPath:    sc.path,
	}
}

// replyMapping builds the route mapping used to select a dynamic reply for a
// hub channel address. ChiPattern is the full channel address so the key matches
// management hub registrations; Pattern carries the static-example operation
// identity for x-mock-once scoping (design D4/D7).
func (h *signalRHub) replyMapping(address, staticIdentity string, messages []*loader.MessageSpec) *RouteMapping {
	return &RouteMapping{
		Protocol:   asyncapi.ProtocolSignalR,
		Method:     http.MethodGet,
		Prefix:     h.prefix,
		Path:       address,
		Pattern:    staticIdentity,
		ChiPattern: address,
		Messages:   messages,
	}
}

// renderReply renders the dynamic or static reply for an inbound SignalR
// request/snapshot.
func (h *signalRHub) renderReply(mapping *RouteMapping, in InboundMessage) (ReplyResult, error) {
	if rr, ok := h.renderer.(asyncReplyRenderer); ok {
		return rr.RenderAsyncReply(mapping, in)
	}
	count, body, err := h.renderer.RenderMessageSpecs(mapping.Messages, h.prefix, "signalr:"+mapping.Pattern, in)
	if err != nil {
		return ReplyResult{}, err
	}
	if count == 0 {
		return ReplyResult{}, nil
	}
	return ReplyResult{Produced: true, Payload: body}, nil
}

// submitWrite queues an adapter-generated reply write on the connection's
// ordered scheduler. When the scheduler is absent (unit tests constructing a
// bare connection), it writes immediately.
func submitWrite(sc *signalRConnection, delayMs int, write func()) bool {
	if sc.scheduler == nil {
		write()
		return true
	}
	return sc.scheduler.submit(delayMs, write)
}

// handleStreamInvocation answers a StreamInvocation by channel ID with the
// channel's snapshot message and holds the stream open (RS.SHR.3-5, RS.SHR.17).
// The initial snapshot is a reply path: a matching dynamic reply overrides the
// static snapshot, while subsequent pushes remain emission (RS.SHR.30-33).
func (h *signalRHub) handleStreamInvocation(sc *signalRConnection, env signalREnvelope) {
	channelID := env.Target
	ch := h.channels[channelID]
	if ch == nil {
		h.writeCompletion(sc, env.InvocationID, fmt.Sprintf("unknown channel target %q", channelID))
		return
	}

	address := asyncAddressWithPrefix(h.prefix, ch.Address)
	mapping := h.replyMapping(address, "channel:"+channelID, loader.MessageSpecsFromAsync(ch.Messages))
	in := h.inboundFor(sc, env, address)
	ex := h.acceptInvocation(sc, env, address, mapping)
	in.Exchange = ex
	res, err := h.renderReply(mapping, in)
	if err != nil {
		h.writeCompletionWithExchange(sc, env.InvocationID, fmt.Sprintf("failed to render channel: %v", err), ex)
		return
	}
	if !res.Produced {
		h.writeCompletionWithExchange(sc, env.InvocationID, "channel has no message examples", ex)
		return
	}
	// Record history immediately, before any reply delay or transport write
	// (design D8).
	h.recordInbound(sc, address, signalRExchangePayload(env.Arguments), res, ex)
	if res.Drop != extensions.DropNone {
		submitSignalRDrop(sc, res.DelayMs, res.Drop)
		return
	}

	stream := &signalRStream{
		invocationID: env.InvocationID,
		channelID:    channelID,
		connID:       sc.id,
	}
	stream.pending.Store(true)
	encoded := encodeSignalRMessage(signalREnvelope{
		Type:         signalRTypeStreamItem,
		InvocationID: env.InvocationID,
		Item:         json.RawMessage(res.Payload),
	})
	payload := append([]byte(nil), res.Payload...)
	delayMs := res.DelayMs
	// Register the pending stream and queue the snapshot atomically with
	// respect to push discovery: a concurrent push either cannot see the
	// stream yet or sees it after the snapshot is already queued on the FIFO
	// scheduler behind it (RS.SHR.33). The snapshot write skips a stream that
	// was canceled during the delay and never resurrects it.
	h.conns.mu.Lock()
	if sc.streams == nil {
		sc.streams = make(map[string]*signalRStream)
	}
	sc.streams[env.InvocationID] = stream
	ok := submitWrite(sc, delayMs, func() {
		wrote := sc.writer.writeFrameAfter(func() bool {
			if stream.canceled.Load() {
				return false
			}
			stream.pending.Store(false)
			return true
		}, websocket.TextMessage, encoded)
		if wrote {
			h.emitResponse(ex, responseObservation{Body: payload, DelayMs: delayMs})
		}
	})
	if !ok {
		delete(sc.streams, env.InvocationID)
		h.conns.mu.Unlock()
		return
	}
	h.conns.mu.Unlock()
}

// handleInvocation answers a one-shot Invocation by operation ID with a
// Completion carrying the rendered message example (RS.SHR.6-7). A matching
// dynamic reply may replace Completion.result (RS.SHR.29).
func (h *signalRHub) handleInvocation(sc *signalRConnection, env signalREnvelope) {
	opID := env.Target
	op := h.ops[opID]
	if op == nil {
		h.writeCompletion(sc, env.InvocationID, fmt.Sprintf("unknown operation target %q", opID))
		return
	}
	address := ""
	if op.Channel != nil {
		address = asyncAddressWithPrefix(h.prefix, op.Channel.Address)
	}
	mapping := h.replyMapping(address, "operation:"+opID, loader.MessageSpecsFromAsync(op.Messages))
	in := h.inboundFor(sc, env, address)
	ex := h.acceptInvocation(sc, env, address, mapping)
	in.Exchange = ex
	res, err := h.renderReply(mapping, in)
	if err != nil {
		h.writeCompletionWithExchange(sc, env.InvocationID, fmt.Sprintf("failed to render operation: %v", err), ex)
		return
	}
	if !res.Produced {
		h.writeCompletionWithExchange(sc, env.InvocationID, "operation has no message examples", ex)
		return
	}
	h.recordInbound(sc, address, signalRExchangePayload(env.Arguments), res, ex)
	if res.Drop != extensions.DropNone {
		submitSignalRDrop(sc, res.DelayMs, res.Drop)
		return
	}
	encoded := encodeSignalRMessage(signalREnvelope{
		Type:         signalRTypeCompletion,
		InvocationID: env.InvocationID,
		Result:       json.RawMessage(res.Payload),
	})
	payload := append([]byte(nil), res.Payload...)
	delayMs := res.DelayMs
	submitWrite(sc, delayMs, func() {
		if sc.writer.write(encoded) {
			h.emitResponse(ex, responseObservation{Body: payload, DelayMs: delayMs})
		}
	})
}

// submitSignalRDrop queues the connection drop action on the ordered reply
// scheduler. When no scheduler is present (bare test connections), it runs
// immediately.
func submitSignalRDrop(sc *signalRConnection, delayMs int, mode extensions.DropMode) {
	action := func() { applyWSDrop(sc.writer, sc.scheduler, mode) }
	if sc.scheduler == nil {
		action()
		return
	}
	sc.scheduler.submitAction(delayMs, action)
}

// handleCancelInvocation closes an open stream (RS.SHR.17).
func (h *signalRHub) handleCancelInvocation(sc *signalRConnection, env signalREnvelope) {
	h.conns.mu.Lock()
	if st, ok := sc.streams[env.InvocationID]; ok {
		st.canceled.Store(true)
		h.conns.unregisterStream(st)
	}
	h.conns.mu.Unlock()
	h.writeCompletion(sc, env.InvocationID, "")
}

// writeCompletion sends a completion envelope in reply order.
func (h *signalRHub) writeCompletion(sc *signalRConnection, invocationID, errMsg string) {
	h.writeCompletionWithExchange(sc, invocationID, errMsg, nil)
}

// writeCompletionWithExchange sends a completion envelope and emits
// response.sent after the actual write when an accepted exchange exists.
func (h *signalRHub) writeCompletionWithExchange(sc *signalRConnection, invocationID, errMsg string, ex *exchangeContext) {
	env := signalREnvelope{Type: signalRTypeCompletion, InvocationID: invocationID}
	if errMsg != "" {
		env.Error = errMsg
	}
	encoded := encodeSignalRMessage(env)
	var body []byte
	if errMsg != "" {
		body = []byte(errMsg)
	}
	submitWrite(sc, 0, func() {
		if sc.writer.write(encoded) {
			h.emitResponse(ex, responseObservation{Body: body})
		}
	})
}

// acceptInvocation publishes request.accepted for a configured SignalR
// invocation before rendering or reply delay.
func (h *signalRHub) acceptInvocation(sc *signalRConnection, env signalREnvelope, address string, mapping *RouteMapping) *exchangeContext {
	if h.hooks.OnAccept == nil {
		return nil
	}
	payload := signalRExchangePayload(env.Arguments)
	return h.hooks.OnAccept(exchangeRequest{
		Protocol:     asyncapi.ProtocolSignalR,
		Method:       mapping.Method,
		Path:         address,
		ResolvedPath: sc.path,
		Query:        url.Values(sc.query).Encode(),
		Headers:      headersFromSliceMap(sc.headers),
		RawBody:      payload,
		ParsedBody:   jsonPayload(payload),
		ConnectionID: sc.id,
		Channel:      address,
	})
}

// emitResponse publishes response.sent at the actual write completion.
func (h *signalRHub) emitResponse(ex *exchangeContext, obs responseObservation) {
	if ex != nil && h.hooks.OnResponse != nil {
		h.hooks.OnResponse(ex, obs)
	}
}
