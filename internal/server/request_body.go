package server

import (
	"context"
	"encoding/json"
	"mime"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/mamonth/oasmock/internal/extensions"
)

// formMediaType is the media type decoded into named form fields.
const formMediaType = "application/x-www-form-urlencoded"

// mediaTypeOf returns the normalized media type of a Content-Type value,
// ignoring parameters such as charset. It returns "" for an empty or
// unparseable value.
func mediaTypeOf(contentType string) string {
	if strings.TrimSpace(contentType) == "" {
		return ""
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		base, _, _ := strings.Cut(contentType, ";")
		mediaType = strings.TrimSpace(base)
	}
	return strings.ToLower(mediaType)
}

// isFormURLEncoded reports whether the Content-Type denotes a
// form-urlencoded body.
func isFormURLEncoded(contentType string) bool {
	return mediaTypeOf(contentType) == formMediaType
}

// operationOf returns the OpenAPI operation of a route mapping, if any.
func operationOf(mapping *RouteMapping) *openapi3.Operation {
	if mapping == nil {
		return nil
	}
	return mapping.Operation
}

// parseFormValues decodes a form-urlencoded body into named values. A single
// value becomes a string, a repeated key becomes a slice, and an empty value
// becomes an empty string. When the body is partially malformed the values
// parsed so far are returned; nil is returned when nothing could be parsed.
func parseFormValues(raw []byte) map[string]any {
	values, err := url.ParseQuery(string(raw))
	if err != nil && len(values) == 0 {
		return nil
	}
	result := make(map[string]any, len(values))
	for key, vals := range values {
		switch len(vals) {
		case 0:
			result[key] = ""
		case 1:
			result[key] = vals[0]
		default:
			arr := make([]any, len(vals))
			for i, v := range vals {
				arr[i] = v
			}
			result[key] = arr
		}
	}
	return result
}

// parseFormBody decodes a form body and applies schema-driven type hints.
func parseFormBody(raw []byte, op *openapi3.Operation, mediaType string) any {
	values := parseFormValues(raw)
	if values == nil {
		return nil
	}
	return coerceFormValues(values, formSchemaFor(op, mediaType))
}

// decodeHTTPBody parses a raw HTTP body by its media type. Form bodies are
// decoded and typed; other bodies are JSON-decoded, returning nil on failure.
func decodeHTTPBody(contentType string, raw []byte, op *openapi3.Operation) any {
	if isFormURLEncoded(contentType) {
		return parseFormBody(raw, op, mediaTypeOf(contentType))
	}
	var parsed any
	if err := json.Unmarshal(raw, &parsed); err == nil {
		return parsed
	}
	return nil
}

// formSchemaFor returns the request-body schema used to type-hint form fields.
// It prefers the request media type schema, then the JSON schema, then the
// first declared media type (sorted) that carries a schema.
func formSchemaFor(op *openapi3.Operation, mediaType string) *openapi3.Schema {
	if op == nil || op.RequestBody == nil || op.RequestBody.Value == nil {
		return nil
	}
	content := op.RequestBody.Value.Content
	if schema := schemaForMediaType(content, mediaType); schema != nil {
		return schema
	}
	if schema := schemaForMediaType(content, "application/json"); schema != nil {
		return schema
	}
	keys := make([]string, 0, len(content))
	for key := range content {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if schema := schemaForMediaType(content, key); schema != nil {
			return schema
		}
	}
	return nil
}

func schemaForMediaType(content openapi3.Content, mediaType string) *openapi3.Schema {
	mediaTypeObj := content[mediaType]
	if mediaTypeObj == nil || mediaTypeObj.Schema == nil {
		return nil
	}
	return mediaTypeObj.Schema.Value
}

// coerceFormValues applies schema type hints to each parsed form field. Fields
// without a declared type, or values that cannot be converted, stay strings.
func coerceFormValues(values map[string]any, schema *openapi3.Schema) map[string]any {
	if schema == nil || len(values) == 0 {
		return values
	}
	result := make(map[string]any, len(values))
	for key, value := range values {
		result[key] = coerceFormValue(value, propertySchema(schema, key))
	}
	return result
}

func propertySchema(schema *openapi3.Schema, key string) *openapi3.Schema {
	if schema == nil {
		return nil
	}
	if ref := schema.Properties[key]; ref != nil {
		return ref.Value
	}
	return nil
}

func coerceFormValue(value any, schema *openapi3.Schema) any {
	if schema == nil {
		return value
	}
	switch v := value.(type) {
	case string:
		return coerceScalar(v, schema)
	case []any:
		return coerceArray(v, schema)
	default:
		return value
	}
}

func coerceArray(values []any, schema *openapi3.Schema) []any {
	if schema.Type == nil || !schema.Type.Includes(openapi3.TypeArray) {
		return values
	}
	itemSchema := itemSchemaOf(schema)
	result := make([]any, len(values))
	for i, item := range values {
		if s, ok := item.(string); ok {
			result[i] = coerceScalar(s, itemSchema)
		} else {
			result[i] = item
		}
	}
	return result
}

func itemSchemaOf(schema *openapi3.Schema) *openapi3.Schema {
	if schema.Items == nil {
		return nil
	}
	return schema.Items.Value
}

func coerceScalar(s string, schema *openapi3.Schema) any {
	if schema == nil || schema.Type == nil {
		return s
	}
	switch {
	case schema.Type.Includes(openapi3.TypeInteger):
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n
		}
	case schema.Type.Includes(openapi3.TypeNumber):
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return f
		}
	case schema.Type.Includes(openapi3.TypeBoolean):
		if b, err := strconv.ParseBool(s); err == nil {
			return b
		}
	}
	return s
}

// requestBodyCell carries the typed request-body parse from the mock handler to
// the history middleware, so history shows the same values templates see.
type requestBodyCell struct {
	parsed  any
	delayMs int
	drop    extensions.DropMode
}

type requestBodyCellKey struct{}

func withRequestBodyCell(ctx context.Context, cell *requestBodyCell) context.Context {
	return context.WithValue(ctx, requestBodyCellKey{}, cell)
}

func requestBodyCellFrom(ctx context.Context) *requestBodyCell {
	cell, _ := ctx.Value(requestBodyCellKey{}).(*requestBodyCell)
	return cell
}
