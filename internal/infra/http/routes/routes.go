// Package routes wires HTTP endpoints and middlewares onto the chi router.
package routes

import (
	"log/slog"
	"net/http"

	"github.com/Berchon/rate-limiter/internal/infra/http/handler"
	"github.com/Berchon/rate-limiter/internal/infra/http/middleware"
	"github.com/go-chi/chi"
)

// Handlers groups the HTTP handlers, rate-limit middleware, and logger registered on the router.
type Handlers struct {
	GetHealthHandler    handler.GetHealthHandler
	GetPingHandler      handler.GetPingHandler
	CreateAPIKeyHandler handler.CreateAPIKeyHandler
	PlaygroundHandler   handler.PlaygroundHandler
	RateLimitMiddleware middleware.RateLimitMiddleware
	Logger              *slog.Logger
}

// RegisterRoutes registers all public and rate-limited HTTP routes on the provided router.
func RegisterRoutes(router *chi.Mux, h *Handlers) *chi.Mux {
	if router == nil {
		router = chi.NewRouter()
	}
	if h == nil {
		return router
	}

	logger := h.Logger
	if logger == nil {
		logger = slog.Default()
	}

	if h.PlaygroundHandler != nil {
		router.Get("/", h.PlaygroundHandler.Handle)
		router.Get("/playground", h.PlaygroundHandler.Handle)
		router.Get("/playground/config", h.PlaygroundHandler.Handle)
		router.Put("/playground/config", h.PlaygroundHandler.Handle)
		router.Get("/assets/*", h.PlaygroundHandler.Handle)
	}

	router.Get("/ping", h.GetPingHandler.Handle)
	router.Get("/health", h.GetHealthHandler.Handle)
	router.Post("/api-key", h.CreateAPIKeyHandler.Handle)

	router.Group(func(r chi.Router) {
		r.Use(h.RateLimitMiddleware.Handle)
		r.Get("/protected", protectedHandler(logger))
	})

	return router
}

func protectedHandler(logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		handleProtected(w, r, logger)
	}
}

func handleProtected(w http.ResponseWriter, r *http.Request, logger *slog.Logger) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write([]byte("protected content")); err != nil {
		logger.ErrorContext(r.Context(), "failed to write protected response", "error", err)
	}
}
