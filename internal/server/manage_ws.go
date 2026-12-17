package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// defaultSubscriberQueue bounds the per-subscriber envelope queue. A slow
// subscriber that cannot drain its queue is closed with code 1013 rather than
// blocking publishers (RS.AMG.47).
const defaultSubscriberQueue = 64

// manageEnvelope is a single frame pushed to _mock/stream subscribers
// (RS.AMG.24-27). Type is one of event|push|consumer|schedule|request|response|
// example, plus the control frame subscribed. Domain envelopes carry the global
// seq; subscribed omits it (RS.AMG.35, RS.AMG.53).
type manageEnvelope struct {
	Type string `json:"type"`
	TS   int64  `json:"ts"`
	Seq  uint64 `json:"seq,omitempty"`
	// per-type payloads (omitempty; present only for the matching type)
	Event    *manageEventEnvelope    `json:"event,omitempty"`
	Push     *managePushEnvelope     `json:"push,omitempty"`
	Consumer *manageConsumerEnvelope `json:"consumer,omitempty"`
	Schedule *manageScheduleEnvelope `json:"schedule,omitempty"`
	Request  *manageRequestEnvelope  `json:"request,omitempty"`
	Response *manageResponseEnvelope `json:"response,omitempty"`
	Example  *manageExampleEnvelope  `json:"example,omitempty"`
	// exchange is the captured request context used by request filters when
	// matching response.sent and request-correlated example.picked. It is never
	// serialized.
	exchange *exchangeContext
}

type manageEventEnvelope struct {
	Name    string         `json:"name"`
	Schema  string         `json:"schema,omitempty"`
	Global  bool           `json:"global,omitempty"`
	Payload map[string]any `json:"payload"`
}

type managePushEnvelope struct {
	Channel      string         `json:"channel"`
	ConnectionID string         `json:"connectionId,omitempty"`
	Payload      map[string]any `json:"payload"`
}

type manageConsumerEnvelope struct {
	Action       string              `json:"action"`
	ConnectionID string              `json:"connectionId"`
	Channel      string              `json:"channel"`
	Protocol     string              `json:"protocol,omitempty"`
	Path         string              `json:"path,omitempty"`
	Query        map[string][]string `json:"query,omitempty"`
	Headers      map[string][]string `json:"headers,omitempty"`
	Streams      []map[string]string `json:"streams,omitempty"`
	CloseCode    int                 `json:"closeCode,omitempty"`
	CloseReason  string              `json:"closeReason,omitempty"`
}

type manageScheduleEnvelope struct {
	Action    string `json:"action"`
	ExampleID string `json:"exampleId"`
	Channel   string `json:"channel"`
	Interval  int    `json:"interval"`
}

// manageRequestEnvelope is the request.accepted payload (RS.AMG.37, RS.AMG.38).
type manageRequestEnvelope struct {
	Action       string            `json:"action"`
	RequestID    string            `json:"requestId"`
	ConnectionID string            `json:"connectionId,omitempty"`
	Protocol     string            `json:"protocol,omitempty"`
	Method       string            `json:"method,omitempty"`
	Path         string            `json:"path,omitempty"`
	ResolvedPath string            `json:"resolvedPath,omitempty"`
	Query        string            `json:"query,omitempty"`
	Headers      map[string]string `json:"headers,omitempty"`
	Body         any               `json:"body,omitempty"`
	RawBody      string            `json:"rawBody,omitempty"`
}

// manageResponseEnvelope is the response.sent payload (RS.AMG.39-41). It only
// carries response-phase data; request fields are correlated via requestId.
type manageResponseEnvelope struct {
	Action     string            `json:"action"`
	RequestID  string            `json:"requestId"`
	StatusCode int               `json:"statusCode,omitempty"`
	Headers    map[string]string `json:"headers,omitempty"`
	Body       any               `json:"body,omitempty"`
	RawBody    string            `json:"rawBody,omitempty"`
	DurationMs int64             `json:"durationMs,omitempty"`
	DelayMs    int               `json:"delayMs,omitempty"`
}

// manageExampleEnvelope is the example.picked payload (RS.AMG.42, RS.AMG.43).
type manageExampleEnvelope struct {
	Action       string `json:"action"`
	ExampleID    string `json:"exampleId"`
	Route        string `json:"route,omitempty"`
	Channel      string `json:"channel,omitempty"`
	Protocol     string `json:"protocol,omitempty"`
	Once         bool   `json:"once"`
	Consumed     bool   `json:"consumed"`
	RequestID    string `json:"requestId,omitempty"`
	ConnectionID string `json:"connectionId,omitempty"`
}

// ConsumerClose carries the close metadata observed for a disconnected
// consumer when known (RS.AMG.45).
type ConsumerClose struct {
	Code   int
	Reason string
}

// manageStreamSub is a single connected _mock/stream subscriber.
type manageStreamSub struct {
	writer    *wsWriter
	filter    streamFilter
	queue     chan []byte
	done      chan struct{}
	closeOnce sync.Once
}

func newManageStreamSub(writer *wsWriter, filter streamFilter, queueCap int) *manageStreamSub {
	if queueCap <= 0 {
		queueCap = defaultSubscriberQueue
	}
	sub := &manageStreamSub{
		writer: writer,
		filter: filter,
		queue:  make(chan []byte, queueCap),
		done:   make(chan struct{}),
	}
	go sub.run()
	return sub
}

// run drains the subscriber's bounded queue and writes frames from its own
// goroutine, keeping publishers non-blocking.
func (sub *manageStreamSub) run() {
	for {
		select {
		case <-sub.done:
			return
		default:
		}
		select {
		case <-sub.done:
			return
		case payload := <-sub.queue:
			select {
			case <-sub.done:
				return
			default:
			}
			sub.writer.write(payload)
		}
	}
}

func (sub *manageStreamSub) enqueue(payload []byte) bool {
	select {
	case sub.queue <- payload:
		return true
	default:
		return false
	}
}

func (sub *manageStreamSub) stop() {
	sub.closeOnce.Do(func() { close(sub.done) })
}

// overflowClose closes an overflowing subscriber with 1013 without blocking
// the publisher. It runs off the publisher's goroutine so a stalled writer can
// never stall request processing.
func (sub *manageStreamSub) overflowClose() {
	sub.stop()
	go func() {
		sub.writer.writeClose(websocket.CloseTryAgainLater, "subscriber queue overflow")
		sub.writer.close()
	}()
}

// manageStream is the management WebSocket event hub (GET /_mock/stream). It
// owns the global sequence counter, timestamp assignment, per-subscriber filter
// evaluation and atomic enqueue under one lock (design decision 4). The
// registry is deliberately separate from the channel connectionRegistry so
// management sockets never appear under /_mock/async/consumers (D7).
type manageStream struct {
	mu       sync.RWMutex
	subs     map[*wsWriter]*manageStreamSub
	seq      uint64
	queueCap int
	verbose  bool
	// readIdle bounds how long a subscriber may stay silent before being
	// reaped from the registry (defaults to wsReadIdleBounds).
	readIdle time.Duration
}

// newManageStream creates the management stream hub.
func newManageStream(verbose bool) *manageStream {
	return &manageStream{
		subs:     make(map[*wsWriter]*manageStreamSub),
		queueCap: defaultSubscriberQueue,
		verbose:  verbose,
		readIdle: wsReadIdleBounds,
	}
}

// add registers a subscriber connection with its filters and atomically
// enqueues the subscribed control frame as its first frame (RS.AMG.35).
func (ms *manageStream) add(w *wsWriter, filter streamFilter) *manageStreamSub {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	sub := newManageStreamSub(w, filter, ms.queueCap)
	ms.subs[w] = sub
	payload, _ := json.Marshal(manageEnvelope{Type: "subscribed", TS: time.Now().UnixMilli()})
	sub.enqueue(payload)
	return sub
}

// remove unregisters a subscriber connection and stops its writer goroutine.
func (ms *manageStream) remove(w *wsWriter) {
	ms.mu.Lock()
	sub := ms.subs[w]
	delete(ms.subs, w)
	ms.mu.Unlock()
	if sub != nil {
		sub.stop()
	}
}

// allocateSeq draws the next value from the global domain sequence counter.
// It is used for history records that do not originate from a published event
// (for example outbound push records, design decision 8).
func (ms *manageStream) allocateSeq() uint64 {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	ms.seq++
	return ms.seq
}

// publish assigns ts and global seq, evaluates subscriber filters and enqueues
// under one critical section so delivery order matches seq order even with
// concurrent publishers (RS.AMG.53, RS.AMG.54). Sequence advances even with no
// subscribers because history records depend on accepted sequences.
func (ms *manageStream) publish(env manageEnvelope) uint64 {
	ms.mu.Lock()
	ms.seq++
	env.Seq = ms.seq
	env.TS = time.Now().UnixMilli()
	payload, err := json.Marshal(env)
	var overflow []*manageStreamSub
	if err == nil {
		for w, sub := range ms.subs {
			if !filterMatches(sub.filter, env) {
				continue
			}
			if sub.enqueue(payload) {
				continue
			}
			sub.stop()
			delete(ms.subs, w)
			overflow = append(overflow, sub)
		}
	}
	seq := env.Seq
	ms.mu.Unlock()
	for _, sub := range overflow {
		sub.overflowClose()
	}
	return seq
}

// broadcast encodes and publishes an envelope to matching subscribers.
func (ms *manageStream) broadcast(env manageEnvelope) {
	if ms == nil {
		return
	}
	ms.publish(env)
}

// filterMatches applies a subscriber's event/channel and plural filters to an
// envelope (RS.AMG.23, RS.AMG.48-52). It is defined in stream_filter.go.
// globMatchAny reports whether a value matches any glob in the list.
func globMatchAny(patterns []string, value string) bool {
	for _, p := range patterns {
		if globMatch(p, value) {
			return true
		}
	}
	return false
}

// globMatch implements single-* glob matching (RS.AMG.23): each literal
// segment between '*'s must appear in value in order. The first segment is
// anchored to the start when the pattern begins with a literal, and the last
// segment is anchored to the end when the pattern ends with a literal.
//
//nolint:gocyclo // segment-anchoring walk over split glob parts
func globMatch(pattern, value string) bool {
	if pattern == "*" {
		return true
	}
	if !strings.Contains(pattern, "*") {
		return pattern == value
	}
	segments := splitGlob(pattern)

	pos := 0
	for i, seg := range segments {
		if i == 0 && !strings.HasPrefix(pattern, "*") {
			if !strings.HasPrefix(value, seg) {
				return false
			}
			pos = len(seg)
			continue
		}
		remaining := value[pos:]
		if i == len(segments)-1 && !strings.HasSuffix(pattern, "*") {
			return len(remaining) >= len(seg) && remaining[len(remaining)-len(seg):] == seg
		}
		idx := strings.Index(remaining, seg)
		if idx < 0 {
			return false
		}
		pos += idx + len(seg)
	}
	return true
}

// splitGlob splits a glob pattern on '*' dropping the empty segments.
func splitGlob(pattern string) []string {
	var parts []string
	for _, seg := range strings.Split(pattern, "*") {
		if seg != "" {
			parts = append(parts, seg)
		}
	}
	return parts
}

func splitComma(s string) []string {
	if s == "" {
		return nil
	}
	var out []string
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == ',' {
			if part := s[start:i]; part != "" {
				out = append(out, part)
			}
			start = i + 1
		}
	}
	return out
}

// pingWriter is the subset of wsWriter the keepalive loop needs, so the loop is
// testable without a live socket.
type pingWriter interface {
	writeMessage(messageType int, data []byte)
}

// manageStreamPingInterval is the management stream keepalive cadence.
const manageStreamPingInterval = 30 * time.Second

// servePings writes WebSocket pings on a management stream connection until the
// stop signal fires. It returns when stop closes, so the goroutine never leaks
// past the connection's lifetime (the handler closes stop in its defer).
func servePings(wr pingWriter, interval time.Duration, stop <-chan struct{}) {
	if interval <= 0 {
		interval = manageStreamPingInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			wr.writeMessage(websocket.PingMessage, nil)
		}
	}
}

// handleManageStream upgrades GET /_mock/stream or rejects a non-upgrade
// request with 405 (RS.AMG.28). Filter parameters are parsed and validated
// before the upgrade so invalid values get HTTP 400 without upgrading
// (RS.AMG.50). After registration the first frame is subscribed (RS.AMG.35);
// there is no replay (RS.AMG.36).
//
//nolint:gocyclo // upgrade validation, registration and keepalive read loop branches
func (s *Server) handleManageStream(w http.ResponseWriter, r *http.Request) {
	if s.manageStream == nil {
		writeJSONError(w, http.StatusInternalServerError, "management stream not initialized")
		return
	}
	// Non-WebSocket requests must be rejected (RS.AMG.28).
	if !strings.EqualFold(r.Header.Get("Connection"), "Upgrade") ||
		!strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		writeJSONError(w, http.StatusMethodNotAllowed, "management stream requires a WebSocket upgrade")
		return
	}
	filter, err := parseStreamFilters(r)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	conn, err := wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	wr := newWSWriter(conn)
	s.manageStream.add(wr, filter)
	defer s.manageStream.remove(wr)

	// Ping/pong keepalive; V1 has no client→server commands. The pinger is
	// bound to this connection's lifetime so it cannot outlive the socket.
	stopPings := make(chan struct{})
	defer close(stopPings)
	go servePings(wr, manageStreamPingInterval, stopPings)
	// Bound the read loop so a silently-dead subscriber (half-open socket that
	// stops sending peers) is reaped along with its registry entry instead of
	// leaking the handler goroutine.
	idle := s.manageStream.readIdle
	if idle <= 0 {
		idle = wsReadIdleBounds
	}
	_ = conn.SetReadDeadline(time.Now().Add(idle))
	for {
		messageType, payload, rerr := conn.ReadMessage()
		if rerr != nil {
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(idle))
		if messageType == websocket.PingMessage {
			wr.writeMessage(websocket.PongMessage, payload)
			continue
		}
		if messageType == websocket.PongMessage {
			continue
		}
		// Notifications-only: client frames are ignored.
	}
}

// notifyConsumer pushes a consumer lifecycle envelope (RS.AMG.26, RS.AMG.44,
// RS.AMG.45). The full captured ConsumerInfo plus close details are included.
func (ms *manageStream) notifyConsumer(action, channel string, info ConsumerInfo, closeInfo ConsumerClose) {
	if ms == nil {
		return
	}
	ms.broadcast(manageEnvelope{
		Type: "consumer",
		Consumer: &manageConsumerEnvelope{
			Action:       action,
			ConnectionID: info.ConnectionID,
			Channel:      channel,
			Protocol:     info.Protocol,
			Path:         info.Path,
			Query:        info.Query,
			Headers:      info.Headers,
			Streams:      info.Streams,
			CloseCode:    closeInfo.Code,
			CloseReason:  closeInfo.Reason,
		},
	})
}
