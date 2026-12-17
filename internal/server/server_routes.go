package server

import (
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
)

const managementAPIPathPrefix = "/_mock"

func isManagementAPIPath(path string) bool {
	return path == managementAPIPathPrefix ||
		strings.HasPrefix(path, managementAPIPathPrefix+"/")
}

func methodNotAllowedHandler(w http.ResponseWriter, r *http.Request) {
	if isManagementAPIPath(r.URL.Path) {
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	http.NotFound(w, r)
}

func (s *Server) setupRouter() {
	r := chi.NewRouter()
	r.MethodNotAllowed(methodNotAllowedHandler)

	// Basic middleware
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)

	// CORS middleware
	if s.config.EnableCORS {
		corsMiddleware := cors.New(cors.Options{
			AllowedOrigins:   []string{"*"},
			AllowedMethods:   []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"},
			AllowedHeaders:   []string{"*"},
			AllowCredentials: false,
			MaxAge:           300,
		})
		r.Use(corsMiddleware.Handler)
	}

	// Verbose logging middleware
	r.Use(s.verboseLoggingMiddleware)

	// Register mock routes
	s.registerMockRoutes(r)

	// Register SignalR hubs (negotiate + upgrade)
	s.registerSignalRHubs(r)

	// Register RPC gateway route if configured. RPC traffic is a sync
	// OpenAPI-style exchange, so it is recorded exactly once by the history
	// middleware.
	if s.rpcHandler != nil {
		rpcHandler := s.requestHistoryMiddleware(http.HandlerFunc(s.rpcHandler.ServeHTTP))
		r.Post(s.gatewayPath, rpcHandler.ServeHTTP)
		// Also mount each procedure's own path so a client may invoke a
		// procedure directly at /rpc/users/123. Routing through chi populates
		// RouteContext.URLParams from the procedure's brace pattern, so path
		// parameters resolve without a manual URL fallback (RS.JRP.34).
		// The gateway itself is already mounted; avoid chi's duplicate-route
		// panic when a procedure is declared exactly at the gateway path.
		seen := map[string]bool{s.gatewayPath: true}
		for _, rm := range s.rpcMappings {
			if seen[rm.ChiPattern] {
				continue
			}
			seen[rm.ChiPattern] = true
			r.Post(rm.ChiPattern, rpcHandler.ServeHTTP)
		}
		slog.Info("Registered RPC gateway", "path", s.gatewayPath, "procedures", len(s.rpcHandler.procedureMap))
	}

	// Register management API routes
	if s.config.EnableControlAPI {
		s.registerManagementRoutes(r)
	} else {
		slog.Debug("Management control API disabled")
	}

	s.router = r
}

func (s *Server) registerMockRoutes(r chi.Router) {
	slog.Debug("registerMockRoutes called", "verbose", s.config.Verbose, "numMappings", len(s.mappings))

	rpcChiPatterns := make(map[string]bool)
	for _, m := range s.rpcMappings {
		rpcChiPatterns[m.ChiPattern] = true
	}

	for i := range s.mappings {
		mapping := &s.mappings[i]
		if rpcChiPatterns[mapping.ChiPattern] {
			continue
		}
		key := routeKey(mapping.Method, mapping.ChiPattern)
		s.routeMap[key] = mapping

		handler, err := s.buildRouteHandler(mapping)
		if err != nil {
			s.routerSetupErr = err
			slog.Error("Failed to register route", "pattern", mapping.ChiPattern, "err", err)
			return
		}

		if s.config.Verbose {
			slog.Info("Registering route", "method", mapping.Method, "chiPattern", mapping.ChiPattern, "fullPath", mapping.Path, "prefix", mapping.Prefix, "pattern", mapping.Pattern, "responses", mapping.Responses != nil)
		}
		// Sync OpenAPI routes are recorded by the history middleware. Async
		// protocol adapters own their record (design D2), so they are left
		// unwrapped to avoid a duplicate HTTP record.
		if mapping.Protocol == "" {
			handler = s.requestHistoryMiddleware(handler).ServeHTTP
		}
		r.Method(mapping.Method, mapping.ChiPattern, handler)

		if s.config.Verbose {
			slog.Debug("Registered route", "method", mapping.Method, "pattern", mapping.ChiPattern)
		}
	}
}

// buildRouteHandler dispatches AsyncAPI routes to their protocol adapter and
// falls back to the OpenAPI pipeline for regular routes (design D4).
func (s *Server) buildRouteHandler(mapping *RouteMapping) (http.HandlerFunc, error) {
	if mapping.Protocol == "" {
		return s.makeMockHandler(mapping), nil
	}
	adapter := s.adapterForProtocol(mapping.Protocol)
	if adapter == nil {
		return nil, fmt.Errorf("channel protocol %q is not supported (supported: http, ws)", mapping.Protocol)
	}
	if s.config.Verbose {
		slog.Debug("Using protocol adapter", "protocol", mapping.Protocol, "pattern", mapping.ChiPattern)
	}
	return adapter.Handler(mapping, s.asyncMessageHandler(mapping)), nil
}

func (s *Server) registerManagementRoutes(r chi.Router) {
	r.Post("/_mock/examples", s.handleAddExample)
	r.Delete("/_mock/examples/{exampleId}", s.handleDeleteExample)
	r.Get("/_mock/requests", s.handleGetRequests)

	// Canonical protocol-neutral async surface (design D1).
	r.Post("/_mock/events", s.handleEvents)
	r.Post("/_mock/async/messages", s.handleAsyncMessage)
	r.Get("/_mock/async/consumers", s.handleAsyncConsumers)
	r.Delete("/_mock/async/consumers/{connectionId}", s.handleAsyncDisconnect)
	r.Get("/_mock/stream", s.handleManageStream)

	// State management (RS.MAPI.56-62, RS.MAPI.93-105). The catch-all serves
	// any namespace prefix; the exact state route also writes the empty
	// namespace while GET/DELETE on it remain collection-wide.
	r.Get(stateAPIPath, s.handleGetAllState)
	r.Post(stateAPIPath, s.handleSetState)
	r.Delete(stateAPIPath, s.handleClearAllState)
	r.Get(stateAPIPath+"/*", s.handleGetState)
	r.Post(stateAPIPath+"/*", s.handleSetState)
	r.Delete(stateAPIPath+"/*", s.handleClearState)
}
