package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

/*
Scenario: Decoding form-urlencoded bodies
Given a form-urlencoded body
When it is parsed
Then single values are strings, repeated keys are arrays, values are decoded,
and empty values are empty strings

Related spec scenarios: RS.MSC.54, RS.MSC.55, RS.MSC.56, RS.MSC.57
*/
func TestParseFormValues(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		raw  string
		want map[string]any
	}{
		{
			name: "single values",
			raw:  "newClientOrderId=abc&quantity=1.5&side=SELL",
			want: map[string]any{
				"newClientOrderId": "abc",
				"quantity":         "1.5",
				"side":             "SELL",
			},
		},
		{
			name: "repeated keys become arrays",
			raw:  "tag=a&tag=b&tag=c",
			want: map[string]any{"tag": []any{"a", "b", "c"}},
		},
		{
			name: "URL decoding",
			raw:  "q=a+b&p=hello%20world&id=%31%32%33",
			want: map[string]any{"q": "a b", "p": "hello world", "id": "123"},
		},
		{
			name: "empty values",
			raw:  "a=&b",
			want: map[string]any{"a": "", "b": ""},
		},
		{
			name: "malformed escape keeps parsed pairs",
			raw:  "bad=%zz&ok=1",
			want: map[string]any{"ok": "1"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, parseFormValues([]byte(tc.raw)))
		})
	}
}

/*
Scenario: Detecting form-urlencoded content types
Given a Content-Type header value
When its media type is inspected
Then form-urlencoded is recognized case-insensitively and ignoring parameters

Related spec scenarios: RS.MSC.54
*/
func TestFormContentTypeDetection(t *testing.T) {
	t.Parallel()

	tests := []struct {
		contentType string
		want        bool
	}{
		{"application/x-www-form-urlencoded", true},
		{"Application/X-WWW-Form-Urlencoded", true},
		{"application/x-www-form-urlencoded; charset=UTF-8", true},
		{"application/x-www-form-urlencoded;charset=utf-8", true},
		{"application/x-www-form-urlencoded; charset", true},
		{"application/json", false},
		{"multipart/form-data; boundary=x", false},
		{"", false},
	}

	for _, tc := range tests {
		t.Run(tc.contentType, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, isFormURLEncoded(tc.contentType))
		})
	}
}

/*
Scenario: Coercing form values by schema type
Given parsed form values and an OpenAPI schema
When types are applied
Then declared scalar and array types are converted and failures stay strings

Related spec scenarios: RS.MSC.58, RS.MSC.59
*/
func TestCoerceFormValues(t *testing.T) {
	t.Parallel()

	schema := &openapi3.Schema{
		Type: &openapi3.Types{openapi3.TypeObject},
		Properties: map[string]*openapi3.SchemaRef{
			"quantity": {Value: &openapi3.Schema{Type: &openapi3.Types{openapi3.TypeNumber}}},
			"count":    {Value: &openapi3.Schema{Type: &openapi3.Types{openapi3.TypeInteger}}},
			"active":   {Value: &openapi3.Schema{Type: &openapi3.Types{openapi3.TypeBoolean}}},
			"name":     {Value: &openapi3.Schema{Type: &openapi3.Types{openapi3.TypeString}}},
			"badCount": {Value: &openapi3.Schema{Type: &openapi3.Types{openapi3.TypeInteger}}},
			"tags": {Value: &openapi3.Schema{
				Type:  &openapi3.Types{openapi3.TypeArray},
				Items: &openapi3.SchemaRef{Value: &openapi3.Schema{Type: &openapi3.Types{openapi3.TypeInteger}}},
			}},
			"refField": {Ref: "#/components/schemas/Flag", Value: &openapi3.Schema{Type: &openapi3.Types{openapi3.TypeBoolean}}},
		},
	}

	values := map[string]any{
		"quantity": "1.5",
		"count":    "42",
		"active":   "true",
		"name":     "abc",
		"badCount": "4.2",
		"tags":     []any{"1", "2", "x"},
		"unknown":  "7",
		"refField": "false",
	}

	got := coerceFormValues(values, schema)

	assert.Equal(t, float64(1.5), got["quantity"])
	assert.Equal(t, int64(42), got["count"])
	assert.Equal(t, true, got["active"])
	assert.Equal(t, "abc", got["name"])
	assert.Equal(t, "4.2", got["badCount"])
	assert.Equal(t, []any{int64(1), int64(2), "x"}, got["tags"])
	assert.Equal(t, "7", got["unknown"])
	assert.Equal(t, false, got["refField"])
}

/*
Scenario: Keeping a single value for an array-typed field as a string
Given a single form value and an array schema
When coercion is applied
Then the value stays a string

Related spec scenarios: RS.MSC.59
*/
func TestCoerceFormValuesSingleArrayValue(t *testing.T) {
	t.Parallel()

	schema := &openapi3.Schema{
		Type: &openapi3.Types{openapi3.TypeObject},
		Properties: map[string]*openapi3.SchemaRef{
			"tags": {Value: &openapi3.Schema{
				Type:  &openapi3.Types{openapi3.TypeArray},
				Items: &openapi3.SchemaRef{Value: &openapi3.Schema{Type: &openapi3.Types{openapi3.TypeInteger}}},
			}},
		},
	}

	got := coerceFormValues(map[string]any{"tags": "only"}, schema)
	assert.Equal(t, "only", got["tags"])
}

/*
Scenario: Selecting a request schema for form type hints
Given an operation request body
When a form schema is resolved
Then the request media type is preferred, then JSON, then the first declared media type

Related spec scenarios: RS.MSC.60
*/
func TestFormSchemaFor(t *testing.T) {
	t.Parallel()

	formSchema := &openapi3.Schema{Title: "form"}
	jsonSchema := &openapi3.Schema{Title: "json"}
	yamlSchema := &openapi3.Schema{Title: "yaml"}

	withContent := func(content openapi3.Content) *openapi3.Operation {
		return &openapi3.Operation{
			RequestBody: &openapi3.RequestBodyRef{
				Value: &openapi3.RequestBody{Content: content},
			},
		}
	}

	t.Run("prefers request media type", func(t *testing.T) {
		t.Parallel()
		op := withContent(openapi3.Content{
			formMediaType:        {Schema: &openapi3.SchemaRef{Value: formSchema}},
			"application/json":   {Schema: &openapi3.SchemaRef{Value: jsonSchema}},
			"application/x-yaml": {Schema: &openapi3.SchemaRef{Value: yamlSchema}},
		})
		assert.Same(t, formSchema, formSchemaFor(op, formMediaType))
	})

	t.Run("falls back to JSON schema", func(t *testing.T) {
		t.Parallel()
		op := withContent(openapi3.Content{
			"application/json":   {Schema: &openapi3.SchemaRef{Value: jsonSchema}},
			"application/x-yaml": {Schema: &openapi3.SchemaRef{Value: yamlSchema}},
		})
		assert.Same(t, jsonSchema, formSchemaFor(op, formMediaType))
	})

	t.Run("falls back to first sorted media type", func(t *testing.T) {
		t.Parallel()
		op := withContent(openapi3.Content{
			"application/x-yaml": {Schema: &openapi3.SchemaRef{Value: yamlSchema}},
			"application/xml":    {Schema: &openapi3.SchemaRef{Value: yamlSchema}},
		})
		assert.Equal(t, "yaml", formSchemaFor(op, formMediaType).Title)
	})

	t.Run("nil operation", func(t *testing.T) {
		t.Parallel()
		assert.Nil(t, formSchemaFor(nil, formMediaType))
	})
}

/*
Scenario: Building a request source from form, JSON, and absent bodies
Given an HTTP request and a route mapping
When the request source is built
Then form bodies are typed, JSON bodies are decoded, and absent bodies are nil

Related spec scenarios: RS.MSC.54, RS.MSC.58
*/
func TestBuildRequestSourceBodies(t *testing.T) {
	t.Parallel()

	mapping := &RouteMapping{Operation: &openapi3.Operation{
		RequestBody: &openapi3.RequestBodyRef{Value: &openapi3.RequestBody{
			Content: openapi3.Content{
				formMediaType: {Schema: &openapi3.SchemaRef{Value: &openapi3.Schema{
					Type: &openapi3.Types{openapi3.TypeObject},
					Properties: map[string]*openapi3.SchemaRef{
						"quantity": {Value: &openapi3.Schema{Type: &openapi3.Types{openapi3.TypeNumber}}},
					},
				}}},
			},
		}},
	}}

	t.Run("form body is typed", func(t *testing.T) {
		t.Parallel()
		req := httptest.NewRequest(http.MethodPost, "/order", strings.NewReader("quantity=1.5&side=SELL"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")

		src := buildRequestSource(req, mapping, nil, nil)
		body, ok := src.Body.(map[string]any)
		require.True(t, ok)
		assert.Equal(t, float64(1.5), body["quantity"])
		assert.Equal(t, "SELL", body["side"])
	})

	t.Run("json body is decoded", func(t *testing.T) {
		t.Parallel()
		req := httptest.NewRequest(http.MethodPost, "/order", strings.NewReader(`{"quantity":2}`))
		req.Header.Set("Content-Type", "application/json")

		src := buildRequestSource(req, mapping, nil, nil)
		body, ok := src.Body.(map[string]any)
		require.True(t, ok)
		assert.Equal(t, float64(2), body["quantity"])
	})

	t.Run("absent body is nil", func(t *testing.T) {
		t.Parallel()
		req := httptest.NewRequest(http.MethodGet, "/order", nil)
		src := buildRequestSource(req, mapping, nil, nil)
		assert.Nil(t, src.Body)
	})

	t.Run("pre-decoded call body is used verbatim", func(t *testing.T) {
		t.Parallel()
		callBody := map[string]any{"id": 1}
		cell := &requestBodyCell{}
		req := httptest.NewRequest(http.MethodPost, "/order", strings.NewReader("ignored=1"))
		req = req.WithContext(withRequestBodyCell(context.Background(), cell))

		src := buildRequestSource(req, mapping, nil, callBody)
		assert.Equal(t, callBody, src.Body)
		assert.Nil(t, cell.parsed)
	})

	t.Run("typed parse is shared through the context cell", func(t *testing.T) {
		t.Parallel()
		cell := &requestBodyCell{}
		req := httptest.NewRequest(http.MethodPost, "/order", strings.NewReader("quantity=1.5"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req = req.WithContext(withRequestBodyCell(context.Background(), cell))

		src := buildRequestSource(req, mapping, nil, nil)
		assert.Equal(t, src.Body, cell.parsed)
	})
}
