package server

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// streamFilter holds a subscriber's connect-time filters (RS.AMG.23,
// RS.AMG.48-52). Legacy events/channels filters retain their semantics; plural
// filters are ORed within one parameter and ANDed across parameters.
type streamFilter struct {
	events   []string
	channels []string
	types    []string
	methods  []string
	paths    []string
	// pathGlobs matches resolved paths; pathPrefixes tests resolved path prefix.
	pathGlobs     []string
	pathPrefixes  []string
	protocols     []string
	responseCodes []int
	bodyFields    map[string][]string
	queryFields   map[string][]string
}

// parseStreamFilters parses and validates the connect-time stream query
// parameters. Invalid filter values (unknown protocol, non-integer response
// code) return an error so the handler can answer HTTP 400 before upgrading
// (RS.AMG.50).
func parseStreamFilters(r *http.Request) (streamFilter, error) {
	values := r.URL.Query()
	filter := streamFilter{
		events:       splitComma(values.Get("events")),
		channels:     splitComma(values.Get("channels")),
		types:        splitPlural(values, "types"),
		methods:      splitPlural(values, "methods"),
		paths:        splitPlural(values, "paths"),
		pathGlobs:    splitPlural(values, "path_globs"),
		pathPrefixes: splitPlural(values, "path_prefixes"),
		protocols:    splitPlural(values, "protocols"),
		bodyFields:   parseFieldFilters(values, "body."),
		queryFields:  parseFieldFilters(values, "query."),
	}
	if err := validateProtocols(filter.protocols); err != nil {
		return streamFilter{}, err
	}
	codes, err := parseResponseCodes(splitPlural(values, "response_codes"))
	if err != nil {
		return streamFilter{}, err
	}
	filter.responseCodes = codes
	return filter, nil
}

// splitPlural collects every occurrence of a query parameter, splitting each
// value on commas and trimming whitespace (repeated keys and comma-separated
// values are both supported, RS.AMG.48).
func splitPlural(values map[string][]string, key string) []string {
	var out []string
	for _, raw := range values[key] {
		for _, part := range strings.Split(raw, ",") {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				out = append(out, trimmed)
			}
		}
	}
	return out
}

// parseFieldFilters collects body.<field>/query.<field> parameters into a
// field -> OR-values map.
func parseFieldFilters(values map[string][]string, prefix string) map[string][]string {
	out := make(map[string][]string)
	for _, key := range keysWithPrefix(values, prefix) {
		field := strings.TrimPrefix(key, prefix)
		generated := splitPlural(values, key)
		if len(generated) == 0 {
			continue
		}
		out[field] = append(out[field], generated...)
	}
	return out
}

func validateProtocols(protocols []string) error {
	for _, protocol := range protocols {
		if !isKnownProtocol(protocol) {
			return fmt.Errorf("invalid protocol %q: expected http, ws, or signalr", protocol)
		}
	}
	return nil
}

func parseResponseCodes(raw []string) ([]int, error) {
	out := make([]int, 0, len(raw))
	for _, value := range raw {
		code, err := strconv.Atoi(value)
		if err != nil {
			return nil, fmt.Errorf("invalid response_codes value %q: expected an integer", value)
		}
		out = append(out, code)
	}
	return out, nil
}

// filterMatches applies a subscriber's event/channel and plural filters to an
// envelope. An omitted filter matches everything; a filter whose field is not
// applicable to an envelope does not exclude it (RS.AMG.23, RS.AMG.51,
// RS.AMG.52).
//
//nolint:gocyclo // filter composition matrix across legacy and plural parameters
func filterMatches(f streamFilter, env manageEnvelope) bool {
	if len(f.events) > 0 && env.Type == "event" && env.Event != nil && !globMatchAny(f.events, env.Event.Name) {
		return false
	}
	if len(f.channels) > 0 {
		channel := envelopeChannel(env)
		if channel != "" && !globMatchAny(f.channels, channel) {
			return false
		}
	}
	if len(f.types) > 0 {
		name := canonicalEventName(env)
		if name == "" || !globMatchAny(f.types, name) {
			return false
		}
	}
	if !matchesResponseCodes(f, env) {
		return false
	}
	return matchesRequestFilters(f, env)
}

// canonicalEventName returns type.action when the envelope carries an action,
// otherwise type (design decision 2).
func canonicalEventName(env manageEnvelope) string {
	action := envelopeAction(env)
	if action != "" {
		return env.Type + "." + action
	}
	return env.Type
}

//nolint:gocyclo // per-envelope-type action dispatch
func envelopeAction(env manageEnvelope) string {
	switch env.Type {
	case "consumer":
		if env.Consumer != nil {
			return env.Consumer.Action
		}
	case "schedule":
		if env.Schedule != nil {
			return env.Schedule.Action
		}
	case "request":
		if env.Request != nil {
			return env.Request.Action
		}
	case "response":
		if env.Response != nil {
			return env.Response.Action
		}
	case "example":
		if env.Example != nil {
			return env.Example.Action
		}
	}
	return ""
}

// envelopeChannel resolves the channel a notification envelope refers to. Event
// envelopes carry a schema scope, not a channel, so the channels filter does
// not apply to them (empty result).
//
//nolint:gocyclo // per-envelope-type channel dispatch
func envelopeChannel(env manageEnvelope) string {
	switch env.Type {
	case "push":
		if env.Push != nil {
			return env.Push.Channel
		}
	case "consumer":
		if env.Consumer != nil {
			return env.Consumer.Channel
		}
	case "schedule":
		if env.Schedule != nil {
			return env.Schedule.Channel
		}
	case "example":
		if env.Example != nil && env.Example.Channel != "" {
			return env.Example.Channel
		}
		if env.exchange != nil {
			return env.exchange.Channel
		}
	case "request", "response":
		if env.exchange != nil {
			return env.exchange.Channel
		}
	case "event":
		// Event envelopes carry a schema scope, not a channel; the channels
		// filter does not apply to them.
	}
	return ""
}

func matchesResponseCodes(f streamFilter, env manageEnvelope) bool {
	if len(f.responseCodes) == 0 || env.Type != "response" {
		return true
	}
	if env.Response == nil {
		return false
	}
	for _, code := range f.responseCodes {
		if env.Response.StatusCode == code {
			return true
		}
	}
	return false
}

// requestFilterView returns the request-phase view for an envelope when request
// filters are applicable: request.accepted directly, and response.sent /
// request-correlated example.picked via the captured exchange context.
func requestFilterView(env manageEnvelope) (*recordView, bool) {
	switch env.Type {
	case "request":
		if env.exchange != nil {
			return &recordView{rec: env.exchange.record}, true
		}
		if env.Request != nil {
			return &recordView{rec: requestRecordFromEnvelope(env.Request)}, true
		}
	case "response", "example":
		if env.exchange != nil {
			return &recordView{rec: env.exchange.record}, true
		}
	}
	return nil, false
}

// matchesRequestFilters applies methods/paths/protocols/body/query filters to
// the envelopes they are applicable to, leaving all other envelopes untouched
// (RS.AMG.51).
func matchesRequestFilters(f streamFilter, env manageEnvelope) bool {
	if env.Type == "consumer" {
		return matchConsumerProtocol(f, env)
	}
	if env.Type == "example" && env.exchange == nil {
		return matchStandaloneExampleProtocol(f, env)
	}
	view, ok := requestFilterView(env)
	if !ok {
		return true
	}
	rec := view.rec
	if !matchesStringAny(f.protocols, rec.Protocol) {
		return false
	}
	if !matchesStringAny(f.methods, rec.Method) {
		return false
	}
	if !matchesPathFilters(f, rec) {
		return false
	}
	if !matchesFieldFilters(view, f.bodyFields, true) {
		return false
	}
	return matchesFieldFilters(view, f.queryFields, false)
}

func matchConsumerProtocol(f streamFilter, env manageEnvelope) bool {
	if len(f.protocols) == 0 || env.Consumer == nil {
		return true
	}
	return matchesStringAny(f.protocols, env.Consumer.Protocol)
}

func matchStandaloneExampleProtocol(f streamFilter, env manageEnvelope) bool {
	if len(f.protocols) == 0 || env.Example == nil {
		return true
	}
	return matchesStringAny(f.protocols, env.Example.Protocol)
}

func matchesStringAny(filter []string, value string) bool {
	if len(filter) == 0 || value == "" {
		return true
	}
	for _, candidate := range filter {
		if candidate == value {
			return true
		}
	}
	return false
}

//nolint:gocyclo // exact/glob/prefix path filter combination matrix
func matchesPathFilters(f streamFilter, rec RequestRecord) bool {
	if len(f.paths) > 0 {
		matched := false
		for _, want := range f.paths {
			if want == rec.Path || want == rec.ResolvedPath {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	path := recordPath(rec)
	if len(f.pathGlobs) > 0 && !globMatchAny(f.pathGlobs, path) {
		return false
	}
	if len(f.pathPrefixes) > 0 {
		matched := false
		for _, prefix := range f.pathPrefixes {
			if strings.HasPrefix(path, prefix) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func matchesFieldFilters(view *recordView, fields map[string][]string, body bool) bool {
	for field, wants := range fields {
		matched := false
		for _, want := range wants {
			if body && view.bodyFieldMatches(field, want) {
				matched = true
				break
			}
			if !body && view.queryFieldMatches(field, want) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func requestRecordFromEnvelope(req *manageRequestEnvelope) RequestRecord {
	headers := http.Header{}
	for key, value := range req.Headers {
		headers.Set(key, value)
	}
	return RequestRecord{
		ID:           req.RequestID,
		Method:       req.Method,
		Path:         req.Path,
		Protocol:     req.Protocol,
		ResolvedPath: req.ResolvedPath,
		Query:        req.Query,
		Headers:      headers,
		Body:         []byte(req.RawBody),
		ParsedBody:   req.Body,
	}
}
