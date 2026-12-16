package server

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// maxRequestsPage is the upper bound for GET /_mock/requests pagination
// (RS.MAPI.7, RS.MAPI.12).
const maxRequestsPage = 1000

// recordPredicate is a single, independently testable history filter. The
// query parser combines them with AND (design D4).
type recordPredicate func(*recordView) bool

// recordView is the per-record evaluation context handed to predicates. It
// lazily decodes the body and query once so multiple body.*/query.* filters do
// not re-parse the same record (design D4).
type recordView struct {
	rec RequestRecord

	jsonDecoded any
	jsonDone    bool
	jsonOK      bool

	formValues url.Values
	formErr    error
	formDone   bool

	queryValues url.Values
	queryErr    error
	queryDone   bool
}

// requestQuery is the parsed GET /_mock/requests query: the ANDed filters plus
// the ordering and paging directives.
type requestQuery struct {
	predicates []recordPredicate
	order      string
	offset     int
	limit      int
}

// parseRequestQuery resolves url.Values into a validated requestQuery. Malformed
// numeric values, an unknown order, or an unknown protocol are reported as an
// error so the handler can answer HTTP 400 (RS.MAPI.49).
func parseRequestQuery(values url.Values) (requestQuery, error) {
	order, err := parseOrder(values.Get("order"))
	if err != nil {
		return requestQuery{}, err
	}
	query := requestQuery{order: order}
	if err := query.parsePaging(values); err != nil {
		return requestQuery{}, err
	}
	if err := query.parseFilters(values); err != nil {
		return requestQuery{}, err
	}
	return query, nil
}

// parseOrder validates the order parameter (default desc, RS.MAPI.53/54).
func parseOrder(raw string) (string, error) {
	switch raw {
	case "", "desc":
		return "desc", nil
	case "asc":
		return "asc", nil
	default:
		return "", fmt.Errorf("invalid order %q: expected asc or desc", raw)
	}
}

// parsePaging parses offset and limit, applying the default/max limit.
func (q *requestQuery) parsePaging(values url.Values) error {
	offset, _, err := parseNonNegativeInt(values, "offset")
	if err != nil {
		return err
	}
	q.offset = offset

	limit, present, err := parseNonNegativeInt(values, "limit")
	if err != nil {
		return err
	}
	if !present || limit <= 0 || limit > maxRequestsPage {
		limit = maxRequestsPage
	}
	q.limit = limit
	return nil
}

// parseNonNegativeInt parses an optional non-negative integer parameter. It
// returns the parsed value, whether it was present, and any syntax error.
func parseNonNegativeInt(values url.Values, key string) (int, bool, error) {
	raw := values.Get(key)
	if raw == "" {
		return 0, false, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, false, fmt.Errorf("invalid %s %q: expected an integer", key, raw)
	}
	if value < 0 {
		value = 0
	}
	return value, true, nil
}

// parseFilters builds the ANDed predicates for every supported filter.
func (q *requestQuery) parseFilters(values url.Values) error {
	q.addStringFilter(values.Get("path"), func(rec RequestRecord) string { return rec.Path })
	if glob := values.Get("path_glob"); glob != "" {
		q.addGlobFilter(glob)
	}
	q.addPrefixFilter(values.Get("path_prefix"))
	q.addStringFilter(values.Get("method"), func(rec RequestRecord) string { return rec.Method })

	if err := q.addProtocolFilter(values.Get("protocol")); err != nil {
		return err
	}
	if err := q.addResponseCodeFilter(values.Get("response_code")); err != nil {
		return err
	}
	q.addBodyFilters(values)
	q.addQueryFilters(values)
	if err := q.addTimeFilters(values); err != nil {
		return err
	}
	return q.addFromSeq(values)
}

// add appends a predicate unless it is nil.
func (q *requestQuery) add(predicate recordPredicate) {
	if predicate != nil {
		q.predicates = append(q.predicates, predicate)
	}
}

// addStringFilter appends an exact string comparison when filter is non-empty.
func (q *requestQuery) addStringFilter(filter string, value func(RequestRecord) string) {
	if filter == "" {
		return
	}
	q.add(func(view *recordView) bool { return value(view.rec) == filter })
}

// addPrefixFilter appends a resolved-path prefix filter.
func (q *requestQuery) addPrefixFilter(prefix string) {
	if prefix == "" {
		return
	}
	q.add(func(view *recordView) bool { return strings.HasPrefix(recordPath(view.rec), prefix) })
}

// addGlobFilter appends a resolved-path glob filter using the shared glob
// matcher where '*' crosses '/'.
func (q *requestQuery) addGlobFilter(pattern string) {
	q.add(func(view *recordView) bool { return globMatch(pattern, recordPath(view.rec)) })
}

// addProtocolFilter validates and appends a protocol filter.
func (q *requestQuery) addProtocolFilter(protocol string) error {
	if protocol == "" {
		return nil
	}
	if !isKnownProtocol(protocol) {
		return fmt.Errorf("invalid protocol %q: expected http, ws, or signalr", protocol)
	}
	q.add(func(view *recordView) bool { return view.rec.Protocol == protocol })
	return nil
}

// isKnownProtocol reports whether protocol is one the server records.
func isKnownProtocol(protocol string) bool {
	switch protocol {
	case "http", "ws", "signalr":
		return true
	default:
		return false
	}
}

// addResponseCodeFilter parses and appends a response status filter.
func (q *requestQuery) addResponseCodeFilter(raw string) error {
	if raw == "" {
		return nil
	}
	code, err := strconv.Atoi(raw)
	if err != nil {
		return fmt.Errorf("invalid response_code %q: expected an integer", raw)
	}
	q.add(func(view *recordView) bool {
		return view.rec.Response != nil && view.rec.Response.StatusCode == code
	})
	return nil
}

// addBodyFilters appends one predicate per body.<field> parameter.
func (q *requestQuery) addBodyFilters(values url.Values) {
	for _, key := range keysWithPrefix(values, "body.") {
		field := strings.TrimPrefix(key, "body.")
		want := values.Get(key)
		q.add(func(view *recordView) bool { return view.bodyFieldMatches(field, want) })
	}
}

// addQueryFilters appends one predicate per query.<field> parameter.
func (q *requestQuery) addQueryFilters(values url.Values) {
	for _, key := range keysWithPrefix(values, "query.") {
		field := strings.TrimPrefix(key, "query.")
		want := values.Get(key)
		q.add(func(view *recordView) bool { return view.queryFieldMatches(field, want) })
	}
}

// addTimeFilters appends the inclusive time range predicates.
func (q *requestQuery) addTimeFilters(values url.Values) error {
	if err := q.addTimeFilter(values.Get("time_from"), false); err != nil {
		return err
	}
	return q.addTimeFilter(values.Get("time_till"), true)
}

// addTimeFilter parses a millisecond bound and appends an inclusive predicate.
func (q *requestQuery) addTimeFilter(raw string, upper bool) error {
	if raw == "" {
		return nil
	}
	bound, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid time bound %q: expected milliseconds", raw)
	}
	q.add(func(view *recordView) bool {
		ts := view.rec.Timestamp.UnixMilli()
		if upper {
			return ts <= bound
		}
		return ts >= bound
	})
	return nil
}

// addFromSeq parses the exclusive direction-aware cursor and appends it.
func (q *requestQuery) addFromSeq(values url.Values) error {
	raw := values.Get("from_seq")
	if raw == "" {
		return nil
	}
	from, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid from_seq %q: expected an unsigned integer", raw)
	}
	ascending := q.order == "asc"
	q.add(func(view *recordView) bool {
		if ascending {
			return view.rec.Seq > from
		}
		return view.rec.Seq < from
	})
	return nil
}

// keysWithPrefix returns the sorted keys of values that carry prefix.
func keysWithPrefix(values url.Values, prefix string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		if strings.HasPrefix(key, prefix) && len(key) > len(prefix) {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return keys
}

// recordPath returns the concrete resolved path when present, falling back to
// the stored path (design D3).
func recordPath(rec RequestRecord) string {
	if rec.ResolvedPath != "" {
		return rec.ResolvedPath
	}
	return rec.Path
}

// jsonBody lazily decodes the record body as JSON once.
func (v *recordView) jsonBody() (any, bool) {
	if !v.jsonDone {
		v.jsonDone = true
		v.jsonOK = json.Unmarshal(v.rec.Body, &v.jsonDecoded) == nil
	}
	return v.jsonDecoded, v.jsonOK
}

// formBody lazily parses the record body as form-urlencoded values once.
func (v *recordView) formBody() (url.Values, bool) {
	if !v.formDone {
		v.formDone = true
		v.formValues, v.formErr = url.ParseQuery(string(v.rec.Body))
	}
	return v.formValues, v.formErr == nil
}

// queryParams lazily parses the record's raw query once.
func (v *recordView) queryParams() (url.Values, bool) {
	if !v.queryDone {
		v.queryDone = true
		v.queryValues, v.queryErr = url.ParseQuery(v.rec.Query)
	}
	return v.queryValues, v.queryErr == nil
}

// bodyFieldMatches reports whether the record body carries field with want.
// JSON bodies use nested dotted lookup; form bodies use the literal key.
func (v *recordView) bodyFieldMatches(field, want string) bool {
	if strings.Contains(strings.ToLower(v.rec.Headers.Get("Content-Type")), "application/x-www-form-urlencoded") {
		return v.formFieldMatches(field, want)
	}
	if value, ok := v.jsonFieldValue(field); ok {
		return fieldValueMatches(value, want)
	}
	return v.formFieldMatches(field, want)
}

// jsonFieldValue resolves a dotted field path in the cached JSON body.
func (v *recordView) jsonFieldValue(dotted string) (any, bool) {
	decoded, ok := v.jsonBody()
	if !ok {
		return nil, false
	}
	current := decoded
	for _, key := range strings.Split(dotted, ".") {
		object, ok := current.(map[string]any)
		if !ok {
			return nil, false
		}
		current, ok = object[key]
		if !ok {
			return nil, false
		}
	}
	return current, true
}

// fieldValueMatches compares a decoded JSON value against the query string.
func fieldValueMatches(value any, want string) bool {
	switch typed := value.(type) {
	case string:
		return typed == want
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64) == want
	case bool:
		return strconv.FormatBool(typed) == want
	default:
		return fmt.Sprint(typed) == want
	}
}

// formFieldMatches compares a cached form-encoded body field against want.
func (v *recordView) formFieldMatches(field, want string) bool {
	values, ok := v.formBody()
	if !ok {
		return false
	}
	for _, got := range values[field] {
		if got == want {
			return true
		}
	}
	return false
}

// queryFieldMatches reports whether the record's raw query carries field with
// want (RS.MAPI.52).
func (v *recordView) queryFieldMatches(field, want string) bool {
	values, ok := v.queryParams()
	if !ok {
		return false
	}
	for _, got := range values[field] {
		if got == want {
			return true
		}
	}
	return false
}

// filterRecords returns the records satisfying every predicate.
func filterRecords(records []RequestRecord, predicates []recordPredicate) []RequestRecord {
	if len(predicates) == 0 {
		return records
	}
	filtered := make([]RequestRecord, 0, len(records))
	for _, rec := range records {
		if recordMatchesAll(&recordView{rec: rec}, predicates) {
			filtered = append(filtered, rec)
		}
	}
	return filtered
}

// recordMatchesAll reports whether the record view satisfies every predicate.
func recordMatchesAll(view *recordView, predicates []recordPredicate) bool {
	for _, predicate := range predicates {
		if !predicate(view) {
			return false
		}
	}
	return true
}

// sortRecords orders records by Seq in the requested direction (design D5).
func sortRecords(records []RequestRecord, order string) {
	slices.SortFunc(records, func(a, b RequestRecord) int {
		if order == "asc" {
			return cmp.Compare(a.Seq, b.Seq)
		}
		return cmp.Compare(b.Seq, a.Seq)
	})
}

// paginateRecords applies offset and limit pagination to records.
func paginateRecords(records []RequestRecord, offset, limit int) []RequestRecord {
	if offset < 0 {
		offset = 0
	}
	if offset > len(records) {
		offset = len(records)
	}
	if limit < 0 {
		limit = 0
	}
	end := offset + limit
	if end > len(records) {
		end = len(records)
	}
	return records[offset:end]
}

// recordsToAPIResponse converts request records to API response format.
func recordsToAPIResponse(records []RequestRecord) []map[string]any {
	items := make([]map[string]any, len(records))
	for i, rec := range records {
		items[i] = recordToAPIItem(rec)
	}
	return items
}

// recordToAPIItem converts one record to its API representation.
func recordToAPIItem(rec RequestRecord) map[string]any {
	item := map[string]any{
		"ts":           rec.Timestamp.UnixMilli(),
		"url":          rec.Path + "?" + rec.Query,
		"method":       rec.Method,
		"body":         parsedHistoryBody(rec),
		"headers":      flatHeaders(rec.Headers),
		"seq":          rec.Seq,
		"protocol":     rec.Protocol,
		"direction":    rec.Direction,
		"responseCode": responseCode(rec.Response),
	}
	if len(rec.Body) > 0 {
		item["rawBody"] = string(rec.Body)
	}
	if rec.ResolvedPath != "" && rec.ResolvedPath != rec.Path {
		item["resolvedPath"] = rec.ResolvedPath
	}
	if rec.Delay > 0 {
		item["delay"] = rec.Delay
	}
	return item
}

// parsedHistoryBody returns the parsed request body for a record, preferring the
// typed parse captured during request handling and falling back to a read-time
// parse for records that never reached the mock handler.
func parsedHistoryBody(rec RequestRecord) any {
	if rec.ParsedBody != nil {
		return rec.ParsedBody
	}
	if len(rec.Body) == 0 {
		return nil
	}
	if isFormURLEncoded(headerValue(rec.Headers, "Content-Type")) {
		if values := parseFormValues(rec.Body); values != nil {
			return values
		}
	}
	var jsonBody any
	if err := json.Unmarshal(rec.Body, &jsonBody); err == nil {
		return jsonBody
	}
	return string(rec.Body)
}

// headerValue returns the first value of a header, matching the name
// case-insensitively even when the map key was not canonicalized.
func headerValue(headers http.Header, name string) string {
	if value := headers.Get(name); value != "" {
		return value
	}
	for key, values := range headers {
		if strings.EqualFold(key, name) && len(values) > 0 {
			return values[0]
		}
	}
	return ""
}

// flatHeaders collapses multi-valued headers to their first value.
func flatHeaders(headers http.Header) map[string]string {
	flat := make(map[string]string, len(headers))
	for key, values := range headers {
		if len(values) > 0 {
			flat[key] = values[0]
		}
	}
	return flat
}

// responseCode returns the recorded response status, or 0 when absent.
func responseCode(response *ResponseRecord) int {
	if response == nil {
		return 0
	}
	return response.StatusCode
}

func (s *Server) handleGetRequests(w http.ResponseWriter, r *http.Request) {
	query, err := parseRequestQuery(r.URL.Query())
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	records := s.historyStore.GetAll()
	filtered := filterRecords(records, query.predicates)
	sortRecords(filtered, query.order)
	paginated := paginateRecords(filtered, query.offset, query.limit)

	writeJSON(w, http.StatusOK, map[string]any{
		"data": recordsToAPIResponse(paginated),
	})
}
