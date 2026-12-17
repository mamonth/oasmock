package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mamonth/oasmock/internal/asyncapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

/*
Scenario: Plural multi-value stream filters parse comma-separated and repeated keys
Given a stream query with plural multi-value filters using both commas and repeated keys
When parseStreamFilters runs
Then values within a parameter are collected and body/query field filters retain their fields

Related spec scenarios: RS.AMG.48
*/
func TestParseStreamFilters_PluralMultiValue(t *testing.T) {
	t.Parallel()

	req := httptest.NewRequest(http.MethodGet, "/_mock/stream?types=request.accepted,response.sent&types=consumer.*&methods=POST&methods=GET&paths=/orders&paths=/users&path_globs=/orders/*&path_prefixes=/ord&protocols=http&protocols=ws&response_codes=200,500&body.kind=retry&body.kind=other&query.flag=1&query.flag=2", nil)
	f, err := parseStreamFilters(req)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"request.accepted", "response.sent", "consumer.*"}, f.types)
	assert.ElementsMatch(t, []string{"POST", "GET"}, f.methods)
	assert.ElementsMatch(t, []string{"/orders", "/users"}, f.paths)
	assert.ElementsMatch(t, []string{"/orders/*"}, f.pathGlobs)
	assert.ElementsMatch(t, []string{"/ord"}, f.pathPrefixes)
	assert.ElementsMatch(t, []string{"http", "ws"}, f.protocols)
	assert.Equal(t, []int{200, 500}, f.responseCodes)
	assert.ElementsMatch(t, []string{"retry", "other"}, f.bodyFields["kind"])
	assert.ElementsMatch(t, []string{"1", "2"}, f.queryFields["flag"])
}

/*
Scenario: Invalid stream filter values are rejected before upgrade
Given stream query strings with unknown protocols or non-integer response codes
When parseStreamFilters runs
Then it returns an error, and the management stream handler answers HTTP 400 for upgrade requests while non-upgrade requests still answer 405

Related spec scenarios: RS.AMG.50, RS.AMG.28
*/
func TestStreamFilters_InvalidValuesRejectedBeforeUpgrade(t *testing.T) {
	t.Parallel()

	invalid := []string{
		"/_mock/stream?protocols=bogus",
		"/_mock/stream?protocols=http,bogus",
		"/_mock/stream?response_codes=abc",
		"/_mock/stream?response_codes=200,oops",
	}
	for _, target := range invalid {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		_, err := parseStreamFilters(req)
		assert.Error(t, err, target)
	}

	srv := newPushServer(t)
	upgradeReq := httptest.NewRequest(http.MethodGet, "/_mock/stream?protocols=bogus", nil)
	upgradeReq.Header.Set("Connection", "Upgrade")
	upgradeReq.Header.Set("Upgrade", "websocket")
	rec := httptest.NewRecorder()
	srv.handleManageStream(rec, upgradeReq)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	nonUpgrade := httptest.NewRequest(http.MethodGet, "/_mock/stream?protocols=bogus", nil)
	rec = httptest.NewRecorder()
	srv.handleManageStream(rec, nonUpgrade)
	assert.Equal(t, http.StatusMethodNotAllowed, rec.Code)
}

/*
Scenario: Multi-value filters combine by OR within and AND across filters
Given request-context envelopes and plural filters
When filterMatches evaluates each envelope
Then values inside one filter are ORed while different filters are ANDed

Related spec scenarios: RS.AMG.48, RS.AMG.51
*/
func TestFilterMatches_MultiValueORWithinANDAcross(t *testing.T) {
	t.Parallel()

	ex := &exchangeContext{record: RequestRecord{
		Method:       "POST",
		Path:         "/orders/{id}",
		ResolvedPath: "/orders/42",
		Protocol:     "http",
		Query:        "kind=retry&flag=1",
		Headers:      http.Header{"Content-Type": []string{"application/json"}},
		Body:         []byte(`{"kind":"retry","nested":{"id":7}}`),
	}}
	accepted := manageEnvelope{Type: "request", Request: &manageRequestEnvelope{Action: "accepted"}, exchange: ex}

	filter := streamFilter{
		methods:    []string{"GET", "POST"},
		paths:      []string{"/users", "/orders/42"},
		protocols:  []string{"ws", "http"},
		bodyFields: map[string][]string{"kind": {"other", "retry"}, "nested.id": {"7"}},
		queryFields: map[string][]string{
			"flag": {"2", "1"},
		},
	}
	assert.True(t, filterMatches(filter, accepted))

	filter.methods = []string{"GET", "DELETE"}
	assert.False(t, filterMatches(filter, accepted), "AND across filters must reject a non-matching method")
}

/*
Scenario: Types filter selects canonical event names and glob families
Given envelopes of every domain type and legacy events/channels filters
When filterMatches evaluates canonical type selection and globs
Then types matches type.action/type names and globs while legacy filters retain their behavior

Related spec scenarios: RS.AMG.49, RS.AMG.23
*/
func TestFilterMatches_TypesCanonicalAndLegacyFilters(t *testing.T) {
	t.Parallel()

	consumer := manageEnvelope{Type: "consumer", Consumer: &manageConsumerEnvelope{Action: "connected", Channel: "/alerts", Protocol: asyncapi.ProtocolWS}}
	schedule := manageEnvelope{Type: "schedule", Schedule: &manageScheduleEnvelope{Action: "started", Channel: "/alerts"}}
	request := manageEnvelope{Type: "request", Request: &manageRequestEnvelope{Action: "accepted"}}
	response := manageEnvelope{Type: "response", Response: &manageResponseEnvelope{Action: "sent", StatusCode: 200}}
	example := manageEnvelope{Type: "example", Example: &manageExampleEnvelope{Action: "picked", Channel: "/alerts"}}
	event := manageEnvelope{Type: "event", Event: &manageEventEnvelope{Name: "levelUp"}}
	push := manageEnvelope{Type: "push", Push: &managePushEnvelope{Channel: "/alerts"}}

	consumerGlob := streamFilter{types: []string{"consumer.*"}}
	assert.True(t, filterMatches(consumerGlob, consumer))
	assert.False(t, filterMatches(consumerGlob, schedule))
	assert.False(t, filterMatches(consumerGlob, request))

	exact := streamFilter{types: []string{"request.accepted", "response.sent"}}
	assert.True(t, filterMatches(exact, request))
	assert.True(t, filterMatches(exact, response))
	assert.False(t, filterMatches(exact, example))

	legacy := streamFilter{events: []string{"levelUp"}, channels: []string{"/alerts"}}
	assert.True(t, filterMatches(legacy, event))
	assert.True(t, filterMatches(legacy, push))
	assert.True(t, filterMatches(legacy, consumer))
	assert.True(t, filterMatches(legacy, schedule))
	legacy.events = []string{"other"}
	assert.False(t, filterMatches(legacy, event), "events filter still gates event envelopes")
	legacy.events = nil
	legacy.channels = []string{"/other"}
	assert.False(t, filterMatches(legacy, push), "channels filter still gates channel envelopes")
}

/*
Scenario: Request filters gate later phases via captured context and response codes gate only responses
Given request, response, and example envelopes with and without an exchange context
When filterMatches evaluates request filters and response_codes
Then request filters apply to accepted/response/request-correlated example, inapplicable fields never exclude, and response_codes only gates responses

Related spec scenarios: RS.AMG.51, RS.AMG.52, RS.AMG.41
*/
func TestFilterMatches_RequestContextApplicability(t *testing.T) {
	t.Parallel()

	ex := &exchangeContext{record: RequestRecord{
		Method:       "POST",
		Path:         "/orders",
		ResolvedPath: "/orders",
		Protocol:     "http",
		Query:        "v=1",
		Headers:      http.Header{"Content-Type": []string{"application/json"}},
		Body:         []byte(`{"kind":"retry"}`),
	}}
	accepted := manageEnvelope{Type: "request", Request: &manageRequestEnvelope{Action: "accepted"}, exchange: ex}
	sent500 := manageEnvelope{Type: "response", Response: &manageResponseEnvelope{Action: "sent", StatusCode: 500}, exchange: ex}
	sent200 := manageEnvelope{Type: "response", Response: &manageResponseEnvelope{Action: "sent", StatusCode: 200}, exchange: ex}
	picked := manageEnvelope{Type: "example", Example: &manageExampleEnvelope{Action: "picked", Protocol: "http"}, exchange: ex}
	standalone := manageEnvelope{Type: "example", Example: &manageExampleEnvelope{Action: "picked", Protocol: "ws"}}
	consumer := manageEnvelope{Type: "consumer", Consumer: &manageConsumerEnvelope{Action: "connected", Protocol: "ws"}}

	requestFilter := streamFilter{
		methods:    []string{"POST"},
		paths:      []string{"/orders"},
		bodyFields: map[string][]string{"kind": {"retry"}},
		queryFields: map[string][]string{
			"v": {"1"},
		},
	}
	assert.True(t, filterMatches(requestFilter, accepted))
	assert.True(t, filterMatches(requestFilter, sent500))
	assert.True(t, filterMatches(requestFilter, picked))
	assert.True(t, filterMatches(requestFilter, standalone), "inapplicable request filters must not exclude a standalone example")
	assert.True(t, filterMatches(requestFilter, consumer), "inapplicable request filters must not exclude consumer envelopes")
	assert.True(t, filterMatches(streamFilter{protocols: []string{"http"}}, accepted))
	assert.False(t, filterMatches(streamFilter{protocols: []string{"ws"}}, accepted))
	assert.False(t, filterMatches(streamFilter{protocols: []string{"ws"}}, sent500))
	assert.False(t, filterMatches(streamFilter{protocols: []string{"ws"}}, picked))

	codeFilter := streamFilter{responseCodes: []int{500}}
	assert.True(t, filterMatches(codeFilter, accepted), "response_codes must not suppress request.accepted")
	assert.True(t, filterMatches(codeFilter, sent500))
	assert.False(t, filterMatches(codeFilter, sent200))

	pathGlob := streamFilter{pathGlobs: []string{"/ord*"}, pathPrefixes: []string{"/or"}}
	assert.True(t, filterMatches(pathGlob, receivedWithPath(ex, "/orders/9")))

	nonMatching := streamFilter{methods: []string{"GET"}}
	assert.False(t, filterMatches(nonMatching, accepted))
	assert.False(t, filterMatches(nonMatching, sent500))
	assert.False(t, filterMatches(nonMatching, picked))

	protocolFilter := streamFilter{protocols: []string{"http"}}
	assert.False(t, filterMatches(protocolFilter, consumer))
	protocolFilter.protocols = []string{"ws"}
	assert.True(t, filterMatches(protocolFilter, consumer))
}

func receivedWithPath(ex *exchangeContext, resolved string) manageEnvelope {
	copyEx := *ex
	copyEx.record.ResolvedPath = resolved
	return manageEnvelope{Type: "response", Response: &manageResponseEnvelope{Action: "sent", StatusCode: 200}, exchange: &copyEx}
}
