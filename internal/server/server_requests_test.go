package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/mamonth/oasmock/internal/history"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// historyRecord builds a RequestRecord fixture for filter/order tests.
func historyRecord(seq uint64, path, method, protocol string, ts int64, body string, respCode int) RequestRecord {
	rec := RequestRecord{
		Seq:          seq,
		Timestamp:    time.UnixMilli(ts),
		Method:       method,
		Path:         path,
		Protocol:     protocol,
		Direction:    "in",
		ResolvedPath: path,
		Headers:      http.Header{},
	}
	if body != "" {
		rec.Body = []byte(body)
	}
	if respCode != 0 {
		rec.Response = &ResponseRecord{StatusCode: respCode}
	}
	return rec
}

// executeHistoryQuery applies the full parse -> filter -> sort -> page pipeline.
func executeHistoryQuery(t *testing.T, records []RequestRecord, rawQuery string) ([]RequestRecord, error) {
	t.Helper()
	values, err := url.ParseQuery(rawQuery)
	require.NoError(t, err)
	query, err := parseRequestQuery(values)
	if err != nil {
		return nil, err
	}
	filtered := filterRecords(records, query.predicates)
	sortRecords(filtered, query.order)
	return paginateRecords(filtered, query.offset, query.limit), nil
}

/*
Scenario: Filtering history by a resolved-path glob
Given records on multi-segment resolved paths
When a path_glob whose '*' crosses '/' is applied
Then only the matching resolved paths are returned

Related spec scenarios: RS.MAPI.55
*/
func TestRequestHistory_PathGlob(t *testing.T) {
	t.Parallel()

	records := []RequestRecord{
		historyRecord(1, "/accounts/alice/orders", "GET", "http", 1000, "", 200),
		historyRecord(2, "/accounts/alice/orders/42", "GET", "http", 1000, "", 200),
		historyRecord(3, "/accounts/bob/payments/orders/42", "GET", "http", 1000, "", 200),
	}

	got, err := executeHistoryQuery(t, records, "order=asc&path_glob=/accounts/*/orders/42")
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, uint64(2), got[0].Seq)
	assert.Equal(t, uint64(3), got[1].Seq)
}

/*
Scenario: Filtering history by a resolved path prefix
Given records with distinct resolved paths
When path_prefix is applied
Then only records whose resolved path starts with the prefix are returned

Related spec scenarios: RS.MAPI.43
*/
func TestRequestHistory_PathPrefix(t *testing.T) {
	t.Parallel()

	records := []RequestRecord{
		historyRecord(1, "/api/users", "GET", "http", 1000, "", 200),
		historyRecord(2, "/api/orders", "GET", "http", 1000, "", 200),
		historyRecord(3, "/health", "GET", "http", 1000, "", 200),
	}

	got, err := executeHistoryQuery(t, records, "order=asc&path_prefix=/api/")
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, []uint64{1, 2}, []uint64{got[0].Seq, got[1].Seq})
}

/*
Scenario: Filtering history by method including async
Given HTTP and AsyncAPI records
When method is a concrete HTTP verb or the async marker
Then only records with that method are returned

Related spec scenarios: RS.MAPI.9
*/
func TestRequestHistory_Method(t *testing.T) {
	t.Parallel()

	records := []RequestRecord{
		historyRecord(1, "/users", "GET", "http", 1000, "", 200),
		historyRecord(2, "/users", "POST", "http", 1000, "", 200),
		historyRecord(3, "/alerts", "async", "ws", 1000, "", 200),
	}

	got, err := executeHistoryQuery(t, records, "method=async")
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, uint64(3), got[0].Seq)
}

/*
Scenario: Filtering history by protocol
Given records from different transports
When protocol is http, ws, or signalr
Then only records recorded for that protocol are returned

Related spec scenarios: RS.MAPI.44
*/
func TestRequestHistory_Protocol(t *testing.T) {
	t.Parallel()

	records := []RequestRecord{
		historyRecord(1, "/users", "GET", "http", 1000, "", 200),
		historyRecord(2, "/alerts", "async", "ws", 1000, "", 200),
		historyRecord(3, "/hub", "async", "signalr", 1000, "", 200),
	}

	got, err := executeHistoryQuery(t, records, "protocol=signalr")
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, uint64(3), got[0].Seq)
}

/*
Scenario: Filtering history by response code
Given records with different recorded status codes
When response_code is applied
Then only records with that response status are returned

Related spec scenarios: RS.MAPI.45
*/
func TestRequestHistory_ResponseCode(t *testing.T) {
	t.Parallel()

	records := []RequestRecord{
		historyRecord(1, "/users", "GET", "http", 1000, "", 200),
		historyRecord(2, "/missing", "GET", "http", 1000, "", 404),
		historyRecord(3, "/bad", "POST", "http", 1000, "", 400),
	}

	got, err := executeHistoryQuery(t, records, "response_code=404")
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, uint64(2), got[0].Seq)
}

/*
Scenario: Filtering history by a nested JSON body field
Given a record whose body is JSON
When body.<dotted> names a nested value equal to the parameter
Then only matching records are returned

Related spec scenarios: RS.MAPI.46
*/
func TestRequestHistory_JSONBodyField(t *testing.T) {
	t.Parallel()

	matching := historyRecord(1, "/orders", "POST", "http", 1000, `{"client":{"id":"abc"}}`, 200)
	other := historyRecord(2, "/orders", "POST", "http", 1000, `{"client":{"id":"xyz"}}`, 200)

	got, err := executeHistoryQuery(t, []RequestRecord{matching, other}, "body.client.id=abc")
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, uint64(1), got[0].Seq)
}

/*
Scenario: Filtering history by a form-urlencoded body field
Given a record whose body is application/x-www-form-urlencoded
When body.<literal key> equals the parameter
Then only matching records are returned

Related spec scenarios: RS.MAPI.47
*/
func TestRequestHistory_FormBodyField(t *testing.T) {
	t.Parallel()

	matching := historyRecord(1, "/orders", "POST", "http", 1000, "newClientOrderId=abc&symbol=BTC", 200)
	matching.Headers.Set("Content-Type", "application/x-www-form-urlencoded")
	other := historyRecord(2, "/orders", "POST", "http", 1000, "newClientOrderId=xyz", 200)
	other.Headers.Set("Content-Type", "application/x-www-form-urlencoded")

	got, err := executeHistoryQuery(t, []RequestRecord{matching, other}, "body.newClientOrderId=abc")
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, uint64(1), got[0].Seq)
}

/*
Scenario: Filtering history by a raw query field
Given records whose stored raw query carries a field
When query.<field> equals one of its values
Then only matching records are returned

Related spec scenarios: RS.MAPI.52
*/
func TestRequestHistory_QueryField(t *testing.T) {
	t.Parallel()

	matching := historyRecord(1, "/users", "GET", "http", 1000, "", 200)
	matching.Query = "role=admin&page=1"
	other := historyRecord(2, "/users", "GET", "http", 1000, "", 200)
	other.Query = "role=user"

	got, err := executeHistoryQuery(t, []RequestRecord{matching, other}, "query.role=admin")
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, uint64(1), got[0].Seq)
}

/*
Scenario: Filtering history by an inclusive time range
Given records with distinct timestamps
When time_from and time_till bound the range inclusively
Then records on both bounds are retained

Related spec scenarios: RS.MAPI.11
*/
func TestRequestHistory_TimeRangeInclusive(t *testing.T) {
	t.Parallel()

	records := []RequestRecord{
		historyRecord(1, "/a", "GET", "http", 1000, "", 200),
		historyRecord(2, "/b", "GET", "http", 1500, "", 200),
		historyRecord(3, "/c", "GET", "http", 2000, "", 200),
	}

	got, err := executeHistoryQuery(t, records, "order=asc&time_from=1500&time_till=2000")
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, []uint64{2, 3}, []uint64{got[0].Seq, got[1].Seq})
}

/*
Scenario: Malformed request-history parameters are rejected
Given a query string with an invalid numeric value, order, or protocol
When the query is parsed
Then an error is returned so the handler can answer HTTP 400

Related spec scenarios: RS.MAPI.49
*/
func TestRequestHistory_MalformedParameters(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		query string
	}{
		{"non-numeric time_from", "time_from=abc"},
		{"non-numeric time_till", "time_till=abc"},
		{"non-numeric from_seq", "from_seq=abc"},
		{"negative from_seq", "from_seq=-1"},
		{"non-numeric offset", "offset=abc"},
		{"non-numeric limit", "limit=abc"},
		{"non-numeric response_code", "response_code=abc"},
		{"unknown order", "order=sideways"},
		{"unknown protocol", "protocol=grpc"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			values, err := url.ParseQuery(tt.query)
			require.NoError(t, err)
			_, err = parseRequestQuery(values)
			assert.Error(t, err)
		})
	}
}

/*
Scenario: Malformed request-history parameters answer HTTP 400
Given a server and a request-history query with an invalid value
When the handler processes the query
Then it responds with HTTP 400 and returns no history page

Related spec scenarios: RS.MAPI.49
*/
func TestRequestHistoryHandler_MalformedReturns400(t *testing.T) {
	t.Parallel()

	srv, _, _, _ := newMockedServerWithGeneratedMocks(t, Config{HistorySize: DefaultHistorySize})

	rec := httptest.NewRecorder()
	srv.handleGetRequests(rec, httptest.NewRequest(http.MethodGet, "/_mock/requests?order=sideways", nil))

	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

/*
Scenario: A request-history item exposes ordering and exchange metadata
Given a recorded exchange with protocol, direction, resolved path, and response
When the record is converted to its API item
Then seq, protocol, direction, resolvedPath, and responseCode are present

Related spec scenarios: RS.MAPI.51
*/
func TestRequestHistory_ItemMetadata(t *testing.T) {
	t.Parallel()

	rec := historyRecord(7, "/accounts/a/orders", "POST", "ws", 1000, `{"ok":true}`, 201)
	rec.Direction = "in"
	rec.ResolvedPath = "/accounts/a/orders/42"

	items := recordsToAPIResponse([]RequestRecord{rec})
	require.Len(t, items, 1)
	item := items[0]
	assert.Equal(t, uint64(7), item["seq"])
	assert.Equal(t, "ws", item["protocol"])
	assert.Equal(t, "in", item["direction"])
	assert.Equal(t, "/accounts/a/orders/42", item["resolvedPath"])
	assert.Equal(t, 201, item["responseCode"])
}

/*
Scenario: A request-history item omits a resolved path equal to the recorded path
Given records whose resolved path is empty or equal to the recorded path
When the record is converted to its API item
Then the resolvedPath field is omitted
And a resolved path that differs from the recorded path is still emitted

Related spec scenarios: RS.MAPI.51
*/
func TestRequestHistory_ItemResolvedPathOmission(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		resolvedPath string
		wantPresent  bool
	}{
		{name: "empty resolved path is omitted", resolvedPath: "", wantPresent: false},
		{name: "equal resolved path is omitted", resolvedPath: "/users", wantPresent: false},
		{name: "differing resolved path is emitted", resolvedPath: "/users/42", wantPresent: true},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rec := historyRecord(1, "/users", "GET", "http", 1000, "", 200)
			rec.ResolvedPath = tt.resolvedPath

			item := recordsToAPIResponse([]RequestRecord{rec})[0]
			got, present := item["resolvedPath"]
			assert.Equal(t, tt.wantPresent, present)
			if tt.wantPresent {
				assert.Equal(t, tt.resolvedPath, got)
			}
		})
	}
}

/*
Scenario: A valid request-history query is unaffected by validation
Given a query string using every supported parameter validly
When the query is parsed
Then no error is returned

Related spec scenarios: RS.MAPI.49
*/
func TestRequestHistory_ValidParameters(t *testing.T) {
	t.Parallel()

	values, err := url.ParseQuery("path=/a&path_glob=/a/*&path_prefix=/a&method=async&protocol=ws&response_code=200&body.x=1&query.y=2&order=asc&from_seq=1&offset=0&limit=10&time_from=1&time_till=2")
	require.NoError(t, err)

	_, err = parseRequestQuery(values)
	assert.NoError(t, err)
}

/*
Scenario: A page limit outside the supported range is normalized
Given limit values that are absent, non-positive, or above the maximum
When the query is parsed
Then the effective limit is the maximum page size
And a limit within range is honored

Related spec scenarios: RS.MAPI.12
*/
func TestRequestHistory_LimitCappedToMax(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		query string
		want  int
	}{
		{name: "absent defaults to max", query: "", want: maxRequestsPage},
		{name: "zero normalizes to max", query: "limit=0", want: maxRequestsPage},
		{name: "one above max is capped", query: "limit=1001", want: maxRequestsPage},
		{name: "far above max is capped", query: "limit=1500", want: maxRequestsPage},
		{name: "max stays max", query: "limit=1000", want: maxRequestsPage},
		{name: "below max is honored", query: "limit=500", want: 500},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			values, err := url.ParseQuery(tt.query)
			require.NoError(t, err)
			parsed, err := parseRequestQuery(values)
			require.NoError(t, err)
			assert.Equal(t, tt.want, parsed.limit)
		})
	}
}

/*
Scenario: Default ordering returns newest first
Given records added at the same millisecond
When order is omitted
Then results are ordered by descending seq

Related spec scenarios: RS.MAPI.53
*/
func TestRequestHistory_DefaultDescendingOrder(t *testing.T) {
	t.Parallel()

	records := []RequestRecord{
		historyRecord(1, "/a", "GET", "http", 1000, "", 200),
		historyRecord(2, "/b", "GET", "http", 1000, "", 200),
		historyRecord(3, "/c", "GET", "http", 1000, "", 200),
	}

	got, err := executeHistoryQuery(t, records, "")
	require.NoError(t, err)
	assert.Equal(t, []uint64{3, 2, 1}, []uint64{got[0].Seq, got[1].Seq, got[2].Seq})
}

/*
Scenario: Explicit ascending ordering returns oldest first
Given records added at the same millisecond
When order=asc
Then results are ordered by ascending seq

Related spec scenarios: RS.MAPI.54
*/
func TestRequestHistory_AscendingOrder(t *testing.T) {
	t.Parallel()

	records := []RequestRecord{
		historyRecord(1, "/a", "GET", "http", 1000, "", 200),
		historyRecord(2, "/b", "GET", "http", 1000, "", 200),
		historyRecord(3, "/c", "GET", "http", 1000, "", 200),
	}

	got, err := executeHistoryQuery(t, records, "order=asc")
	require.NoError(t, err)
	assert.Equal(t, []uint64{1, 2, 3}, []uint64{got[0].Seq, got[1].Seq, got[2].Seq})
}

/*
Scenario: Paging with from_seq loses and duplicates nothing at a millisecond boundary
Given records sharing a millisecond timestamp
When from_seq paginates through both directions
Then records are neither lost nor duplicated

Related spec scenarios: RS.MAPI.48
*/
func TestRequestHistory_FromSeqPaging(t *testing.T) {
	t.Parallel()

	records := []RequestRecord{
		historyRecord(1, "/a", "GET", "http", 1000, "", 200),
		historyRecord(2, "/b", "GET", "http", 1000, "", 200),
		historyRecord(3, "/c", "GET", "http", 1000, "", 200),
		historyRecord(4, "/d", "GET", "http", 1000, "", 200),
		historyRecord(5, "/e", "GET", "http", 1000, "", 200),
	}

	asc, err := executeHistoryQuery(t, records, "order=asc&from_seq=2")
	require.NoError(t, err)
	assert.Equal(t, []uint64{3, 4, 5}, []uint64{asc[0].Seq, asc[1].Seq, asc[2].Seq})

	desc, err := executeHistoryQuery(t, records, "order=desc&from_seq=4")
	require.NoError(t, err)
	assert.Equal(t, []uint64{3, 2, 1}, []uint64{desc[0].Seq, desc[1].Seq, desc[2].Seq})
}

/*
Scenario: A truncated page continues from the last returned seq
Given more records than the page limit
When the last item's seq is fed back as from_seq
Then the next page continues without gaps or duplicates

Related spec scenarios: RS.MAPI.48, RS.MAPI.10
*/
func TestRequestHistory_TruncatedPageContinuation(t *testing.T) {
	t.Parallel()

	records := []RequestRecord{
		historyRecord(1, "/a", "GET", "http", 1000, "", 200),
		historyRecord(2, "/b", "GET", "http", 1000, "", 200),
		historyRecord(3, "/c", "GET", "http", 1000, "", 200),
		historyRecord(4, "/d", "GET", "http", 1000, "", 200),
	}

	first, err := executeHistoryQuery(t, records, "order=asc&limit=2")
	require.NoError(t, err)
	require.Len(t, first, 2)
	assert.Equal(t, []uint64{1, 2}, []uint64{first[0].Seq, first[1].Seq})

	lastSeq := first[len(first)-1].Seq
	second, err := executeHistoryQuery(t, records, "order=asc&limit=2&from_seq="+strconv.FormatUint(lastSeq, 10))
	require.NoError(t, err)
	require.Len(t, second, 2)
	assert.Equal(t, []uint64{3, 4}, []uint64{second[0].Seq, second[1].Seq})
}

/*
Scenario: Cursor paging through same-millisecond records at the HTTP boundary
Given a history store seeded with records that share one millisecond timestamp
When GET /_mock/requests pages with order=asc and from_seq
Then the concatenated pages equal the full ordered sequence with no loss or duplication

Related spec scenarios: RS.MAPI.10, RS.MAPI.48
*/
func TestRequestHistory_FromSeqPagingThroughHandler(t *testing.T) {
	t.Parallel()

	store := history.NewRingBuffer(100)
	sameTS := time.UnixMilli(1700000000000)
	for range 5 {
		store.Add(RequestRecord{
			Timestamp: sameTS,
			Method:    "GET",
			Path:      "/same-ms",
			Protocol:  "http",
			Direction: "in",
		})
	}

	srv, _, _, _ := newMockedServerWithGeneratedMocks(t, Config{HistorySize: DefaultHistorySize})
	srv.historyStore = store
	srv.deps.HistoryStore = store

	fetch := func(query string) []uint64 {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/_mock/requests?"+query, nil)
		rec := httptest.NewRecorder()
		srv.handleGetRequests(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
		var payload struct {
			Data []struct {
				Seq uint64 `json:"seq"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
		seqs := make([]uint64, len(payload.Data))
		for i, item := range payload.Data {
			seqs[i] = item.Seq
		}
		return seqs
	}

	first := fetch("order=asc&limit=2")
	require.Equal(t, []uint64{1, 2}, first)
	second := fetch("order=asc&limit=2&from_seq=" + strconv.FormatUint(first[len(first)-1], 10))
	require.Equal(t, []uint64{3, 4}, second)
	third := fetch("order=asc&limit=2&from_seq=" + strconv.FormatUint(second[len(second)-1], 10))
	require.Equal(t, []uint64{5}, third)
}
