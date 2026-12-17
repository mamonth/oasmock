package server

import (
	"cmp"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/mamonth/oasmock/internal/asyncapi"
	"github.com/mamonth/oasmock/internal/extensions"
	"github.com/mamonth/oasmock/internal/runtime"
)

// exampleEngine is the shared example-selection and templating core for both
// the OpenAPI and AsyncAPI pipelines. It owns runtime-expression evaluation,
// x-mock-* extension handling, state mutation and async message rendering.
// The event/hub/management subsystems depend on it through narrow interfaces
// instead of on the whole Server.
type exampleEngine struct {
	verbose      bool
	stateStore   StateStore
	historyStore HistoryStore
	registry     *exampleRegistry
	globalDelay  time.Duration
	// onExamplePicked publishes example.picked selections (RS.AMG.42-43).
	onExamplePicked func(examplePick)
	// seqAllocator draws from the global live-event sequence for history
	// records that do not originate from an accepted exchange (RS.MAPI.106).
	seqAllocator func() uint64
}

// pickContext carries the route and correlation context of an example
// selection so example.picked is emitted with public identity and request
// correlation (RS.AMG.42).
type pickContext struct {
	mapping      *RouteMapping
	exchange     *exchangeContext
	connectionID string
	channel      string
}

// emitPicked publishes one example.picked event for a selected example.
func (e *exampleEngine) emitPicked(pick pickContext, exampleID string, once, consumed bool) {
	if e.onExamplePicked == nil || exampleID == "" {
		return
	}
	route := ""
	channel := pick.channel
	protocol := ""
	if pick.mapping != nil {
		route = cmp.Or(pick.mapping.Pattern, pick.mapping.Path)
		if pick.mapping.Protocol != "" {
			protocol = pick.mapping.Protocol
			if channel == "" {
				channel = pick.mapping.Path
			}
		} else {
			protocol = asyncapi.ProtocolHTTP
		}
	}
	event := examplePick{
		ExampleID:    exampleID,
		Route:        route,
		Channel:      channel,
		Protocol:     protocol,
		Once:         once,
		Consumed:     consumed,
		ConnectionID: pick.connectionID,
		Exchange:     pick.exchange,
	}
	if pick.exchange != nil {
		event.RequestID = pick.exchange.RequestID
		if event.ConnectionID == "" {
			event.ConnectionID = pick.exchange.ConnectionID
		}
	}
	e.onExamplePicked(event)
}

func newExampleEngine(config Config, deps Dependencies, registry *exampleRegistry) *exampleEngine {
	return &exampleEngine{
		verbose:      config.Verbose,
		stateStore:   deps.StateStore,
		historyStore: deps.HistoryStore,
		registry:     registry,
		globalDelay:  config.Delay,
	}
}

// ---------------------------------------------------------------------------
// OpenAPI example selection & response generation
// ---------------------------------------------------------------------------

func (e *exampleEngine) selectResponse(mapping *RouteMapping, eval runtime.Evaluator) (string, *openapi3.Response) {
	if mapping.Responses == nil {
		return "", nil
	}
	respMap := mapping.Responses.Map()
	if len(respMap) == 0 {
		return "", nil
	}
	// Collect and sort keys for deterministic selection
	keys := make([]string, 0, len(respMap))
	for code := range respMap {
		keys = append(keys, code)
	}
	// Sort keys with a declarative total order: numeric status codes ascending,
	// then "default" last, then any non-numeric key lexically.
	slices.SortFunc(keys, responseOrder)
	// Iterate sorted keys
	for _, code := range keys {
		resp := respMap[code]
		if resp != nil && resp.Value != nil {
			return code, resp.Value
		}
	}
	return "", nil
}

// responseOrder is a pure total order over response-status keys: numeric codes
// ascending, then non-numeric keys lexically, with "default" last so the mock
// prefers explicit statuses over the catch-all when one is declared.
func responseOrder(a, b string) int {
	aInt, aErr := strconv.Atoi(a)
	bInt, bErr := strconv.Atoi(b)
	switch {
	case aErr == nil && bErr == nil:
		return cmp.Compare(aInt, bInt)
	case aErr == nil:
		return -1 // numeric before non-numeric
	case bErr == nil:
		return 1
	case a == "default" && b == "default":
		return 0
	case a == "default":
		return 1 // default last
	case b == "default":
		return -1
	default:
		return strings.Compare(a, b)
	}
}

func (e *exampleEngine) selectMediaType(response *openapi3.Response) (string, *openapi3.MediaType, error) {
	if response.Content == nil {
		return "", nil, fmt.Errorf("no media type defined for response")
	}
	// Collect keys for deterministic selection
	keys := make([]string, 0, len(response.Content))
	for mt := range response.Content {
		keys = append(keys, mt)
	}
	if len(keys) == 0 {
		return "", nil, fmt.Errorf("no media type defined for response")
	}
	slices.Sort(keys)
	// Select first media type after sorting
	mt := keys[0]
	obj := response.Content[mt]
	return mt, obj, nil
}

func (e *exampleEngine) generateResponse(example *openapi3.Example, dynExample *dynamicExample, eval runtime.Evaluator, currentStatusCode string) (body []byte, headers map[string]string, statusCode string, err error) {
	if example != nil {
		body, err = e.evaluateExample(example, eval)
		if err != nil {
			return nil, nil, "", fmt.Errorf("failed to evaluate example: %w", err)
		}
		headers = e.evaluateHeaders(example, eval)
		statusCode = currentStatusCode
		return
	}
	// dynExample != nil
	resolvedBody, err := e.evaluateValue(dynExample.response.body, eval)
	if err != nil {
		return nil, nil, "", fmt.Errorf("failed to evaluate dynamic example body: %w", err)
	}
	body, err = json.Marshal(resolvedBody)
	if err != nil {
		return nil, nil, "", fmt.Errorf("failed to marshal response body: %w", err)
	}
	// Render header templates into a fresh map per match; the stored example
	// must never be mutated or leaked across requests (RS.MAPI.81).
	headers = make(map[string]string, len(dynExample.response.headers))
	for k, v := range dynExample.response.headers {
		resolved, err := e.evaluateExpressionInString(v, eval)
		if err != nil {
			headers[k] = v
			continue
		}
		headers[k] = resolved
	}
	statusCode = strconv.Itoa(dynExample.response.code)
	return
}

func (e *exampleEngine) selectExampleWithPick(mediaType *openapi3.MediaType, eval runtime.Evaluator, opID string, pick pickContext) (*openapi3.Example, string) {
	if mediaType.Examples == nil {
		return nil, ""
	}
	keys := slices.Collect(maps.Keys(mediaType.Examples))
	slices.Sort(keys)
	withParamsMatch, withoutParamsMatch := e.categorizeExamples(mediaType.Examples, keys, eval, opID)

	// First, try examples with params-match
	if ex, k := e.selectFromBucket(withParamsMatch, keys, eval, opID, true, pick); ex != nil {
		return ex, k
	}
	// No matched params-match examples, try those without params-match
	return e.selectFromBucket(withoutParamsMatch, keys, eval, opID, false, pick)
}

// selectFromBucket returns the first example of a bucket (in key order) that
// passes the optional params-match evaluation, marking x-mock-once examples as
// used. It returns nil when none matches.
func (e *exampleEngine) selectFromBucket(bucket map[string]*openapi3.Example, keys []string, eval runtime.Evaluator, opID string, requireMatch bool, pick pickContext) (*openapi3.Example, string) {
	for _, k := range keys {
		ex, ok := bucket[k]
		if !ok {
			continue
		}
		if requireMatch {
			pm, _ := extensions.ExtractParamsMatch(ex)
			matched, err := extensions.EvaluateParamsMatch(pm, eval, e.verbose)
			if err != nil {
				if e.verbose {
					slog.Debug("Error evaluating params-match", "example", k, "error", err)
				}
				continue
			}
			if !matched {
				continue
			}
		}
		once := extensions.ExtractOnce(ex)
		if once {
			if !e.registry.consumeOnce(opID + ":" + k) {
				continue
			}
			if e.verbose {
				slog.Debug("Marked example as used (x-mock-once)", "example", k)
			}
		}
		e.emitPicked(pick, opID+":"+k, once, once)
		return ex, k
	}
	return nil, ""
}

func (e *exampleEngine) applyExtensions(example *openapi3.Example, eval runtime.Evaluator, prefix string) {
	// Apply x-mock-set-state
	if stateMap, ok := extensions.ExtractSetState(example); ok {
		e.ApplySetState(stateMap, eval, prefix)
	}
	// x-mock-headers handled separately in evaluateHeaders
	// x-mock-once is handled in selectExample
}

func (e *exampleEngine) shouldSkipExample(ex *openapi3.Example, exampleKey, opID string) bool {
	if extensions.ExtractSkip(ex) {
		if e.verbose {
			slog.Debug("Example skipped via x-mock-skip", "example", exampleKey)
		}
		return true
	}
	if extensions.ExtractOnce(ex) {
		exampleID := opID + ":" + exampleKey
		if e.registry.isOnceUsed(exampleID) {
			if e.verbose {
				slog.Debug("Example skipped via x-mock-once (already used)", "example", exampleKey)
			}
			return true
		}
	}
	return false
}

func (e *exampleEngine) categorizeExamples(examples openapi3.Examples, keys []string, eval runtime.Evaluator, opID string) (withParamsMatch, withoutParamsMatch map[string]*openapi3.Example) {
	withParamsMatch = make(map[string]*openapi3.Example)
	withoutParamsMatch = make(map[string]*openapi3.Example)
	for _, k := range keys {
		exRef := examples[k]
		if exRef == nil || exRef.Value == nil {
			continue
		}
		ex := exRef.Value
		if e.shouldSkipExample(ex, k, opID) {
			continue
		}
		if _, ok := extensions.ExtractParamsMatch(ex); ok {
			withParamsMatch[k] = ex
		} else {
			withoutParamsMatch[k] = ex
		}
	}
	return
}

func (e *exampleEngine) evaluateExample(example *openapi3.Example, eval runtime.Evaluator) ([]byte, error) {
	if example.Value == nil {
		return []byte{}, nil
	}
	// Evaluate runtime expressions in the value
	resolved, err := e.evaluateValue(example.Value, eval)
	if err != nil {
		return nil, err
	}
	// Convert to JSON
	return json.Marshal(resolved)
}

func (e *exampleEngine) evaluateHeaders(example *openapi3.Example, eval runtime.Evaluator) map[string]string {
	headers := make(map[string]string)

	if headersMap, ok := extensions.ExtractHeaders(example); ok {
		for key, val := range headersMap {
			if str, ok := e.resolveHeaderValue(val, eval); ok {
				headers[key] = str
			}
		}
	}

	return headers
}

func (e *exampleEngine) resolveHeaderValue(val any, eval runtime.Evaluator) (string, bool) {
	switch v := val.(type) {
	case string:
		return e.resolveStringHeader(v, eval)
	case []any:
		// Multiple header values - join with comma (except for Set-Cookie
		// which should be separate headers). For simplicity, just take the
		// first value for now.
		return e.resolveSliceHeader(v, eval)
	default:
		// Try to evaluate as runtime expression
		resolved, err := e.evaluateValue(val, eval)
		if err == nil {
			if str, ok := resolved.(string); ok {
				return str, true
			}
		}
	}
	return "", false
}

// resolveStringHeader evaluates a single header value, marshal-hing non-string
// results to JSON text.
func (e *exampleEngine) resolveStringHeader(v string, eval runtime.Evaluator) (string, bool) {
	resolved, err := e.evaluateValue(v, eval)
	if err != nil {
		if e.verbose {
			slog.Debug("Failed to evaluate header value", "headerValue", v, "error", err)
		}
		return "", false
	}
	if str, ok := resolved.(string); ok {
		return str, true
	}
	// Convert to JSON string
	b, err := json.Marshal(resolved)
	if err != nil {
		return "", false
	}
	return string(b), true
}

// resolveSliceHeader evaluates the first header value of a multi-value list.
func (e *exampleEngine) resolveSliceHeader(v []any, eval runtime.Evaluator) (string, bool) {
	if len(v) == 0 {
		return "", false
	}
	if first, ok := v[0].(string); ok {
		resolved, err := e.evaluateValue(first, eval)
		if err == nil {
			if str, ok := resolved.(string); ok {
				return str, true
			}
		}
	}
	return "", false
}

// selectDynamicExampleWithPick selects a dynamic OpenAPI example and emits
// example.picked after the registry lock is released (RS.AMG.42, RS.AMG.43).
func (e *exampleEngine) selectDynamicExampleWithPick(mapping *RouteMapping, eval runtime.Evaluator, pick pickContext) (*dynamicExample, string) {
	ex, key := e.registry.selectDynamic(dynamicExampleKey(mapping), eval)
	if ex == nil {
		return nil, key
	}
	exampleID := cmp.Or(ex.onceID, key)
	e.emitPicked(pick, exampleID, ex.once, ex.once)
	return ex, key
}
