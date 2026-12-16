// Package http provides the HTTP server lifecycle and transport wiring.
package http

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/Berchon/rate-limiter/internal/infra/config"
	"github.com/Berchon/rate-limiter/internal/infra/http/routes"
	"github.com/go-chi/chi"
)

const (
	defaultPort              = "8080"
	defaultReadHeaderTimeout = 5 * time.Second
	defaultReadTimeout       = 10 * time.Second
	defaultWriteTimeout      = 15 * time.Second
	defaultIdleTimeout       = 60 * time.Second
)

// Server defines the HTTP server lifecycle operations.
type Server interface {
	Start() error
	Stop(ctx context.Context) error
	Addr() string
	Router() *chi.Mux
}

type server struct {
	srv    *http.Server
	router *chi.Mux
	logger *slog.Logger

	mu   sync.RWMutex
	addr string
}

type serverSettings struct {
	addr              string
	readHeaderTimeout time.Duration
	readTimeout       time.Duration
	writeTimeout      time.Duration
	idleTimeout       time.Duration
}

// NewServer creates an HTTP server instance with explicit timeouts and registers application routes.
func NewServer(cfg *config.Config, handlers *routes.Handlers, logger *slog.Logger) Server {
	if logger == nil {
		logger = slog.Default()
	}

	var routeHandlers *routes.Handlers
	if handlers != nil {
		h := *handlers
		if h.Logger == nil {
			h.Logger = logger
		}
		routeHandlers = &h
	}

	settings := resolveServerSettings(cfg)
	router := routes.RegisterRoutes(chi.NewRouter(), routeHandlers)

	return &server{
		router: router,
		logger: logger,
		addr:   settings.addr,
		srv: &http.Server{
			Addr:              settings.addr,
			Handler:           router,
			ReadHeaderTimeout: settings.readHeaderTimeout,
			ReadTimeout:       settings.readTimeout,
			WriteTimeout:      settings.writeTimeout,
			IdleTimeout:       settings.idleTimeout,
		},
	}
}

func resolveServerSettings(cfg *config.Config) serverSettings {
	settings := serverSettings{
		addr:              fmt.Sprintf(":%s", defaultPort),
		readHeaderTimeout: defaultReadHeaderTimeout,
		readTimeout:       defaultReadTimeout,
		writeTimeout:      defaultWriteTimeout,
		idleTimeout:       defaultIdleTimeout,
	}
	if cfg == nil {
		return settings
	}

	if cfg.Port != "" {
		settings.addr = fmt.Sprintf(":%s", cfg.Port)
	}
	settings.readHeaderTimeout = durationOrDefault(cfg.HTTPReadHeaderTimeout, settings.readHeaderTimeout)
	settings.readTimeout = durationOrDefault(cfg.HTTPReadTimeout, settings.readTimeout)
	settings.writeTimeout = durationOrDefault(cfg.HTTPWriteTimeout, settings.writeTimeout)
	settings.idleTimeout = durationOrDefault(cfg.HTTPIdleTimeout, settings.idleTimeout)

	return settings
}

func durationOrDefault(value, fallback time.Duration) time.Duration {
	if value > 0 {
		return value
	}
	return fallback
}

// Start binds the configured TCP address and serves HTTP requests until Stop is called.
func (s *server) Start() error {
	ln, err := net.Listen("tcp", s.srv.Addr)
	if err != nil {
		return fmt.Errorf("listening on %s: %w", s.srv.Addr, err)
	}

	boundAddr := ln.Addr().String()
	s.mu.Lock()
	s.addr = boundAddr
	s.mu.Unlock()

	s.logger.Info("http server started", "addr", boundAddr)

	if err := s.srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serving http requests: %w", err)
	}

	return nil
}

// Stop gracefully shuts down the HTTP server using the provided context.
// If graceful shutdown fails, it forces Close so Start unblocks promptly.
func (s *server) Stop(ctx context.Context) error {
	s.logger.Info("shutting down http server", "addr", s.Addr())

	if err := s.srv.Shutdown(ctx); err != nil {
		closeErr := s.srv.Close()
		return errors.Join(fmt.Errorf("shutting down http server: %w", err), closeErr)
	}

	return nil
}

// Addr returns the server listen address (updated with the bound address once started).
func (s *server) Addr() string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.addr
}

// Router returns the configured chi.Mux router.
func (s *server) Router() *chi.Mux {
	return s.router
}
