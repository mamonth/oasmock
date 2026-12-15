package server

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
)

// addressParams returns the chi route URL parameters captured when the route
// pattern contains {param} placeholders (the channel address params). The chi
// route context is populated only when the request flowed through the router;
// direct handler invocations in tests get an empty map.
func addressParams(r *http.Request) map[string]string {
	params := make(map[string]string)
	if r == nil || r.URL == nil {
		return params
	}
	ctx := chi.RouteContext(r.Context())
	if ctx == nil {
		return params
	}
	for i, key := range ctx.URLParams.Keys {
		if i < len(ctx.URLParams.Values) {
			params[key] = ctx.URLParams.Values[i]
		}
	}
	return params
}

// resolvePathPattern substitutes {name} placeholders in a route pattern with
// their captured values, yielding the concrete path a client used. It returns
// the pattern unchanged when no parameters are supplied.
func resolvePathPattern(pattern string, params map[string]string) string {
	if len(params) == 0 || !strings.Contains(pattern, "{") {
		return pattern
	}
	resolved := pattern
	for key, value := range params {
		resolved = strings.ReplaceAll(resolved, "{"+key+"}", value)
	}
	return resolved
}

// extractPatternParams resolves {name} placeholders in a path pattern against
// a concrete path, returning the captured parameter values.
func extractPatternParams(pattern, path string) map[string]string {
	params := make(map[string]string)
	patSegs := strings.Split(strings.Trim(pattern, "/"), "/")
	pathSegs := strings.Split(strings.Trim(path, "/"), "/")
	if len(patSegs) != len(pathSegs) {
		return params
	}
	for i, seg := range patSegs {
		if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") && len(seg) > 2 {
			params[seg[1:len(seg)-1]] = pathSegs[i]
		}
	}
	return params
}
