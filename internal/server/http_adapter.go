package server

import (
	"context"
	"io"
	"net/http"
	"strings"

	"github.com/mamonth/oasmock/internal/asyncapi"
	"github.com/mamonth/oasmock/internal/extensions"
)

// httpProtocolAdapter serves AsyncAPI http channels by reusing the HTTP mock
// response pipeline through the shared MessageHandler (RS.ASP.1, RS.ASP.10).
type httpProtocolAdapter struct {
	lifecycleCtx context.Context
	hooks        builtInHooks
}

// Protocol implements ProtocolAdapter.
func (a *httpProtocolAdapter) Protocol() string { return asyncapi.ProtocolHTTP }

// Handler builds the HTTP handler that renders an AsyncAPI http channel route.
func (a *httpProtocolAdapter) Handler(mapping *RouteMapping, handler MessageHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rec := &responseRecorder{ResponseWriter: w}
		body, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBodySize))
		if err != nil {
			writeJSONError(rec, http.StatusBadRequest, "failed to read request body")
			return
		}
		var ex *exchangeContext
		if a.hooks.OnAccept != nil {
			ex = a.hooks.OnAccept(newExchangeRequest(r, mapping, body))
		}
		in := inboundFromHTTP(r, body)
		in.Exchange = ex
		ctx := withExchangeContext(r.Context(), ex)
		res, err := handler.HandleMessage(ctx, in)
		if err != nil {
			writeJSONErrorf(rec, http.StatusInternalServerError, "failed to render message: %v", err)
			a.emitHTTPResponse(ex, rec, 0)
			return
		}
		if !waitForDelay(r.Context(), a.lifecycleCtx, res.DelayMs) {
			return
		}
		if res.Drop != extensions.DropNone {
			executeHTTPDrop(rec, res.Drop)
			return
		}
		writeHTTPReply(rec, res)
		a.emitHTTPResponse(ex, rec, res.DelayMs)
	}
}

// emitHTTPResponse publishes response.sent after the transport writer captured
// a written response; cancelled/dropped exchanges write no header and emit no
// response.sent (RS.AMG.40-41).
func (a *httpProtocolAdapter) emitHTTPResponse(ex *exchangeContext, rec *responseRecorder, delayMs int) {
	if ex == nil || !rec.wroteHeader || a.hooks.OnResponse == nil {
		return
	}
	a.hooks.OnResponse(ex, responseObservation{
		StatusCode: rec.statusCode,
		Headers:    flatHeaders(rec.Header().Clone()),
		Body:       rec.body,
		DelayMs:    delayMs,
	})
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
