package server

import (
	"cmp"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/mamonth/oasmock/internal/asyncapi"
	"github.com/mamonth/oasmock/internal/extensions"
	"github.com/mamonth/oasmock/internal/loader"
	"github.com/mamonth/oasmock/internal/runtime"
)

// ---------------------------------------------------------------------------
// AsyncAPI message rendering
// ---------------------------------------------------------------------------

// renderAsyncMessage selects a message example from the route's AsyncAPI
// message specs (or an injected dynamic example), evaluates runtime
// expressions, applies x-mock-set-state, and returns the rendered payload
// bytes as (count, body). It is kept as a thin compatibility wrapper around
// renderAsyncReply for tests and internal callers.
func (e *exampleEngine) renderAsyncMessage(mapping *RouteMapping, in InboundMessage) (int, []byte, error) {
	res, err := e.renderAsyncReply(mapping, in)
	if err != nil {
		return 0, nil, err
	}
	if !res.Produced {
		return 0, nil, nil
	}
	return 1, res.Payload, nil
}

// RenderAsyncReply renders an inbound AsyncAPI reply through the shared reply
// pipeline, honoring render intent (reply vs receive connect snapshot),
// dynamic-before-static precedence, atomic one-shot consumption, match-time
// render, delay and dynamic HTTP status/headers (design D2-D5).
func (e *exampleEngine) RenderAsyncReply(mapping *RouteMapping, in InboundMessage) (ReplyResult, error) {
	return e.renderAsyncReply(mapping, in)
}

func (e *exampleEngine) renderAsyncReply(mapping *RouteMapping, in InboundMessage) (ReplyResult, error) {
	evaluator := e.newAsyncEvaluator(mapping, in)
	key := dynamicExampleKey(mapping)

	pick := asyncPickContext(mapping, in)
	// Dynamic examples injected via the management API take priority. A WS
	// receive connect snapshot skips conditioned reply examples while keeping
	// the legacy unconditional override (design D2, RS.MAPI.73).
	var dyn *dynamicExample
	var dynKey string
	if in.Intent == RenderIntentReceiveSnapshot {
		dyn, dynKey = e.registry.selectUnconditionedDynamic(key, evaluator)
	} else {
		dyn, dynKey = e.registry.selectDynamic(key, evaluator)
	}
	if dyn != nil {
		e.emitPicked(pick, cmp.Or(dyn.onceID, dynKey), dyn.once, dyn.once)
		return e.renderDynamicAsyncReply(dyn, evaluator)
	}
	opID := "async:" + mapping.Protocol + ":" + mapping.Pattern
	return e.renderMessageSpecsResult(mapping.Messages, mapping.Prefix, opID, in, mapping)
}

// asyncPickContext builds the example.picked correlation context for an
// AsyncAPI reply/completion selection.
func asyncPickContext(mapping *RouteMapping, in InboundMessage) pickContext {
	return pickContext{
		mapping:      mapping,
		exchange:     in.Exchange,
		connectionID: in.ConnectionID,
		channel:      in.ConnectionChannel,
	}
}

// renderDynamicAsyncReply renders a selected dynamic async example at match
// time, returning a fresh body/header map and its delay (design D3/D6).
func (e *exampleEngine) renderDynamicAsyncReply(dyn *dynamicExample, evaluator runtime.Evaluator) (ReplyResult, error) {
	body, err := e.evaluateValue(dyn.response.body, evaluator)
	if err != nil {
		return ReplyResult{}, err
	}
	jsonBody, err := json.Marshal(body)
	if err != nil {
		return ReplyResult{}, err
	}
	headers := e.renderHeadersFresh(dyn.response.headers, evaluator)
	return ReplyResult{
		Produced:   true,
		Payload:    jsonBody,
		StatusCode: dyn.response.code,
		Headers:    headers,
		DelayMs:    effectiveDelayMs(e.globalDelay, dyn.delay, dyn.hasDelay),
		Drop:       dyn.drop,
	}, nil
}

// renderHeadersFresh renders header templates into a new map per match so the
// stored example is never mutated or leaked between requests (RS.MAPI.81).
func (e *exampleEngine) renderHeadersFresh(headers map[string]string, evaluator runtime.Evaluator) map[string]string {
	if headers == nil {
		return nil
	}
	out := make(map[string]string, len(headers))
	for k, v := range headers {
		resolved, err := e.evaluateExpressionInString(v, evaluator)
		if err != nil {
			out[k] = v
			continue
		}
		out[k] = resolved
	}
	return out
}

// renderStaticExampleHeaders renders a static spec example's declared headers
// at match time into a fresh map (RS.EXT.48, RS.ATM.14).
func (e *exampleEngine) renderStaticExampleHeaders(example *MessageExampleView, evaluator runtime.Evaluator) map[string]string {
	headersMap, ok := extensions.ValueHeaders(example)
	if !ok || len(headersMap) == 0 {
		return nil
	}
	out := make(map[string]string, len(headersMap))
	for k, val := range headersMap {
		if str, ok := e.resolveHeaderValue(val, evaluator); ok {
			out[k] = str
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// newAsyncEvaluator builds an evaluator for an async exchange with the
// protocol-relevant data sources.
func (e *exampleEngine) newAsyncEvaluator(mapping *RouteMapping, in InboundMessage) runtime.Evaluator {
	return e.newAsyncEvaluatorForPrefix(mapping.Prefix, in)
}

func (e *exampleEngine) newAsyncEvaluatorForPrefix(prefix string, in InboundMessage) runtime.Evaluator {
	eval := runtime.NewEvaluator()
	eval.AddSource(runtime.SourceRequest, e.asyncRequestSource(in))
	eval.AddSource(runtime.SourceMessage, &runtime.MessageSource{Payload: jsonPayload(in.Payload), Headers: in.Headers})
	eval.AddSource(runtime.SourceChannel, &runtime.ChannelSource{Params: in.PathParams})
	eval.AddSource(runtime.SourceState, e.NewStateSource(prefix))
	eval.AddSource(runtime.SourceEnv, e.NewEnvSource())
	if conn := inboundConnectionSource(in); conn != nil {
		eval.AddSource(runtime.SourceConnection, conn)
	}
	return eval
}

// inboundConnectionSource builds the reply-path connection source when the
// transport has a persistent connection (WS/SignalR). HTTP exposes none
// (design D2/D11).
func inboundConnectionSource(in InboundMessage) *runtime.ConnectionSource {
	if in.Protocol != asyncapi.ProtocolWS && in.Protocol != asyncapi.ProtocolSignalR {
		return nil
	}
	return &runtime.ConnectionSource{
		ID:      in.ConnectionID,
		Channel: in.ConnectionChannel,
		Query:   in.ConnectionQuery,
		Headers: in.ConnectionHeaders,
		Path:    in.ConnectionPath,
	}
}

// renderMessageSpecsResult selects and renders the first static spec example,
// returning its reply result including match-time delay (design D5).
//
//nolint:gocyclo // static/dynamic example selection and reply render branches
func (e *exampleEngine) renderMessageSpecsResult(messages []*loader.MessageSpec, prefix, opID string, in InboundMessage, mappings ...*RouteMapping) (ReplyResult, error) {
	evaluator := e.newAsyncEvaluatorForPrefix(prefix, in)
	var mapping *RouteMapping
	if len(mappings) > 0 {
		mapping = mappings[0]
	}
	pick := asyncPickContext(mapping, in)
	if pick.channel == "" && mapping != nil && mapping.Protocol != "" {
		pick.channel = mapping.Path
	}
	if mapping == nil {
		pick.channel = cmp.Or(pick.channel, in.ResolvedPath)
		pick.mapping = &RouteMapping{Protocol: in.Protocol, Path: cmp.Or(in.ConnectionChannel, in.ResolvedPath)}
	}

	for _, msg := range messages {
		example, _ := e.selectAsyncExampleWithPick(msg, evaluator, opID, pick)
		if example == nil {
			continue
		}
		if stateMap, ok := extensions.ValueSetState(example); ok {
			e.ApplySetState(stateMap, evaluator, prefix)
		}
		body, err := e.RenderAsyncPayload(example, evaluator)
		if err != nil {
			return ReplyResult{}, err
		}
		delay, hasDelay, delayErr := extensions.ValueDelay(example)
		if delayErr != nil {
			return ReplyResult{}, delayErr
		}
		drop, _, dropErr := extensions.ValueDrop(example)
		if dropErr != nil {
			return ReplyResult{}, dropErr
		}
		headers := e.renderStaticExampleHeaders(example, evaluator)
		return ReplyResult{
			Produced: true,
			Payload:  body,
			Headers:  headers,
			DelayMs:  effectiveDelayMs(e.globalDelay, delay, hasDelay),
			Drop:     drop,
		}, nil
	}
	return ReplyResult{Produced: false}, nil
}

// renderMessageSpecs renders the first selectable example across the given
// message specs using the shared selection pipeline (design D5). The evaluator
// exposes {$request.*}, {$message.*}, {$channel.*}, {$state.*}, {$env.*} and
// (for WS/SignalR) {$connection.*}.
func (e *exampleEngine) RenderMessageSpecs(messages []*loader.MessageSpec, prefix, opID string, in InboundMessage) (int, []byte, error) {
	res, err := e.renderMessageSpecsResult(messages, prefix, opID, in)
	if err != nil {
		return 0, nil, err
	}
	if !res.Produced {
		return 0, nil, nil
	}
	return 1, res.Payload, nil
}

// asyncRequestSource adapts an InboundMessage to a runtime data source.
func (e *exampleEngine) asyncRequestSource(in InboundMessage) *runtime.RequestSource {
	headers := make(map[string][]string, len(in.Headers))
	for k, v := range in.Headers {
		headers[strings.ToLower(k)] = []string{v}
	}
	return &runtime.RequestSource{
		PathParams:  in.PathParams,
		QueryParams: in.QueryParams,
		Headers:     headers,
		Body:        asyncRequestBody(in),
		Cookies:     in.Cookies,
	}
}

// asyncRequestBody parses an AsyncAPI inbound request body for the request
// context: form-urlencoded bodies decode into named fields, other bodies use
// the JSON parser with its raw-string fallback.
func asyncRequestBody(in InboundMessage) any {
	if isFormURLEncoded(in.Headers["content-type"]) {
		if values := parseFormValues(in.Payload); values != nil {
			return values
		}
	}
	return jsonPayload(in.Payload)
}

// selectAsyncExample selects a message example using the x-mock-* semantics
// (skip, once, params-match) shared with the OpenAPI pipeline. The branches
// cover the selection predicates; they are inherent to the semantics.
func (e *exampleEngine) SelectAsyncExample(message *loader.MessageSpec, evaluator runtime.Evaluator, opID string) (*MessageExampleView, string) {
	return e.selectAsyncExampleWithPick(message, evaluator, opID, pickContext{})
}

//nolint:gocyclo // selection predicate matrix (skip/once/match)
func (e *exampleEngine) selectAsyncExampleWithPick(message *loader.MessageSpec, evaluator runtime.Evaluator, opID string, pick pickContext) (*MessageExampleView, string) {
	if message == nil {
		return nil, ""
	}
	indices := make([]int, 0, len(message.Examples))
	for i := range message.Examples {
		indices = append(indices, i)
	}
	slices.Sort(indices)

	for _, idx := range indices {
		example := message.Examples[idx]
		exampleKey := idxName(message.Name, idx)
		if example == nil {
			continue
		}
		view := &MessageExampleView{spec: example}
		if extensions.ValueSkip(view) {
			continue
		}
		once := extensions.ValueOnce(view)
		onceID := opID + ":" + exampleKey
		if once && e.registry.isOnceUsed(onceID) {
			continue
		}
		if match, ok := extensions.ValueMatch(view); ok {
			matched, err := extensions.EvaluateParamsMatch(extensions.ParamsMatch(match), evaluator, e.verbose)
			if err != nil || !matched {
				continue
			}
		}
		if once && !e.registry.consumeOnce(onceID) {
			continue
		}
		e.emitPicked(pick, onceID, once, once)
		return view, exampleKey
	}
	return nil, ""
}

// renderAsyncPayload evaluates runtime expressions in a message example's
// payload and returns the JSON bytes.
func (e *exampleEngine) RenderAsyncPayload(example *MessageExampleView, evaluator runtime.Evaluator) ([]byte, error) {
	payload := example.Payload()
	if payload == nil {
		payload = map[string]any{}
	}
	resolved, err := e.evaluateValue(payload, evaluator)
	if err != nil {
		return nil, fmt.Errorf("failed to evaluate message payload: %w", err)
	}
	if e.verbose {
		slog.Debug("Rendered AsyncAPI message payload", "payload", resolved)
	}
	return json.Marshal(resolved)
}

// exchangeMeta carries selection-time delay/drop metadata to history without
// delaying record creation (design D8).
type exchangeMeta struct {
	Delay int
	Drop  extensions.DropMode
}

// recordAsyncExchange records an AsyncAPI message exchange in the request
// history store (RS.ATM.15). A dropped exchange records status 0 and no body.
func (e *exampleEngine) recordAsyncExchange(in InboundMessage, address string, status int, responseBody []byte, metas ...exchangeMeta) {
	headers := make(http.Header, len(in.Headers))
	for k, v := range in.Headers {
		headers.Set(k, v)
	}
	protocol := in.Protocol
	if protocol == "" {
		protocol = asyncapi.ProtocolHTTP
	}
	resolvedPath := in.ResolvedPath
	if resolvedPath == "" {
		resolvedPath = address
	}
	delayMs := 0
	if len(metas) > 0 {
		meta := metas[0]
		delayMs = meta.Delay
		if meta.Drop != extensions.DropNone {
			status = 0
			responseBody = nil
		}
	}
	now := time.Now()
	recordID := fmt.Sprintf("%d", now.UnixNano())
	var seq uint64
	if in.Exchange != nil {
		recordID = in.Exchange.RequestID
		seq = in.Exchange.AcceptedSeq
		if !in.Exchange.AcceptedAt.IsZero() {
			now = in.Exchange.AcceptedAt
		}
	}
	record := RequestRecord{
		ID:           recordID,
		Seq:          seq,
		Timestamp:    now,
		Method:       "async",
		Path:         address,
		Protocol:     protocol,
		Direction:    "in",
		ResolvedPath: resolvedPath,
		Query:        "",
		Headers:      headers,
		Body:         in.Payload,
		Delay:        delayMs,
		Response: &ResponseRecord{
			StatusCode: status,
			Headers:    http.Header{},
			Body:       responseBody,
			Duration:   0,
		},
	}
	e.historyStore.Add(record)
}

// recordOutbound records a server-initiated push delivered to a consumer
// transport with direction="out" (RS.ATM.20).
func (e *exampleEngine) recordOutbound(protocol, address string, payload []byte, delays ...int) {
	delayMs := 0
	if len(delays) > 0 {
		delayMs = delays[0]
	}
	now := time.Now()
	var seq uint64
	if e.seqAllocator != nil {
		seq = e.seqAllocator()
	}
	e.historyStore.Add(RequestRecord{
		ID:           fmt.Sprintf("%d", now.UnixNano()),
		Seq:          seq,
		Timestamp:    now,
		Method:       "async",
		Path:         address,
		Protocol:     protocol,
		Direction:    "out",
		ResolvedPath: address,
		Headers:      http.Header{},
		Body:         payload,
		Delay:        delayMs,
	})
}

// newStateSource builds a runtime state source for a schema namespace.
func (e *exampleEngine) NewStateSource(prefix string) *runtime.StateSource {
	data := e.stateStore.GetNamespace(prefix)
	if data == nil {
		data = make(map[string]any)
	}
	return &runtime.StateSource{Data: data}
}

// newEnvSource builds a runtime environment-variable source.
func (e *exampleEngine) NewEnvSource() *runtime.EnvSource {
	env := make(map[string]string)
	for _, item := range os.Environ() {
		if key, val, found := strings.Cut(item, "="); found {
			env[key] = val
		}
	}
	return &runtime.EnvSource{Env: env}
}
