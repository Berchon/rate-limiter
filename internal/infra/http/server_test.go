package http

import (
	"context"
	"io"
	"log/slog"
	"net"
	stdhttp "net/http"
	"testing"
	"time"

	"github.com/Berchon/rate-limiter/internal/business/usecase"
	"github.com/Berchon/rate-limiter/internal/infra/config"
	"github.com/Berchon/rate-limiter/internal/infra/http/handler"
	"github.com/Berchon/rate-limiter/internal/infra/http/middleware"
	"github.com/Berchon/rate-limiter/internal/infra/http/routes"
	"github.com/Berchon/rate-limiter/internal/infra/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestHandlers() *routes.Handlers {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	store := storage.NewInMemoryStore()
	uc := usecase.NewRateLimiterUseCase(store, usecase.RateLimiterConfig{
		IPMaxRequests:       5,
		IPTimeWindowSec:     5,
		IPBlockedDuration:   10,
		EnableTokenLimiting: true,
		DefaultTokenTTL:     60,
	}, logger)

	return &routes.Handlers{
		GetHealthHandler:    handler.NewGetHealthHandler(logger),
		GetPingHandler:      handler.NewGetPingHandler(logger),
		CreateAPIKeyHandler: handler.NewCreateAPIKeyHandler(uc, logger),
		PlaygroundHandler:   handler.NewPlaygroundHandler(handler.PlaygroundConfig{}, logger),
		RateLimitMiddleware: middleware.NewRateLimitMiddleware(uc, false, logger),
	}
}

func TestDurationOrDefault(t *testing.T) {
	const fallback = 10 * time.Second

	tests := []struct {
		name  string
		value time.Duration
		want  time.Duration
	}{
		{name: "positive duration overrides fallback", value: time.Nanosecond, want: time.Nanosecond},
		{name: "zero duration falls back to default", value: 0, want: fallback},
		{name: "negative duration falls back to default", value: -5 * time.Second, want: fallback},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, durationOrDefault(tc.value, fallback))
		})
	}
}

func TestResolveServerSettings(t *testing.T) {
	defaults := serverSettings{
		addr:              ":8080",
		readHeaderTimeout: defaultReadHeaderTimeout,
		readTimeout:       defaultReadTimeout,
		writeTimeout:      defaultWriteTimeout,
		idleTimeout:       defaultIdleTimeout,
	}

	tests := []struct {
		name string
		cfg  *config.Config
		want serverSettings
	}{
		{
			name: "nil config returns all defaults",
			cfg:  nil,
			want: defaults,
		},
		{
			name: "empty config returns all defaults",
			cfg:  &config.Config{},
			want: defaults,
		},
		{
			name: "custom port with zero and negative timeouts falls back per field",
			cfg: &config.Config{
				Port:                  "9090",
				HTTPReadHeaderTimeout: -1 * time.Second,
				HTTPReadTimeout:       0,
				HTTPWriteTimeout:      20 * time.Second,
				HTTPIdleTimeout:       -5 * time.Second,
			},
			want: serverSettings{
				addr:              ":9090",
				readHeaderTimeout: defaultReadHeaderTimeout,
				readTimeout:       defaultReadTimeout,
				writeTimeout:      20 * time.Second,
				idleTimeout:       defaultIdleTimeout,
			},
		},
		{
			name: "empty port keeps default addr while applying custom timeouts",
			cfg: &config.Config{
				Port:                  "",
				HTTPReadHeaderTimeout: 2 * time.Second,
				HTTPReadTimeout:       4 * time.Second,
				HTTPWriteTimeout:      6 * time.Second,
				HTTPIdleTimeout:       8 * time.Second,
			},
			want: serverSettings{
				addr:              ":8080",
				readHeaderTimeout: 2 * time.Second,
				readTimeout:       4 * time.Second,
				writeTimeout:      6 * time.Second,
				idleTimeout:       8 * time.Second,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, resolveServerSettings(tc.cfg))
		})
	}
}

func TestNewServer_ConfiguresTimeoutsAndDefaults(t *testing.T) {
	handlers := newTestHandlers()

	t.Run("applies configured timeouts and port", func(t *testing.T) {
		cfg := &config.Config{
			Port:                  "9090",
			HTTPReadHeaderTimeout: 3 * time.Second,
			HTTPReadTimeout:       7 * time.Second,
			HTTPWriteTimeout:      12 * time.Second,
			HTTPIdleTimeout:       45 * time.Second,
		}

		srv := NewServer(cfg, handlers, slog.New(slog.NewTextHandler(io.Discard, nil)))
		concrete, ok := srv.(*server)
		require.True(t, ok)

		assert.Equal(t, ":9090", srv.Addr())
		assert.NotNil(t, srv.Router())
		assert.Nil(t, handlers.Logger, "NewServer must not mutate caller handlers struct")
		assert.Equal(t, 3*time.Second, concrete.srv.ReadHeaderTimeout)
		assert.Equal(t, 7*time.Second, concrete.srv.ReadTimeout)
		assert.Equal(t, 12*time.Second, concrete.srv.WriteTimeout)
		assert.Equal(t, 45*time.Second, concrete.srv.IdleTimeout)
	})

	t.Run("falls back to safe defaults when config, handlers, and logger are nil", func(t *testing.T) {
		srv := NewServer(nil, nil, nil)
		concrete, ok := srv.(*server)
		require.True(t, ok)

		assert.Equal(t, ":8080", srv.Addr())
		assert.Equal(t, defaultReadHeaderTimeout, concrete.srv.ReadHeaderTimeout)
		assert.Equal(t, defaultReadTimeout, concrete.srv.ReadTimeout)
		assert.Equal(t, defaultWriteTimeout, concrete.srv.WriteTimeout)
		assert.Equal(t, defaultIdleTimeout, concrete.srv.IdleTimeout)
	})
}

func TestServer_StartAndStopLifecycle(t *testing.T) {
	handlers := newTestHandlers()
	cfg := &config.Config{
		Port:                  "0",
		HTTPReadHeaderTimeout: 2 * time.Second,
		HTTPReadTimeout:       5 * time.Second,
		HTTPWriteTimeout:      5 * time.Second,
		HTTPIdleTimeout:       10 * time.Second,
	}

	srv := NewServer(cfg, handlers, slog.New(slog.NewTextHandler(io.Discard, nil)))

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Start()
	}()
	t.Cleanup(func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Stop(stopCtx)
	})

	require.Eventually(t, func() bool {
		return srv.Addr() != ":0"
	}, 2*time.Second, 10*time.Millisecond, "server did not bind to an ephemeral port")

	client := &stdhttp.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://" + srv.Addr() + "/health")
	require.NoError(t, err)
	defer func() {
		_ = resp.Body.Close()
	}()
	assert.Equal(t, stdhttp.StatusOK, resp.StatusCode)

	stopCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	require.NoError(t, srv.Stop(stopCtx))
	require.NoError(t, <-errCh)
}

func TestServer_Start_InvalidAddress(t *testing.T) {
	handlers := newTestHandlers()
	cfg := &config.Config{
		Port: "99999",
	}

	srv := NewServer(cfg, handlers, slog.New(slog.NewTextHandler(io.Discard, nil)))
	err := srv.Start()

	require.Error(t, err)
	assert.Contains(t, err.Error(), "listening on :99999")
}

func TestServer_Start_PortAlreadyInUse(t *testing.T) {
	occupied, err := net.Listen("tcp", ":0") //nolint:gosec // Test intentionally binds wildcard address to collide with server.Start().
	require.NoError(t, err)
	t.Cleanup(func() { _ = occupied.Close() })

	_, port, err := net.SplitHostPort(occupied.Addr().String())
	require.NoError(t, err)

	handlers := newTestHandlers()
	srv := NewServer(&config.Config{Port: port}, handlers, slog.New(slog.NewTextHandler(io.Discard, nil)))

	err = srv.Start()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "listening on :"+port)
}

func TestServer_Stop_EdgeCases(t *testing.T) {
	t.Run("Stop before Start and repeated Stop calls succeed cleanly", func(t *testing.T) {
		handlers := newTestHandlers()
		srv := NewServer(&config.Config{Port: "0"}, handlers, slog.New(slog.NewTextHandler(io.Discard, nil)))

		require.NoError(t, srv.Stop(context.Background()))
		require.NoError(t, srv.Stop(context.Background()))
	})

	t.Run("Stop returns wrapped DeadlineExceeded and forces Start to exit when in-flight request stalls", func(t *testing.T) {
		handlers := newTestHandlers()
		srv := NewServer(&config.Config{Port: "0"}, handlers, slog.New(slog.NewTextHandler(io.Discard, nil)))

		inHandler := make(chan struct{})
		releaseHandler := make(chan struct{})
		t.Cleanup(func() { close(releaseHandler) })

		srv.Router().Get("/slow", func(w stdhttp.ResponseWriter, _ *stdhttp.Request) {
			close(inHandler)
			<-releaseHandler
			w.WriteHeader(stdhttp.StatusOK)
		})

		startErrCh := make(chan error, 1)
		go func() {
			startErrCh <- srv.Start()
		}()
		t.Cleanup(func() {
			stopCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = srv.Stop(stopCtx)
		})

		require.Eventually(t, func() bool {
			return srv.Addr() != ":0"
		}, 2*time.Second, 10*time.Millisecond)

		reqDone := make(chan struct{})
		go func() {
			defer close(reqDone)
			client := &stdhttp.Client{Timeout: 2 * time.Second}
			resp, err := client.Get("http://" + srv.Addr() + "/slow")
			if err == nil {
				_ = resp.Body.Close()
			}
		}()

		select {
		case <-inHandler:
		case <-reqDone:
			t.Fatal("slow request finished before entering handler")
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for slow request to enter handler")
		}

		stopCtx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
		defer cancel()

		stopErr := srv.Stop(stopCtx)
		require.ErrorIs(t, stopErr, context.DeadlineExceeded)
		assert.ErrorContains(t, stopErr, "shutting down http server")

		select {
		case startErr := <-startErrCh:
			require.NoError(t, startErr)
		case <-time.After(2 * time.Second):
			t.Fatal("Start did not unblock after Stop timed out")
		}

		<-reqDone
	})
}
