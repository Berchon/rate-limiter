package routes

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Berchon/rate-limiter/internal/business/usecase"
	"github.com/Berchon/rate-limiter/internal/infra/http/handler"
	"github.com/Berchon/rate-limiter/internal/infra/http/middleware"
	"github.com/Berchon/rate-limiter/internal/infra/storage"
	"github.com/go-chi/chi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestHandlers(maxRequests int) *Handlers {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	store := storage.NewInMemoryStore()
	uc := usecase.NewRateLimiterUseCase(store, usecase.RateLimiterConfig{
		IPMaxRequests:       maxRequests,
		IPTimeWindowSec:     5,
		IPBlockedDuration:   30,
		EnableTokenLimiting: true,
		DefaultTokenTTL:     60,
	}, logger)

	return &Handlers{
		GetHealthHandler:    handler.NewGetHealthHandler(logger),
		GetPingHandler:      handler.NewGetPingHandler(logger),
		CreateAPIKeyHandler: handler.NewCreateAPIKeyHandler(uc, logger),
		PlaygroundHandler: handler.NewPlaygroundHandler(handler.PlaygroundConfig{
			StorageType:             "memory",
			RateLimitAlgorithm:      "fixed_window",
			RateByIPTimeWindow:      5,
			RateByIPMaxRequests:     maxRequests,
			RateByIPBlockedDuration: 30,
			EnableTokenLimiting:     true,
			DefaultTokenTTL:         60,
		}, logger),
		RateLimitMiddleware: middleware.NewRateLimitMiddleware(uc, false, logger),
		Logger:              logger,
	}
}

type failingResponseWriter struct {
	header     http.Header
	statusCode int
}

func (w *failingResponseWriter) Header() http.Header {
	if w.header == nil {
		w.header = make(http.Header)
	}
	return w.header
}

func (w *failingResponseWriter) WriteHeader(statusCode int) {
	w.statusCode = statusCode
}

func (w *failingResponseWriter) Write([]byte) (int, error) {
	return 0, errors.New("write failed")
}

func TestRegisterRoutes(t *testing.T) {
	t.Run("registers public endpoints and creates router when nil", func(t *testing.T) {
		handlers := newTestHandlers(2)
		router := RegisterRoutes(nil, handlers)
		require.NotNil(t, router)

		tests := []struct {
			name           string
			method         string
			path           string
			expectedStatus int
			expectedField  string
			expectedValue  string
		}{
			{
				name:           "GET /ping",
				method:         http.MethodGet,
				path:           "/ping",
				expectedStatus: http.StatusOK,
				expectedField:  "status",
				expectedValue:  "Pong",
			},
			{
				name:           "GET /health",
				method:         http.MethodGet,
				path:           "/health",
				expectedStatus: http.StatusOK,
				expectedField:  "status",
				expectedValue:  "Healthy",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				req := httptest.NewRequest(tc.method, tc.path, nil)
				rec := httptest.NewRecorder()

				router.ServeHTTP(rec, req)

				require.Equal(t, tc.expectedStatus, rec.Code)
				var payload map[string]string
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
				assert.Equal(t, tc.expectedValue, payload[tc.expectedField])
			})
		}
	})

	t.Run("registers POST /api-key", func(t *testing.T) {
		handlers := newTestHandlers(2)
		router := RegisterRoutes(nil, handlers)

		body := `{"time_window":10,"max_requests":5,"blocked_duration":30,"token_ttl":0}`
		req := httptest.NewRequest(http.MethodPost, "/api-key", strings.NewReader(body))
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)

		require.Equal(t, http.StatusCreated, rec.Code)
		var resp handler.CreateAPIKeyResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		assert.NotEmpty(t, resp.Token)
		assert.Equal(t, 5, resp.MaxRequests)
	})

	t.Run("protects GET /protected with rate-limit middleware", func(t *testing.T) {
		handlers := newTestHandlers(1)
		router := RegisterRoutes(nil, handlers)

		req1 := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req1.RemoteAddr = "192.0.2.10:12345"
		rec1 := httptest.NewRecorder()
		router.ServeHTTP(rec1, req1)

		assert.Equal(t, http.StatusOK, rec1.Code)
		assert.Equal(t, "protected content", rec1.Body.String())
		assert.Equal(t, "1", rec1.Header().Get("X-RateLimit-Limit"))
		assert.Equal(t, "0", rec1.Header().Get("X-RateLimit-Remaining"))
		assert.NotEmpty(t, rec1.Header().Get("X-RateLimit-Reset"))

		req2 := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req2.RemoteAddr = "192.0.2.10:12345"
		rec2 := httptest.NewRecorder()
		router.ServeHTTP(rec2, req2)

		assert.Equal(t, http.StatusTooManyRequests, rec2.Code)
		assert.NotEmpty(t, rec2.Header().Get("Retry-After"))
	})

	t.Run("serves playground routes without consuming rate-limit quota", func(t *testing.T) {
		handlers := newTestHandlers(1)
		router := RegisterRoutes(nil, handlers)

		for _, p := range []string{"/", "/playground", "/playground/config", "/assets/css/theme.css", "/assets/js/main.js"} {
			req := httptest.NewRequest(http.MethodGet, p, nil)
			req.RemoteAddr = "192.0.2.30:12345"
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			assert.Equal(t, http.StatusOK, rec.Code, "path %s", p)
			assert.Empty(t, rec.Header().Get("X-RateLimit-Limit"), "path %s should bypass rate limiter", p)
		}
	})

	t.Run("reuses provided router and omits playground routes when PlaygroundHandler is nil", func(t *testing.T) {
		handlers := newTestHandlers(2)
		handlers.PlaygroundHandler = nil
		handlers.Logger = nil

		existing := chi.NewRouter()
		router := RegisterRoutes(existing, handlers)
		assert.Same(t, existing, router)

		for _, p := range []string{"/", "/playground", "/playground/config", "/assets/js/main.js"} {
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
			assert.Equal(t, http.StatusNotFound, rec.Code, "path %s should return 404 when PlaygroundHandler is nil", p)
		}

		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
		assert.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("handles nil handlers without panicking", func(t *testing.T) {
		var router *chi.Mux
		require.NotPanics(t, func() {
			router = RegisterRoutes(nil, nil)
		})
		require.NotNil(t, router)

		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
		assert.Equal(t, http.StatusNotFound, rec.Code)
	})

	t.Run("keeps /health, /ping, and POST /api-key accessible without rate-limit headers even when IP is blocked", func(t *testing.T) {
		handlers := newTestHandlers(1)
		router := RegisterRoutes(nil, handlers)
		clientAddr := "198.51.100.40:50000"

		// Exhaust IP quota and trigger block on /protected.
		for range 2 {
			req := httptest.NewRequest(http.MethodGet, "/protected", nil)
			req.RemoteAddr = clientAddr
			router.ServeHTTP(httptest.NewRecorder(), req)
		}

		// Confirm IP is actively blocked.
		blockedRec := httptest.NewRecorder()
		blockedReq := httptest.NewRequest(http.MethodGet, "/protected", nil)
		blockedReq.RemoteAddr = clientAddr
		router.ServeHTTP(blockedRec, blockedReq)
		require.Equal(t, http.StatusTooManyRequests, blockedRec.Code)

		// Public endpoints must remain accessible and omit X-RateLimit-* headers.
		for _, tc := range []struct {
			method     string
			path       string
			body       string
			wantStatus int
		}{
			{method: http.MethodGet, path: "/health", wantStatus: http.StatusOK},
			{method: http.MethodGet, path: "/ping", wantStatus: http.StatusOK},
			{method: http.MethodPost, path: "/api-key", body: `{"time_window":10,"max_requests":5,"blocked_duration":30,"token_ttl":60}`, wantStatus: http.StatusCreated},
		} {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			req.RemoteAddr = clientAddr
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			assert.Equal(t, tc.wantStatus, rec.Code, "%s %s", tc.method, tc.path)
			assert.Empty(t, rec.Header().Get("X-RateLimit-Limit"), "%s %s", tc.method, tc.path)
			assert.Empty(t, rec.Header().Get("X-RateLimit-Remaining"), "%s %s", tc.method, tc.path)
			assert.Empty(t, rec.Header().Get("X-RateLimit-Reset"), "%s %s", tc.method, tc.path)
		}
	})

	t.Run("enforces 405 Method Not Allowed and 404 Not Found routing contract", func(t *testing.T) {
		handlers := newTestHandlers(2)
		router := RegisterRoutes(nil, handlers)

		cases := []struct {
			method     string
			path       string
			wantStatus int
		}{
			{method: http.MethodPost, path: "/health", wantStatus: http.StatusMethodNotAllowed},
			{method: http.MethodPost, path: "/ping", wantStatus: http.StatusMethodNotAllowed},
			{method: http.MethodGet, path: "/api-key", wantStatus: http.StatusMethodNotAllowed},
			{method: http.MethodPost, path: "/protected", wantStatus: http.StatusMethodNotAllowed},
			{method: http.MethodPost, path: "/playground/config", wantStatus: http.StatusMethodNotAllowed},
			{method: http.MethodGet, path: "/unknown-route", wantStatus: http.StatusNotFound},
		}

		for _, tc := range cases {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			assert.Equal(t, tc.wantStatus, rec.Code, "%s %s", tc.method, tc.path)
		}
	})
}

func TestHandleProtected(t *testing.T) {
	t.Run("writes 200 OK with plain text content type and body", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		rec := httptest.NewRecorder()

		handleProtected(rec, req, slog.New(slog.NewTextHandler(io.Discard, nil)))

		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "text/plain; charset=utf-8", rec.Header().Get("Content-Type"))
		assert.Equal(t, "protected content", rec.Body.String())
	})

	t.Run("logs response write error to injected logger without panicking", func(t *testing.T) {
		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, nil))
		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		fw := &failingResponseWriter{}

		handleProtected(fw, req, logger)

		assert.Equal(t, http.StatusOK, fw.statusCode)
		assert.Equal(t, "text/plain; charset=utf-8", fw.Header().Get("Content-Type"))
		assert.Contains(t, logBuf.String(), "failed to write protected response")
	})
}
