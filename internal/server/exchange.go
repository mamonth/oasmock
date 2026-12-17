package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mamonth/oasmock/internal/asyncapi"
)

// exchangeRequest carries the request-phase data needed to allocate an
// exchange context, publish request.accepted and evaluate request filters.
type exchangeRequest struct {
	Protocol     string
	Method       string
	Path         string
	ResolvedPath string
	Query        string
	Headers      http.Header
	RawBody      []byte
	ParsedBody   any
	ConnectionID string
	Channel      string
}

// exchangeContext is the server-captured lifecycle context of one inbound mock
// exchange (design decision 3): it owns the requestId, the accepted sequence
// allocated when request.accepted is emitted, and the request-phase record used
// to match filters on later response.sent / example.picked envelopes.
type exchangeContext struct {
	RequestID    string
	AcceptedSeq  uint64
	AcceptedAt   time.Time
	Protocol     string
	Channel      string
	ConnectionID string
	record       RequestRecord
}

// responseObservation is the response-phase data observed at the actual
// transport write completion boundary.
type responseObservation struct {
	StatusCode int
	Headers    map[string]string
	Body       []byte
	DelayMs    int
	Duration   time.Duration
}

// examplePick is the payload an example-selection hook emits (RS.AMG.42,
// RS.AMG.43).
type examplePick struct {
	ExampleID    string
	Route        string
	Channel      string
	Protocol     string
	Once         bool
	Consumed     bool
	RequestID    string
	ConnectionID string
	Exchange     *exchangeContext
}

// newExchangeRequest builds an exchangeRequest for an HTTP request served by a
// mock mapping (route pattern kept in Path, concrete path in ResolvedPath).
func newExchangeRequest(r *http.Request, mapping *RouteMapping, body []byte) exchangeRequest {
	path := r.URL.Path
	if mapping != nil {
		if mapping.Pattern != "" {
			path = mapping.Pattern
		} else if mapping.Path != "" {
			path = mapping.Path
		}
	}
	return exchangeRequest{
		Protocol:     asyncapi.ProtocolHTTP,
		Method:       r.Method,
		Path:         path,
		ResolvedPath: r.URL.Path,
		Query:        r.URL.RawQuery,
		Headers:      r.Header.Clone(),
		RawBody:      body,
	}
}

// acceptExchange allocates a unique requestId and the global accepted sequence,
// publishes request.accepted before handling begins, and returns the exchange
// context propagated to later phases (RS.AMG.37, RS.AMG.38).
func (s *Server) acceptExchange(req exchangeRequest) *exchangeContext {
	id := strconv.FormatUint(s.nextRequestID.Add(1), 10)
	headers := req.Headers
	if headers == nil {
		headers = http.Header{}
	}
	parsed := req.ParsedBody
	if parsed == nil {
		parsed = parseExchangeBody(headers.Get("Content-Type"), req.RawBody)
	}
	rec := RequestRecord{
		ID:           id,
		Timestamp:    time.Now(),
		Method:       req.Method,
		Path:         req.Path,
		Protocol:     req.Protocol,
		Direction:    "in",
		ResolvedPath: req.ResolvedPath,
		Query:        req.Query,
		Headers:      headers,
		Body:         req.RawBody,
		ParsedBody:   parsed,
	}
	ex := &exchangeContext{
		RequestID:    id,
		AcceptedAt:   rec.Timestamp,
		Protocol:     req.Protocol,
		Channel:      req.Channel,
		ConnectionID: req.ConnectionID,
		record:       rec,
	}
	env := manageEnvelope{
		Type: "request",
		Request: &manageRequestEnvelope{
			Action:       "accepted",
			RequestID:    id,
			ConnectionID: req.ConnectionID,
			Protocol:     req.Protocol,
			Method:       req.Method,
			Path:         req.Path,
			ResolvedPath: req.ResolvedPath,
			Query:        req.Query,
			Headers:      flatHeaders(headers),
			Body:         parsed,
			RawBody:      string(req.RawBody),
		},
		exchange: ex,
	}
	if s.manageStream != nil {
		ex.AcceptedSeq = s.manageStream.publish(env)
	}
	rec.Seq = ex.AcceptedSeq
	ex.record = rec
	return ex
}

// emitResponseSent publishes response.sent for an accepted exchange after the
// transport has written its response (RS.AMG.39-41). It only carries
// response-phase data; correlation uses the shared requestId.
func (s *Server) emitResponseSent(ex *exchangeContext, obs responseObservation) {
	if ex == nil || s.manageStream == nil {
		return
	}
	duration := obs.Duration
	if duration <= 0 {
		duration = time.Since(ex.AcceptedAt)
	}
	contentType := obs.Headers["Content-Type"]
	if contentType == "" {
		contentType = obs.Headers["content-type"]
	}
	env := manageEnvelope{
		Type: "response",
		Response: &manageResponseEnvelope{
			Action:     "sent",
			RequestID:  ex.RequestID,
			StatusCode: obs.StatusCode,
			Headers:    obs.Headers,
			Body:       parseExchangeBody(contentType, obs.Body),
			RawBody:    string(obs.Body),
			DurationMs: duration.Milliseconds(),
			DelayMs:    obs.DelayMs,
		},
		exchange: ex,
	}
	s.manageStream.publish(env)
}

// publishExamplePicked emits example.picked through the stream hub with the
// exchange context so request filters gate request-correlated selections
// (RS.AMG.42, RS.AMG.51).
func (s *Server) publishExamplePicked(pick examplePick) {
	if s.manageStream == nil {
		return
	}
	if pick.Exchange != nil {
		if pick.RequestID == "" {
			pick.RequestID = pick.Exchange.RequestID
		}
		if pick.ConnectionID == "" {
			pick.ConnectionID = pick.Exchange.ConnectionID
		}
	}
	s.manageStream.publish(manageEnvelope{
		Type: "example",
		Example: &manageExampleEnvelope{
			Action:       "picked",
			ExampleID:    pick.ExampleID,
			Route:        pick.Route,
			Channel:      pick.Channel,
			Protocol:     pick.Protocol,
			Once:         pick.Once,
			Consumed:     pick.Consumed,
			RequestID:    pick.RequestID,
			ConnectionID: pick.ConnectionID,
		},
		exchange: pick.Exchange,
	})
}

// parseExchangeBody parses raw request/response body bytes for the event
// payloads. JSON is decoded into typed values, form bodies into values, and
// anything else falls back to a raw string.
func parseExchangeBody(contentType string, raw []byte) any {
	if len(raw) == 0 {
		return nil
	}
	if strings.Contains(strings.ToLower(contentType), "application/x-www-form-urlencoded") {
		if values := parseFormValues(raw); values != nil {
			return values
		}
	}
	var parsed any
	if err := json.Unmarshal(raw, &parsed); err == nil {
		return parsed
	}
	return string(raw)
}

// exchangeContextFromRequest returns the exchange context attached to a request
// context, if any.
func exchangeContextFromHTTP(r *http.Request) *exchangeContext {
	if r == nil {
		return nil
	}
	return exchangeContextFromContext(r.Context())
}

// exchangeContextKey carries the exchange context in a standard Context.
type exchangeContextKey struct{}

func withExchangeContext(ctx context.Context, ex *exchangeContext) context.Context {
	return context.WithValue(ctx, exchangeContextKey{}, ex)
}

func exchangeContextFromContext(ctx context.Context) *exchangeContext {
	if ctx == nil {
		return nil
	}
	ex, _ := ctx.Value(exchangeContextKey{}).(*exchangeContext)
	return ex
}

// closeInfoFromReadError resolves the close code/reason reported on consumer
// disconnect: a server-initiated close recorded on the writer wins, otherwise a
// client close frame error supplies the details when present (RS.AMG.45).
func closeInfoFromReadError(err error, w *wsWriter) ConsumerClose {
	if code, reason := w.closeInfo(); code != 0 || reason != "" {
		return ConsumerClose{Code: code, Reason: reason}
	}
	var closeErr *websocket.CloseError
	if errors.As(err, &closeErr) {
		return ConsumerClose{Code: closeErr.Code, Reason: closeErr.Text}
	}
	return ConsumerClose{}
}

// headersFromSliceMap converts lower-cased/string-slice header metadata into an
// http.Header for exchange request records.
func headersFromSliceMap(in map[string][]string) http.Header {
	out := http.Header{}
	for key, values := range in {
		for _, value := range values {
			out.Add(key, value)
		}
	}
	return out
}
