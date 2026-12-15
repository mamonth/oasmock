package server

import (
	"context"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/mamonth/oasmock/internal/asyncapi"
)

// httpProtocolAdapter serves AsyncAPI http channels by reusing the HTTP mock
// response pipeline through the shared MessageHandler (RS.ASP.1, RS.ASP.10).
type httpProtocolAdapter struct{}

// Protocol implements ProtocolAdapter.
func (a *httpProtocolAdapter) Protocol() string { return asyncapi.ProtocolHTTP }

// Handler builds the HTTP handler that renders an AsyncAPI http channel route.
func (a *httpProtocolAdapter) Handler(mapping *RouteMapping, handler MessageHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBodySize))
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "failed to read request body")
			return
		}
		res, err := handler.HandleMessage(r.Context(), inboundFromHTTP(r, body))
		if err != nil {
			writeJSONErrorf(w, http.StatusInternalServerError, "failed to render message: %v", err)
			return
		}
		if !waitReplyDelay(r.Context(), res.DelayMs) {
			return
		}
		writeHTTPReply(w, res)
	}
}

// inboundFromHTTP builds the request-populated InboundMessage for an AsyncAPI
// HTTP channel (query, cookies, headers, path params, body).
func inboundFromHTTP(r *http.Request, body []byte) InboundMessage {
	headers := make(map[string]string)
	for k := range r.Header {
		value := r.Header.Get(k)
		if value != "" {
			headers[strings.ToLower(k)] = value
		}
	}
	query := make(map[string][]string, len(r.URL.Query()))
	for k, v := range r.URL.Query() {
		query[k] = v
	}
	cookies := make(map[string]string)
	for _, c := range r.Cookies() {
		cookies[c.Name] = c.Value
	}
	return InboundMessage{
		Payload:      body,
		Headers:      headers,
		PathParams:   addressParams(r),
		QueryParams:  query,
		Cookies:      cookies,
		Protocol:     asyncapi.ProtocolHTTP,
		ResolvedPath: r.URL.Path,
	}
}

// waitReplyDelay waits for the reply delay while honoring request-context
// cancellation. It reports whether the response may be written.
func waitReplyDelay(ctx context.Context, delayMs int) bool {
	if ctx.Err() != nil {
		return false
	}
	if delayMs <= 0 {
		return true
	}
	timer := time.NewTimer(time.Duration(delayMs) * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return ctx.Err() == nil
	}
}

// writeHTTPReply writes the rendered reply result, applying dynamic headers
// (user Content-Type wins over the default), status, and payload.
func writeHTTPReply(w http.ResponseWriter, res ReplyResult) {
	contentTypeSet := false
	for k, v := range res.Headers {
		if strings.EqualFold(k, "Content-Type") {
			contentTypeSet = true
		}
		w.Header().Set(k, v)
	}
	if !contentTypeSet {
		w.Header().Set("Content-Type", "application/json")
	}
	if !res.Produced {
		// AsyncAPI http send with no reply message (RS.ASP.10).
		w.WriteHeader(http.StatusOK)
		return
	}
	status := res.StatusCode
	if status <= 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	if len(res.Payload) > 0 {
		// Best effort; connection may be gone.
		_, _ = w.Write(res.Payload)
	}
}
