package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/go-chi/chi/v5"
	"github.com/mamonth/oasmock/internal/asyncapi"
	"github.com/mamonth/oasmock/internal/eventbus"
	"github.com/mamonth/oasmock/internal/extensions"
	"github.com/mamonth/oasmock/internal/runtime"
)

type responseRecorder struct {
	http.ResponseWriter
	statusCode  int
	body        []byte
	wroteHeader bool
}

// writeJSONError writes a JSON error response with the given status code and message.
func writeJSONError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `{"error": %q}`, message)
}

// writeJSONErrorf writes a formatted JSON error response.
func writeJSONErrorf(w http.ResponseWriter, status int, format string, args ...any) {
	writeJSONError(w, status, fmt.Sprintf(format, args...))
}

// writeJSON writes a JSON-encoded success/response body with the given status
// code. It is the single success-write point for the management handlers so
// they no longer duplicate the Content-Type + Encoder block per endpoint.
func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if body == nil {
		return
	}
	if err := json.NewEncoder(w).Encode(body); err != nil {
		slog.Debug("Failed to encode JSON response", "err", err)
	}
}

// decodeJSONBody reads a size-limited request body and unmarshals it into v.
// It returns an error on read failure, an empty body, or malformed JSON.
func decodeJSONBody(r *http.Request, v any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBodySize))
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return fmt.Errorf("empty request body")
	}
	return json.Unmarshal(body, v)
}

// routeKey generates a unique key for a route mapping.
func routeKey(method, pattern string) string {
	return method + " " + pattern
}

// dynamicExampleKey is the registry key for a dynamic example: protocol plus
// method and full channel/route pattern. Including the protocol keeps raw
// HTTP/WS routes and SignalR hub channel mappings isolated even when their
// paths look alike (RS.MAPI.49, RS.SHR.34).
func dynamicExampleKey(mapping *RouteMapping) string {
	key := routeKey(mapping.Method, mapping.ChiPattern)
	if mapping.Protocol == "" {
		return key
	}
	return mapping.Protocol + " " + key
}

// WriteHeader captures the status code before writing.
func (r *responseRecorder) WriteHeader(statusCode int) {
	if r.wroteHeader {
		return
	}
	r.wroteHeader = true
	r.statusCode = statusCode
	r.ResponseWriter.WriteHeader(statusCode)
}

// Write captures the written body.
func (r *responseRecorder) Write(b []byte) (int, error) {
	if !r.wroteHeader {
		r.wroteHeader = true
		r.statusCode = http.StatusOK
	}
	r.body = append(r.body, b...)
	return r.ResponseWriter.Write(b)
}

// Hijack preserves the underlying connection so WebSocket upgrades work even
// when request history recording is active.
func (r *responseRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if h, ok := r.ResponseWriter.(http.Hijacker); ok {
		return h.Hijack()
	}
	return nil, nil, fmt.Errorf("underlying ResponseWriter does not support hijacking")
}

// Flush forwards flush calls to the underlying writer when supported.
func (r *responseRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// buildRequestSource constructs the runtime request data source from an
// inbound HTTP request. When callBody is non-nil it is used verbatim (the RPC
// gateway passes the decoded call body); otherwise the request body is read,
// parsed by content type (form-urlencoded or JSON) and restored for downstream
// handlers.
func buildRequestSource(r *http.Request, mapping *RouteMapping, pathParams map[string]string, callBody any) *runtime.RequestSource {
	// Parse query parameters
	query := r.URL.Query()
	queryMap := make(map[string][]string, len(query))
	for k, v := range query {
		queryMap[k] = v
	}
	// Parse headers (lowercase keys)
	headers := make(map[string][]string, len(r.Header))
	for k, v := range r.Header {
		headers[strings.ToLower(k)] = v
	}
	// Parse cookies
	cookies := make(map[string]string)
	for _, c := range r.Cookies() {
		cookies[c.Name] = c.Value
	}
	// Parse body - note: body already read by requestHistoryMiddleware; RPC
	// bodies arrive pre-decoded in callBody. Form bodies are decoded and typed
	// by content type; other bodies fall back to JSON.
	body := callBody
	if callBody == nil && r.Body != nil {
		if bodyBytes, err := io.ReadAll(r.Body); err == nil && len(bodyBytes) > 0 {
			body = decodeHTTPBody(r.Header.Get("Content-Type"), bodyBytes, operationOf(mapping))
			// Restore body for downstream handlers
			r.Body = io.NopCloser(bytes.NewReader(bodyBytes))
			// Share the typed parse with request history recording.
			if cell := requestBodyCellFrom(r.Context()); cell != nil {
				cell.parsed = body
			}
		}
	}
	return &runtime.RequestSource{
		PathParams:  pathParams,
		QueryParams: queryMap,
		Headers:     headers,
		Body:        body,
		Cookies:     cookies,
	}
}

func (s *Server) newStateSource(prefix string) *runtime.StateSource {
	return s.engine.NewStateSource(prefix)
}

func (s *Server) newEnvSource() *runtime.EnvSource {
	return s.engine.NewEnvSource()
}

func (s *Server) makeMockHandler(mapping *RouteMapping) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.config.Verbose {
			slog.Debug("makeMockHandler invoked", "method", r.Method, "path", r.URL.Path, "pattern", mapping.Pattern, "chiPattern", mapping.ChiPattern)
		}
		s.handleMockRequestWithMapping(w, r, mapping)
	}
}

func (s *Server) handleMockRequestWithMapping(w http.ResponseWriter, r *http.Request, mapping *RouteMapping) {
	if s.config.Verbose {
		slog.Debug("handleMockRequestWithMapping called", "method", r.Method, "path", r.URL.Path, "mappingPattern", mapping.Pattern)
	}
	pathParams := s.extractPathParams(r, mapping)

	res, err := s.selectAndGenerateResponse(r, mapping, pathParams, nil)
	if err != nil {
		if err == errNoResponse {
			writeJSONError(w, http.StatusInternalServerError, "No response defined for operation")
			return
		}
		if err == errNotImplemented {
			writeJSONError(w, http.StatusNotImplemented, "No example available")
			return
		}
		writeJSONErrorf(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.writeMockResponse(w, r, res)
}

func (s *Server) writeMockResponse(w http.ResponseWriter, r *http.Request, res responseResult) {
	if cell := requestBodyCellFrom(r.Context()); cell != nil {
		cell.delayMs = res.delayMs
		cell.drop = res.drop
	}
	if !waitForDelay(r.Context(), s.lifecycleCtx, res.delayMs) {
		return
	}
	if res.drop != extensions.DropNone {
		executeHTTPDrop(w, res.drop)
		return
	}
	for k, v := range res.headers {
		w.Header().Set(k, v)
	}
	w.Header().Set("Content-Type", res.mediaType)
	w.WriteHeader(res.statusCode)
	if _, writeErr := w.Write(res.body); writeErr != nil && s.config.Verbose {
		slog.Debug("Failed to write response body", "err", writeErr)
	}
}

var (
	errNoResponse     = fmt.Errorf("no response")
	errNotImplemented = fmt.Errorf("not implemented")
)

// responseResult is the outcome of the shared mock-response pipeline: the
// body, headers and media type to write, plus the already-parsed status code.
type responseResult struct {
	body       []byte
	headers    map[string]string
	statusCode int
	mediaType  string
	delayMs    int
	drop       extensions.DropMode
}

func (s *Server) selectAndGenerateResponse(r *http.Request, mapping *RouteMapping, pathParams map[string]string, callBody any) (responseResult, error) {
	evaluator := runtime.NewEvaluator()
	evaluator.AddSource(runtime.SourceRequest, buildRequestSource(r, mapping, pathParams, callBody))
	evaluator.AddSource(runtime.SourceState, s.newStateSource(mapping.Prefix))
	evaluator.AddSource(runtime.SourceEnv, s.newEnvSource())

	statusCode, response := s.selectResponse(mapping, evaluator)
	if response == nil {
		return responseResult{}, errNoResponse
	}
	mediaType, mediaTypeObj, err := s.resolveResponseMediaType(response)
	if err != nil {
		return responseResult{}, err
	}
	opID := mapping.Prefix + ":" + mapping.Method + ":" + mapping.Pattern
	pick := pickContext{mapping: mapping, exchange: exchangeContextFromHTTP(r)}
	example, dynExample, err := s.selectOpenAPIExample(mapping, evaluator, opID, mediaTypeObj, pick)
	if err != nil {
		return responseResult{}, err
	}
	if example != nil {
		s.applyExtensions(example, evaluator, mapping.Prefix)
	}
	delayMs, drop, err := s.exampleFault(dynExample, example)
	if err != nil {
		return responseResult{}, err
	}

	body, headers, statusCode, genErr := s.generateResponse(example, dynExample, evaluator, statusCode)
	if genErr != nil {
		return responseResult{}, genErr
	}

	// Fire x-event-trigger events after the response is produced (RS.EVT.1-4).
	if example != nil {
		s.fireExampleTriggers(example, mapping.Prefix)
	}

	return responseResult{
		body:       body,
		headers:    headers,
		statusCode: parseStatusCode(statusCode),
		mediaType:  mediaType,
		delayMs:    delayMs,
		drop:       drop,
	}, nil
}

func (s *Server) resolveResponseMediaType(response *openapi3.Response) (string, *openapi3.MediaType, error) {
	if len(response.Content) == 0 {
		return "application/json", nil, nil
	}
	return s.selectMediaType(response)
}

func (s *Server) selectOpenAPIExample(mapping *RouteMapping, evaluator runtime.Evaluator, opID string, mediaTypeObj *openapi3.MediaType, pick pickContext) (*openapi3.Example, *dynamicExample, error) {
	if dynExample, _ := s.engine.selectDynamicExampleWithPick(mapping, evaluator, pick); dynExample != nil {
		return nil, dynExample, nil
	}
	if mediaTypeObj == nil {
		return nil, nil, errNotImplemented
	}
	example, _ := s.engine.selectExampleWithPick(mediaTypeObj, evaluator, opID, pick)
	if example == nil {
		return nil, nil, errNotImplemented
	}
	return example, nil, nil
}

// exampleFault resolves the effective delay and drop mode for a selected
// OpenAPI dynamic or static example.
func (s *Server) exampleFault(dynExample *dynamicExample, example *openapi3.Example) (int, extensions.DropMode, error) {
	if dynExample != nil {
		return effectiveDelayMs(s.config.Delay, dynExample.delay, dynExample.hasDelay), dynExample.drop, nil
	}
	if example == nil {
		return effectiveDelayMs(s.config.Delay, 0, false), extensions.DropNone, nil
	}
	ev := extensions.OpenAPIExampleValue(example)
	delay, hasDelay, delayErr := extensions.ValueDelay(ev)
	if delayErr != nil {
		return 0, extensions.DropNone, delayErr
	}
	drop, _, dropErr := extensions.ValueDrop(ev)
	if dropErr != nil {
		return 0, extensions.DropNone, dropErr
	}
	return effectiveDelayMs(s.config.Delay, delay, hasDelay), drop, nil
}

// fireExampleTriggers dispatches the x-event-trigger events declared on an
// OpenAPI response example against the schema's event broker.
func (s *Server) fireExampleTriggers(example *openapi3.Example, prefix string) {
	if s.eventDriver == nil || example == nil {
		return
	}
	triggers, ok := extensions.ExtractEventTriggers(example)
	if !ok {
		return
	}
	for _, trigger := range triggers {
		delay := triggerDelay(trigger.Delay)
		s.eventDriver.fire(trigger.Name, trigger.Payload, prefix, trigger.Global, delay)
	}
}

// triggerDelay maps a trigger delay (ms) to a schedule.
func triggerDelay(ms int) *eventbus.DelaySchedule {
	if ms <= 0 {
		return nil
	}
	return &eventbus.DelaySchedule{Ms: ms}
}

func parseStatusCode(codeStr string) int {
	if codeStr == "default" {
		return DefaultStatusCode
	}
	code, err := strconv.Atoi(codeStr)
	if err != nil {
		return DefaultStatusCode
	}
	return code
}

// requestHistoryMiddleware records incoming requests and responses.
func (s *Server) requestHistoryMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Capture request body (up to 1MB)
		var requestBody []byte
		if r.Body != nil {
			body, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBodySize)) // 1MB
			if err == nil {
				requestBody = body
				// Restore body for downstream handlers
				r.Body = io.NopCloser(bytes.NewReader(body))
			} else if s.config.Verbose {
				slog.Debug("Failed to read request body", "err", err)
			}
		}

		cell := &requestBodyCell{}
		ex := s.acceptExchange(exchangeRequest{
			Protocol:     asyncapi.ProtocolHTTP,
			Method:       r.Method,
			Path:         r.URL.Path,
			ResolvedPath: r.URL.Path,
			Query:        r.URL.RawQuery,
			Headers:      r.Header.Clone(),
			RawBody:      requestBody,
		})
		r = r.WithContext(withExchangeContext(withRequestBodyCell(r.Context(), cell), ex))

		// Create response recorder
		recorder := &responseRecorder{
			ResponseWriter: w,
		}

		start := time.Now()
		next.ServeHTTP(recorder, r)
		duration := time.Since(start)

		// Build request record. The history sequence is anchored to the
		// accepted live event sequence (RS.MAPI.106, RS.MAPI.107).
		record := RequestRecord{
			ID:           ex.RequestID,
			Seq:          ex.AcceptedSeq,
			Timestamp:    start,
			Method:       r.Method,
			Path:         r.URL.Path,
			Protocol:     asyncapi.ProtocolHTTP,
			Direction:    "in",
			ResolvedPath: r.URL.Path,
			Query:        r.URL.RawQuery,
			Headers:      r.Header.Clone(),
			Body:         requestBody,
			ParsedBody:   cell.parsed,
			Delay:        cell.delayMs,
			Response: &ResponseRecord{
				StatusCode: recorder.statusCode,
				Headers:    recorder.Header().Clone(),
				Body:       recorder.body,
				Duration:   duration,
			},
		}

		s.historyStore.Add(record)
		if recorder.wroteHeader && cell.drop == extensions.DropNone {
			s.emitResponseSent(ex, responseObservation{
				StatusCode: recorder.statusCode,
				Headers:    flatHeaders(recorder.Header().Clone()),
				Body:       recorder.body,
				DelayMs:    cell.delayMs,
				Duration:   duration,
			})
		}
	})
}

// verboseLoggingMiddleware logs request/response details when verbose is enabled.
func (s *Server) verboseLoggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.config.Verbose {
			next.ServeHTTP(w, r)
			return
		}

		start := time.Now()
		slog.Info("Request started", "time", start.Format(time.RFC3339), "method", r.Method, "path", r.URL.Path)
		if ctx := chi.RouteContext(r.Context()); ctx != nil {
			slog.Debug("Route matched", "pattern", ctx.RoutePattern(), "keys", ctx.URLParams.Keys, "values", ctx.URLParams.Values)
		} else {
			slog.Debug("No route matched")
		}
		next.ServeHTTP(w, r)
		duration := time.Since(start)
		slog.Info("Request completed", "time", start.Format(time.RFC3339), "duration", duration)
	})
}

// extractPathParams extracts path parameters from the request using chi URL
// params. Path parameters are only authoritative when chi has routed the
// request against a brace-form pattern (mock routes, protocol adapters and the
// RPC gateway's procedure routes); non-routed invocations yield no params.
func (s *Server) extractPathParams(r *http.Request, mapping *RouteMapping) map[string]string {
	params := make(map[string]string)
	if r == nil {
		return params
	}
	ctx := chi.RouteContext(r.Context())
	if s.config.Verbose {
		slog.Debug("extractPathParams", "ctxNil", ctx == nil, "method", r.Method, "path", r.URL.Path, "chiPattern", mapping.ChiPattern)
	}
	if ctx != nil {
		// URLParams are stored in ctx.URLParams.Keys and Values
		for i, key := range ctx.URLParams.Keys {
			if i < len(ctx.URLParams.Values) {
				params[key] = ctx.URLParams.Values[i]
			}
		}
	}
	return params
}
