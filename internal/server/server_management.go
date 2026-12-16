package server

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/mamonth/oasmock/internal/asyncapi"
	"github.com/mamonth/oasmock/internal/extensions"
	"github.com/mamonth/oasmock/internal/loader"
	"github.com/xeipuuv/gojsonschema"
)

// triggerKindString maps an extensions.TriggerKind to the wire value used in
// the POST /_mock/examples response "kind" field (OpenAPI enum: event|interval).
func triggerKindString(kind extensions.TriggerKind) string {
	switch kind {
	case extensions.TriggerEvent:
		return "event"
	case extensions.TriggerPeriodic:
		return "interval"
	default:
		return ""
	}
}

// findAsyncRouteMapping resolves an AsyncAPI route mapping by protocol and
// channel address (RS.MAPI.19, RS.MAPI.21).
func (s *Server) findAsyncRouteMapping(protocol, channel, method string) *RouteMapping {
	for i := range s.mappings {
		mapping := &s.mappings[i]
		if mapping.Protocol == "" {
			continue
		}
		if protocol != "" && mapping.Protocol != protocol {
			continue
		}
		if mapping.Path != channel {
			continue
		}
		if method != "" && mapping.Method != method && method != DefaultMethod {
			continue
		}
		return mapping
	}
	return nil
}

// addExampleRequestSchema is the runtime request-validation schema for
// POST /_mock/examples (design D2: oneOf two-branch target discriminator — the
// sync branch requires path+response and forbids every async-only field, the
// async branch requires channel+response and forbids path). It is not
// hand-written: it is regenerated from components.schemas.AddExampleRequest in
// api/openapi.yaml (see add_example_request_schema_gen.go), keeping the OpenAPI
// document the single source of truth for the management contract.
var addExampleRequestSchema = func() gojsonschema.JSONLoader {
	loader := gojsonschema.NewBytesLoader(AddExampleRequestSchemaJSON)
	if _, err := gojsonschema.NewSchemaLoader().Compile(loader); err != nil {
		panic("generated AddExampleRequest schema failed to compile: " + err.Error())
	}
	return loader
}()

func validateAddExampleRequest(rawJSON []byte) error {
	loader := gojsonschema.NewBytesLoader(rawJSON)
	result, err := gojsonschema.Validate(addExampleRequestSchema, loader)
	if err != nil {
		return fmt.Errorf("schema validation failed: %w", err)
	}
	if !result.Valid() {
		var errStrs []string
		for _, desc := range result.Errors() {
			errStrs = append(errStrs, desc.String())
		}
		return fmt.Errorf("invalid request: %s", strings.Join(errStrs, "; "))
	}
	return nil
}

// newExampleID returns a time-unique example id in the given namespace. The
// namespace prefix keeps runtime-async ids ("rtex-") disjoint from sync
// dynamic-example ids ("dynex-"), so DELETE /_mock/examples/{id} never has to
// disambiguate a collision between the two registries.
func newExampleID(namespace string) string {
	return fmt.Sprintf("%s-%d", namespace, time.Now().UnixNano())
}

// addExampleRequest is the decoded body of POST /_mock/examples.
type addExampleRequest struct {
	Path        string              `json:"path"`
	Method      string              `json:"method"`
	Protocol    string              `json:"protocol"`
	Channel     string              `json:"channel"`
	Interval    int                 `json:"interval"`
	DelayMs     int                 `json:"-"`
	Drop        extensions.DropMode `json:"-"`
	Once        bool                `json:"once"`
	Validate    *bool               `json:"validate"`
	TTL         int                 `json:"ttl"`
	Conditions  map[string]any      `json:"conditions"`
	intervalSet bool
	delaySet    bool
	Response    struct {
		Code    int               `json:"code"`
		Headers map[string]string `json:"headers"`
		Body    any               `json:"body"`
	} `json:"response"`
}

func (s *Server) handleAddExample(w http.ResponseWriter, r *http.Request) {
	req, err := decodeAddExampleRequest(r)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	mapping, err := s.resolveExampleTarget(req)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.validateResolvedExample(req, mapping); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if isEmissionExample(mapping, req) {
		s.registerAsyncRuntimeExample(w, req, mapping)
		return
	}
	s.registerDynamicExample(w, req, mapping)
}

// validateResolvedExample runs the target-dependent validation after the
// mapping has been resolved: AsyncAPI strict field validation and optional
// OpenAPI response-body schema validation.
func (s *Server) validateResolvedExample(req *addExampleRequest, mapping *RouteMapping) error {
	if mapping.Protocol != "" {
		if err := validateAsyncExampleRequest(mapping, req); err != nil {
			return err
		}
	}
	if req.Drop != extensions.DropNone && isEmissionExample(mapping, req) {
		return fmt.Errorf("'drop' is only valid on reply/response examples, not emission examples")
	}
	if req.Validate != nil && !*req.Validate {
		return nil
	}
	if mapping.Operation == nil || mapping.Responses == nil {
		return nil
	}
	return s.validateExampleResponse(req, mapping)
}

// validateExampleResponse validates an add-example response body against the
// resolved route's OpenAPI response schema for the requested status code and
// media type. Async targets have no OpenAPI schema and skip validation.
func (s *Server) validateExampleResponse(req *addExampleRequest, mapping *RouteMapping) error {
	if req.Response.Body == nil {
		return nil
	}
	schema := responseSchemaFor(mapping.Responses, req.Response.Code)
	if schema == nil {
		return nil
	}
	if err := schema.VisitJSON(req.Response.Body); err != nil {
		return fmt.Errorf("response body does not match the OpenAPI schema for status %d: %w", req.Response.Code, err)
	}
	return nil
}

// responseSchemaFor returns the JSON schema of a response status code's first
// JSON media type, or nil when none is declared.
func responseSchemaFor(responses *openapi3.Responses, code int) *openapi3.Schema {
	if responses == nil {
		return nil
	}
	respMap := responses.Map()
	respRef := respMap[fmt.Sprintf("%d", code)]
	if respRef == nil || respRef.Value == nil || respRef.Value.Content == nil {
		return nil
	}
	for _, mt := range respRef.Value.Content {
		if mt == nil || mt.Schema == nil || mt.Schema.Value == nil {
			continue
		}
		return mt.Schema.Value
	}
	return nil
}

// decodeRawRequestFields decodes the raw request object. It rejects a stale
// top-level `match` field the async-only selector was removed in favor of the
// unified `conditions` (RS.MAPI.37), and returns the raw field map so field
// presence can be checked even for zero values.
func decodeRawRequestFields(bodyBytes []byte) (map[string]any, error) {
	var raw map[string]any
	if err := json.Unmarshal(bodyBytes, &raw); err != nil {
		return nil, fmt.Errorf("invalid JSON")
	}
	if _, ok := raw["match"]; ok {
		return nil, fmt.Errorf("'match' is removed; use 'conditions'")
	}
	return raw, nil
}

// rejectSyncTimingFields rejects async-only interval on an OpenAPI (sync)
// target (RS.MAPI.28). Delay is shared by sync and async targets.
func rejectSyncTimingFields(req *addExampleRequest) error {
	if req.intervalSet {
		return fmt.Errorf("'interval' is only valid on an AsyncAPI target")
	}
	return nil
}

// decodeAddExampleRequest reads, schema-validates and decodes an add-example
// body, applying the field checks that are independent of the resolved target.
func decodeAddExampleRequest(r *http.Request) (*addExampleRequest, error) {
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read request body: %w", err)
	}
	if err := validateAddExampleRequest(bodyBytes); err != nil {
		return nil, err
	}
	raw, err := decodeRawRequestFields(bodyBytes)
	if err != nil {
		return nil, err
	}
	var req addExampleRequest
	if err := json.Unmarshal(bodyBytes, &req); err != nil {
		return nil, fmt.Errorf("invalid JSON")
	}
	_, req.intervalSet = raw["interval"]
	if err := applyTimingAndDrop(raw, &req); err != nil {
		return nil, err
	}
	if req.Response.Code == 0 || (req.Path == "" && req.Channel == "") {
		return nil, fmt.Errorf("missing required fields")
	}
	req.Method = cmp.Or(req.Method, DefaultMethod)
	return &req, nil
}

func applyTimingAndDrop(raw map[string]any, req *addExampleRequest) error {
	if delayVal, ok := raw["delay"]; ok {
		req.delaySet = true
		ms, err := extensions.ParseDelay(delayVal)
		if err != nil {
			return fmt.Errorf("invalid delay: %w", err)
		}
		req.DelayMs = ms
	}
	if dropVal, ok := raw["drop"]; ok {
		mode, err := extensions.ParseDrop(dropVal)
		if err != nil {
			return err
		}
		req.Drop = mode
	}
	return nil
}

// asyncExamplePlane is the single plane an AsyncAPI example is registered on.
type asyncExamplePlane int

const (
	// asyncPlaneReply examples are selected against an inbound message/request.
	asyncPlaneReply asyncExamplePlane = iota
	// asyncPlaneEmission examples are driven by the event broker or scheduler.
	asyncPlaneEmission
)

// maxAsyncReplyDelayMs bounds a reply delay (24h) so time.Duration cannot
// overflow and pending reply queues stay bounded.
const maxAsyncReplyDelayMs = extensions.MaxReplyDelayMs

// asyncConditionContexts summarizes which expression contexts a conditions map
// references.
type asyncConditionContexts struct {
	event      bool
	reply      bool
	connection bool
}

// classifyAsyncExample is the single AsyncAPI condition classifier used by
// target resolution and add-example registration (design D1). It is independent
// of operation action and maps conditions/interval to exactly one plane or an
// error.
func classifyAsyncExample(mapping *RouteMapping, req *addExampleRequest) (asyncExamplePlane, error) {
	if err := validateAsyncTrigger(req); err != nil {
		return 0, err
	}
	ctx := asyncConditionContexts{
		event:      extensions.MatchReferencesEvent(req.Conditions),
		reply:      extensions.MatchReferencesReplyContext(req.Conditions),
		connection: extensions.MatchReferencesConnection(req.Conditions),
	}
	if err := validateAsyncContextCombination(mapping, ctx); err != nil {
		return 0, err
	}
	return asyncPlaneFor(req, ctx)
}

// validateAsyncTrigger rejects interval/condition mutual exclusion and
// non-positive intervals.
func validateAsyncTrigger(req *addExampleRequest) error {
	if req.Interval > 0 && len(req.Conditions) > 0 {
		return fmt.Errorf("'interval' and 'conditions' are mutually exclusive")
	}
	if req.Interval < 0 {
		return fmt.Errorf("'interval' must be a positive integer")
	}
	return nil
}

// validateAsyncContextCombination rejects mixed event/reply contexts and
// connection conditions on HTTP targets.
func validateAsyncContextCombination(mapping *RouteMapping, ctx asyncConditionContexts) error {
	if ctx.connection && mapping.Protocol == asyncapi.ProtocolHTTP {
		return fmt.Errorf("{$connection.*} conditions are not supported on an HTTP target: HTTP has no persistent connection context")
	}
	if ctx.event && ctx.reply {
		return fmt.Errorf("'conditions' mix the event context ({$event.*}) with a reply context ({$request.*}/{$message.*}/{$channel.*})")
	}
	return nil
}

// asyncPlaneFor maps a validated request to emission or reply, rejecting
// connection-only and literal-only condition maps.
func asyncPlaneFor(req *addExampleRequest, ctx asyncConditionContexts) (asyncExamplePlane, error) {
	if ctx.event || req.Interval > 0 {
		return asyncPlaneEmission, nil
	}
	if ctx.reply || len(req.Conditions) == 0 {
		return asyncPlaneReply, nil
	}
	return 0, fmt.Errorf("async target 'conditions' must reference the event context ({$event.*}) or a reply context ({$request.*}/{$message.*}/{$channel.*}); connection-only or literal-only matches have no trigger")
}

// validateAsyncExampleRequest enforces AsyncAPI-only field constraints that
// depend on the resolved target: HTTP status range and reply delay bounds.
func validateAsyncExampleRequest(mapping *RouteMapping, req *addExampleRequest) error {
	if _, err := classifyAsyncExample(mapping, req); err != nil {
		return err
	}
	if req.Response.Code < 100 || req.Response.Code > 599 {
		return fmt.Errorf("response.code %d is outside the valid HTTP status range 100..599", req.Response.Code)
	}
	if req.DelayMs < 0 || req.DelayMs > maxAsyncReplyDelayMs {
		return fmt.Errorf("delay %d is outside the supported reply delay range 0..%d ms", req.DelayMs, maxAsyncReplyDelayMs)
	}
	return nil
}

// resolveExampleTarget maps an add-example request to its route: AsyncAPI
// targets resolve by protocol/channel, OpenAPI targets by path/method. A
// runtime match on an async target must drive emission, so only an
// {$event.*}-based conditions is accepted; a connection-only or literal match
// has no trigger and is rejected rather than silently registered nowhere
// (RS.MAPI.24-26, RS.MAPI.33).
func (s *Server) resolveExampleTarget(req *addExampleRequest) (*RouteMapping, error) {
	if req.Protocol != "" || req.Channel != "" {
		mapping := s.findAsyncRouteMapping(req.Protocol, req.Channel, req.Method)
		if mapping == nil {
			// A SignalR hub channel is deliberately absent from the raw-route
			// mapping table (design D7), so resolve it directly against the
			// hubs when the raw-route scan misses (design D3). The requested
			// protocol must not contradict the hub target: only an explicit
			// "signalr" (or an omitted protocol) may fall back to a hub channel.
			mapping = s.hubRouteMapping(req.Protocol, req.Channel)
		}
		if mapping == nil {
			return nil, fmt.Errorf("no matching route found")
		}
		if _, err := classifyAsyncExample(mapping, req); err != nil {
			return nil, err
		}
		return mapping, nil
	}
	for i := range s.mappings {
		if m := &s.mappings[i]; m.Pattern == req.Path && m.Method == req.Method {
			if err := rejectSyncTimingFields(req); err != nil {
				return nil, err
			}
			return m, nil
		}
	}
	return nil, fmt.Errorf("no matching route found")
}

// hubRouteMapping builds a hub-backed RouteMapping for an address served by a
// SignalR hub channel (design D3). It returns nil when the address matches no
// hub channel or the requested protocol contradicts a hub target (anything
// other than "signalr" or an omitted protocol).
func (s *Server) hubRouteMapping(protocol, channel string) *RouteMapping {
	if protocol != "" && protocol != asyncapi.ProtocolSignalR {
		return nil
	}
	hub, channelID := s.hubMgr.hubChannelForAddress(channel)
	if hub == nil {
		return nil
	}
	return &RouteMapping{
		Method:     http.MethodGet,
		Path:       channel,
		Pattern:    channel,
		Prefix:     hub.prefix,
		ChiPattern: channel,
		Protocol:   asyncapi.ProtocolSignalR,
		Messages:   loader.MessageSpecsFromAsync(hub.channels[channelID].Messages),
	}
}

// isEmissionExample reports whether an async target belongs to the emission
// plane (event or interval) rather than the dynamic reply registry.
func isEmissionExample(mapping *RouteMapping, req *addExampleRequest) bool {
	if mapping.Protocol == "" {
		return false
	}
	return req.Interval > 0 || extensions.MatchReferencesEvent(req.Conditions)
}

// registerAsyncRuntimeExample registers an event-driven or periodically driven
// example through the event broker / scheduler and responds with its runtime
// identity (RS.MAPI.24-26).
func (s *Server) registerAsyncRuntimeExample(w http.ResponseWriter, req *addExampleRequest, mapping *RouteMapping) {
	id := newExampleID("rtex")
	headers := make(map[string]any, len(req.Response.Headers))
	for k, v := range req.Response.Headers {
		headers[k] = v
	}
	ext := make(map[string]any)
	if len(req.Conditions) > 0 {
		ext["x-mock-match"] = req.Conditions
	}
	if req.Interval > 0 {
		ext["x-mock-interval"] = req.Interval
	}
	if req.delaySet {
		ext["x-mock-delay"] = req.DelayMs
	}
	example := &loader.MessageExampleSpec{
		Name:       "runtime-" + id,
		Headers:    headers,
		Payload:    req.Response.Body,
		Extensions: ext,
	}
	kind, jobID, err := s.registerRuntimeExample(id, mapping, example)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"message": "Example added",
		"id":      id,
		"kind":    triggerKindString(kind),
		"jobID":   jobID,
	})
}

// registerDynamicExample stores a sync or async reply example in the example
// registry and responds with its id.
func (s *Server) registerDynamicExample(w http.ResponseWriter, req *addExampleRequest, mapping *RouteMapping) {
	if mapping.Protocol != "" && (req.DelayMs < 0 || req.DelayMs > maxAsyncReplyDelayMs) {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("delay %d is outside the supported reply delay range 0..%d ms", req.DelayMs, maxAsyncReplyDelayMs))
		return
	}
	id := newExampleID("dynex")
	example := dynamicExample{
		onceID:     id,
		once:       req.Once,
		conditions: req.Conditions,
		ttl:        req.TTL,
		delay:      req.DelayMs,
		hasDelay:   req.delaySet,
		drop:       req.Drop,
	}
	if req.TTL > 0 {
		example.addedAt = time.Now()
	}
	example.response.code = req.Response.Code
	example.response.headers = req.Response.Headers
	example.response.body = req.Response.Body
	// Store under mapping key
	key := dynamicExampleKey(mapping)
	if s.config.Verbose {
		slog.Debug("handleAddExample: storing dynamic example",
			"key", key,
			"path", req.Path,
			"method", req.Method,
			"chiPattern", mapping.ChiPattern,
			"pattern", mapping.Pattern,
			"numExamples", len(s.registry.dynamicExamples[key])+1)
	}
	s.registry.addDynamic(key, example)
	// Respond with success
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"message": "Example added",
		"id":      id,
	})
}
