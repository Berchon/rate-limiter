package di

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Berchon/rate-limiter/internal/business/service"
	"github.com/Berchon/rate-limiter/internal/infra/config"
	"github.com/Berchon/rate-limiter/internal/infra/http/handler"
	"github.com/alicebob/miniredis/v2"
	redis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubCloser struct {
	err        error
	closeCount int
}

func (s *stubCloser) Close() error {
	s.closeCount++
	return s.err
}

func baseConfig(storageType string) *config.Config {
	return &config.Config{
		Port:                    "8080",
		StorageType:             storageType,
		RateLimitAlgorithm:      config.AlgorithmFixedWindow,
		RateByIPTimeWindow:      5,
		RateByIPMaxRequests:     2,
		RateByIPBlockedDuration: 30,
		EnableTokenLimiting:     true,
		DefaultTokenTTL:         60,
	}
}

func TestBuildDependencies(t *testing.T) {
	t.Run("returns error when config is nil", func(t *testing.T) {
		deps, err := BuildDependencies(nil, slog.New(slog.NewTextHandler(io.Discard, nil)))

		require.Error(t, err)
		assert.Nil(t, deps)
		assert.Contains(t, err.Error(), "config cannot be nil")
	})

	t.Run("builds dependencies with in-memory storage", func(t *testing.T) {
		cfg := baseConfig(config.StorageTypeMemory)

		deps, err := BuildDependencies(cfg, nil)
		require.NoError(t, err)
		require.NotNil(t, deps)
		t.Cleanup(func() { assert.NoError(t, deps.Close()) })
		assert.NotNil(t, deps.GetHealthHandler)
		assert.NotNil(t, deps.GetPingHandler)
		assert.NotNil(t, deps.CreateAPIKeyHandler)
		assert.NotNil(t, deps.PlaygroundHandler)
		assert.NotNil(t, deps.RateLimitMiddleware)

		req := httptest.NewRequest(http.MethodPost, "/api-key", strings.NewReader(`{"time_window":5,"max_requests":3,"blocked_duration":10,"token_ttl":0}`))
		rec := httptest.NewRecorder()
		deps.CreateAPIKeyHandler.Handle(rec, req)
		assert.Equal(t, http.StatusCreated, rec.Code)
	})

	t.Run("supports WithClock option and ignores nil options or nil clock", func(t *testing.T) {
		cfg := baseConfig(config.StorageTypeMemory)
		fixedNow := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

		deps, err := BuildDependencies(cfg, nil, nil, WithClock(nil), WithClock(func() time.Time { return fixedNow }))
		require.NoError(t, err)
		require.NotNil(t, deps)
		t.Cleanup(func() { assert.NoError(t, deps.Close()) })

		next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.RemoteAddr = "192.0.2.10:1234"
		deps.RateLimitMiddleware.Handle(next).ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("builds dependencies with redis storage and closes client", func(t *testing.T) {
		mr := miniredis.RunT(t)

		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, nil))

		cfg := baseConfig(config.StorageTypeRedis)
		cfg.RedisURL = "redis://" + mr.Addr() + "/0"

		deps, err := BuildDependencies(cfg, logger)
		require.NoError(t, err)
		require.NotNil(t, deps)
		assert.NotNil(t, deps.closer)
		assert.Contains(t, logBuf.String(), "redis connection verified")

		req := httptest.NewRequest(http.MethodPost, "/api-key", strings.NewReader(`{"time_window":5,"max_requests":3,"blocked_duration":10,"token_ttl":60}`))
		rec := httptest.NewRecorder()
		deps.CreateAPIKeyHandler.Handle(rec, req)
		assert.Equal(t, http.StatusCreated, rec.Code)

		require.NoError(t, deps.Close())
	})

	t.Run("logs warning when redis ping fails at startup without failing build", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		closedAddr := ln.Addr().String()
		require.NoError(t, ln.Close())

		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, nil))

		cfg := baseConfig(config.StorageTypeRedis)
		cfg.RedisURL = "redis://default:super-secret-pass@" + closedAddr + "/0"

		deps, err := BuildDependencies(cfg, logger)
		require.NoError(t, err)
		require.NotNil(t, deps)
		defer func() {
			require.NoError(t, deps.Close())
		}()

		assert.Contains(t, logBuf.String(), "redis ping failed during startup")
		assert.NotContains(t, logBuf.String(), "super-secret-pass")
	})

	t.Run("returns error on invalid REDIS_URL without leaking credentials", func(t *testing.T) {
		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, nil))

		cfg := baseConfig(config.StorageTypeRedis)
		cfg.RedisURL = "http://user:top-secret-password@localhost:6379/0"

		deps, err := BuildDependencies(cfg, logger)

		require.Error(t, err)
		assert.Nil(t, deps)
		assert.Contains(t, err.Error(), "invalid REDIS_URL")
		assert.NotContains(t, err.Error(), "top-secret-password")
		assert.NotContains(t, logBuf.String(), "top-secret-password")
	})

	t.Run("wires FailOpen policy into RateLimitMiddleware on redis outage", func(t *testing.T) {
		tests := []struct {
			name       string
			failOpen   bool
			wantStatus int
		}{
			{name: "fail-closed returns 503", failOpen: false, wantStatus: http.StatusServiceUnavailable},
			{name: "fail-open allows request with 200", failOpen: true, wantStatus: http.StatusOK},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				mr := miniredis.RunT(t)
				cfg := baseConfig(config.StorageTypeRedis)
				cfg.RedisURL = "redis://" + mr.Addr() + "/0"
				cfg.FailOpen = tc.failOpen

				deps, err := BuildDependencies(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
				require.NoError(t, err)
				t.Cleanup(func() {
					require.NoError(t, deps.Close())
				})

				mr.Close()

				req := httptest.NewRequest(http.MethodGet, "/protected", nil)
				req.RemoteAddr = "192.0.2.10:12345"
				rec := httptest.NewRecorder()

				deps.RateLimitMiddleware.Handle(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(http.StatusOK)
				})).ServeHTTP(rec, req)

				assert.Equal(t, tc.wantStatus, rec.Code)
			})
		}
	})

	t.Run("wires PlaygroundConfig and RateLimiterConfig fields accurately", func(t *testing.T) {
		cfg := &config.Config{
			Port:                    "8080",
			StorageType:             config.StorageTypeMemory,
			RateLimitAlgorithm:      "",
			RateByIPTimeWindow:      12,
			RateByIPMaxRequests:     1,
			RateByIPBlockedDuration: 45,
			EnableTokenLimiting:     false,
			DefaultTokenTTL:         90,
			FailOpen:                true,
		}

		deps, err := BuildDependencies(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, deps.Close()) })

		// Verify PlaygroundConfig exposure via /playground/config.
		pgReq := httptest.NewRequest(http.MethodGet, "/playground/config", nil)
		pgRec := httptest.NewRecorder()
		deps.PlaygroundHandler.Handle(pgRec, pgReq)
		require.Equal(t, http.StatusOK, pgRec.Code)

		var gotPG handler.PlaygroundConfig
		require.NoError(t, json.Unmarshal(pgRec.Body.Bytes(), &gotPG))
		assert.Equal(t, handler.PlaygroundConfig{
			StorageType:             config.StorageTypeMemory,
			RateLimitAlgorithm:      config.AlgorithmFixedWindow,
			FailOpen:                true,
			RateByIPTimeWindow:      12,
			RateByIPMaxRequests:     1,
			RateByIPBlockedDuration: 45,
			EnableTokenLimiting:     false,
			DefaultTokenTTL:         90,
		}, gotPG)

		// Verify DefaultTokenTTL is applied when token_ttl is 0.
		tokReq := httptest.NewRequest(http.MethodPost, "/api-key", strings.NewReader(`{"time_window":10,"max_requests":50,"blocked_duration":5,"token_ttl":0}`))
		tokRec := httptest.NewRecorder()
		deps.CreateAPIKeyHandler.Handle(tokRec, tokReq)
		require.Equal(t, http.StatusCreated, tokRec.Code)

		var tokResp handler.CreateAPIKeyResponse
		require.NoError(t, json.Unmarshal(tokRec.Body.Bytes(), &tokResp))
		createdAt, err := time.Parse(time.RFC3339, tokResp.CreatedAt)
		require.NoError(t, err)
		expiresAt, err := time.Parse(time.RFC3339, tokResp.ExpiresAt)
		require.NoError(t, err)
		assert.Equal(t, 90*time.Second, expiresAt.Sub(createdAt))

		// Verify EnableTokenLimiting=false ignores token and RateByIPBlockedDuration=45 sets Retry-After.
		protected := deps.RateLimitMiddleware.Handle(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))

		r1 := httptest.NewRequest(http.MethodGet, "/protected", nil)
		r1.RemoteAddr = "198.51.100.77:1234"
		r1.Header.Set("API_KEY", tokResp.Token)
		rec1 := httptest.NewRecorder()
		protected.ServeHTTP(rec1, r1)
		assert.Equal(t, http.StatusOK, rec1.Code)
		assert.Equal(t, "1", rec1.Header().Get("X-RateLimit-Limit"))

		r2 := httptest.NewRequest(http.MethodGet, "/protected", nil)
		r2.RemoteAddr = "198.51.100.77:1234"
		r2.Header.Set("API_KEY", tokResp.Token)
		rec2 := httptest.NewRecorder()
		protected.ServeHTTP(rec2, r2)
		assert.Equal(t, http.StatusTooManyRequests, rec2.Code)
		assert.Equal(t, "45", rec2.Header().Get("Retry-After"))
	})

	t.Run("wires sliding_window algorithm into memory and redis backends", func(t *testing.T) {
		mr := miniredis.RunT(t)

		tests := []struct {
			name        string
			storageType string
			redisURL    string
		}{
			{name: "memory", storageType: config.StorageTypeMemory},
			{name: "redis", storageType: config.StorageTypeRedis, redisURL: "redis://" + mr.Addr() + "/0"},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				var logBuf bytes.Buffer
				logger := slog.New(slog.NewTextHandler(&logBuf, nil))

				cfg := baseConfig(tc.storageType)
				cfg.RedisURL = tc.redisURL
				cfg.RateLimitAlgorithm = config.AlgorithmSlidingWindow

				deps, err := BuildDependencies(cfg, logger)
				require.NoError(t, err)
				require.NotNil(t, deps)
				t.Cleanup(func() {
					require.NoError(t, deps.Close())
				})

				assert.Contains(t, logBuf.String(), "algorithm=sliding_window")

				handler := deps.RateLimitMiddleware.Handle(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(http.StatusOK)
				}))

				for i := range cfg.RateByIPMaxRequests {
					req := httptest.NewRequest(http.MethodGet, "/protected", nil)
					req.RemoteAddr = "198.51.100.10:12345"
					rec := httptest.NewRecorder()
					handler.ServeHTTP(rec, req)
					assert.Equal(t, http.StatusOK, rec.Code, "request %d", i+1)
				}

				req := httptest.NewRequest(http.MethodGet, "/protected", nil)
				req.RemoteAddr = "198.51.100.10:12345"
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				assert.Equal(t, http.StatusTooManyRequests, rec.Code)
			})
		}
	})

	t.Run("defaults empty RATE_LIMIT_ALGORITHM to fixed_window", func(t *testing.T) {
		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, nil))

		cfg := baseConfig(config.StorageTypeMemory)
		cfg.RateLimitAlgorithm = ""

		deps, err := BuildDependencies(cfg, logger)
		require.NoError(t, err)
		require.NotNil(t, deps)
		require.NoError(t, deps.Close())
		assert.Contains(t, logBuf.String(), "algorithm=fixed_window")
	})

	t.Run("returns error on unsupported RATE_LIMIT_ALGORITHM", func(t *testing.T) {
		cfg := baseConfig(config.StorageTypeMemory)
		cfg.RateLimitAlgorithm = "token_bucket"

		deps, err := BuildDependencies(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))

		require.Error(t, err)
		assert.Nil(t, deps)
		assert.Contains(t, err.Error(), "unsupported rate-limit algorithm")
	})

	t.Run("returns error on unsupported STORAGE_TYPE", func(t *testing.T) {
		cfg := baseConfig("postgres")

		deps, err := BuildDependencies(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))

		require.Error(t, err)
		assert.Nil(t, deps)
		assert.Contains(t, err.Error(), "unsupported storage type")
	})
}

func TestDependencies_HTTPHandlers(t *testing.T) {
	t.Run("returns nil for nil receiver", func(t *testing.T) {
		var deps *Dependencies
		assert.Nil(t, deps.HTTPHandlers())
	})

	t.Run("projects all wired handlers, middleware, and logger", func(t *testing.T) {
		logger := slog.New(slog.NewTextHandler(io.Discard, nil))
		deps, err := BuildDependencies(baseConfig(config.StorageTypeMemory), logger)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, deps.Close()) })

		handlers := deps.HTTPHandlers()
		require.NotNil(t, handlers)
		assert.Equal(t, deps.GetHealthHandler, handlers.GetHealthHandler)
		assert.Equal(t, deps.GetPingHandler, handlers.GetPingHandler)
		assert.Equal(t, deps.CreateAPIKeyHandler, handlers.CreateAPIKeyHandler)
		assert.Equal(t, deps.PlaygroundHandler, handlers.PlaygroundHandler)
		assert.Equal(t, deps.RateLimitMiddleware, handlers.RateLimitMiddleware)
		assert.Same(t, logger, handlers.Logger)
	})
}

func TestStoreBuildersAndVerifyRedisConnection(t *testing.T) {
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("buildInMemoryStore propagates unsupported algorithm error", func(t *testing.T) {
		store, closer, err := buildInMemoryStore(service.Algorithm("invalid"), nil, discard)
		require.ErrorContains(t, err, "unsupported rate-limit algorithm")
		assert.Nil(t, store)
		assert.Nil(t, closer)
	})

	t.Run("buildRedisStore closes client and returns error on unsupported algorithm", func(t *testing.T) {
		mr := miniredis.RunT(t)
		store, closer, err := buildRedisStore(context.Background(), "redis://"+mr.Addr()+"/0", service.Algorithm("invalid"), discard)
		require.ErrorContains(t, err, "unsupported rate-limit algorithm")
		assert.Nil(t, store)
		assert.Nil(t, closer)
	})

	t.Run("verifyRedisConnection logs warning when context is already canceled", func(t *testing.T) {
		mr := miniredis.RunT(t)
		client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
		t.Cleanup(func() { _ = client.Close() })

		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, nil))

		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()

		verifyRedisConnection(canceledCtx, client, "redis://redacted@host:6379/0", mr.Addr(), logger)
		assert.Contains(t, logBuf.String(), "redis ping failed during startup")
	})
}

func TestDependencies_Close(t *testing.T) {
	t.Run("handles nil dependencies receiver and nil closer safely", func(t *testing.T) {
		var nilDeps *Dependencies
		assert.NoError(t, nilDeps.Close())

		emptyDeps := &Dependencies{}
		assert.NoError(t, emptyDeps.Close())
	})

	t.Run("is idempotent on repeated Close calls without error", func(t *testing.T) {
		closer := &stubCloser{}
		deps := &Dependencies{closer: closer}

		require.NoError(t, deps.Close())
		require.NoError(t, deps.Close())
		assert.Equal(t, 1, closer.closeCount)
	})

	t.Run("wraps closer error and caches result across repeated calls", func(t *testing.T) {
		closer := &stubCloser{err: errors.New("socket close failure")}
		deps := &Dependencies{closer: closer}

		err1 := deps.Close()
		err2 := deps.Close()

		require.Error(t, err1)
		assert.Equal(t, 1, closer.closeCount)
		assert.Equal(t, err1, err2)
		assert.Contains(t, err1.Error(), "closing storage client")
		assert.Contains(t, err1.Error(), "socket close failure")
	})
}
