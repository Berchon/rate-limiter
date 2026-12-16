package integration

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Berchon/rate-limiter/internal/business/entity"
	"github.com/Berchon/rate-limiter/internal/business/service"
	"github.com/Berchon/rate-limiter/internal/business/usecase"
	"github.com/Berchon/rate-limiter/internal/infra/config"
	"github.com/Berchon/rate-limiter/internal/infra/di"
	httpInfra "github.com/Berchon/rate-limiter/internal/infra/http"
	redisStore "github.com/Berchon/rate-limiter/internal/infra/redis"
	"github.com/Berchon/rate-limiter/internal/infra/storage"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type storeFactory struct {
	name string
	new  func(t *testing.T) service.LimiterStore
}

func storeFactories() []storeFactory {
	return []storeFactory{
		{name: "redis/fixed_window", new: func(t *testing.T) service.LimiterStore {
			t.Helper()
			mr := miniredis.RunT(t)
			client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
			t.Cleanup(func() { _ = client.Close() })
			return redisStore.NewStore(client)
		}},
		{name: "redis/sliding_window", new: func(t *testing.T) service.LimiterStore {
			t.Helper()
			mr := miniredis.RunT(t)
			client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
			t.Cleanup(func() { _ = client.Close() })
			store, err := redisStore.NewStoreWithAlgorithm(client, service.AlgorithmSlidingWindow)
			require.NoError(t, err)
			return store
		}},
		{name: "memory/fixed_window", new: func(t *testing.T) service.LimiterStore {
			t.Helper()
			return storage.NewInMemoryStore()
		}},
		{name: "memory/sliding_window", new: func(t *testing.T) service.LimiterStore {
			t.Helper()
			store, err := storage.NewInMemoryStoreWithAlgorithm(service.AlgorithmSlidingWindow)
			require.NoError(t, err)
			return store
		}},
	}
}

func TestStoreContract(t *testing.T) {
	ctx := context.Background()
	key := *entity.NewLimiterKey("ip", "203.0.113.1")

	for _, f := range storeFactories() {
		t.Run(f.name, func(t *testing.T) {
			t.Run("token config round trip", func(t *testing.T) {
				store := f.new(t)
				cfg := entity.NewTokenConfig("round-trip", 5, 10, 3, 30)
				require.NoError(t, store.SaveTokenConfig(ctx, cfg))

				got, err := store.GetConfigByToken(ctx, "round-trip")
				require.NoError(t, err)
				require.NotNil(t, got)
				assert.Equal(t, 10, got.MaxRequests)
				assert.Equal(t, 5*time.Second, got.TimeWindow())
				assert.Equal(t, 3*time.Second, got.BlockedDuration())
				assert.Positive(t, got.TTL())

				missing, err := store.GetConfigByToken(ctx, "missing")
				require.NoError(t, err)
				assert.Nil(t, missing)
			})

			t.Run("explicit block and reset", func(t *testing.T) {
				store := f.new(t)

				status, err := store.IsBlocked(ctx, key)
				require.NoError(t, err)
				assert.False(t, status.Blocked)

				require.NoError(t, store.Block(ctx, key, 30))

				status, err = store.IsBlocked(ctx, key)
				require.NoError(t, err)
				assert.True(t, status.Blocked)
				assert.Positive(t, status.RemainingSeconds)

				require.NoError(t, store.ResetKey(ctx, key))

				status, err = store.IsBlocked(ctx, key)
				require.NoError(t, err)
				assert.False(t, status.Blocked)
			})

			t.Run("rejects without blocking when blockedDuration is zero", func(t *testing.T) {
				store := f.new(t)
				nowMs := time.Now().UnixMilli()

				res, err := store.AddRequest(ctx, key, nowMs, 1, 5, 0)
				require.NoError(t, err)
				assert.True(t, res.Allowed)
				assert.Equal(t, 0, res.Remaining)

				res, err = store.AddRequest(ctx, key, nowMs+100, 1, 5, 0)
				require.NoError(t, err)
				assert.False(t, res.Allowed)
				assert.Equal(t, 0, res.Remaining)
				assert.Positive(t, res.RetryAfterSeconds)

				status, err := store.IsBlocked(ctx, key)
				require.NoError(t, err)
				assert.False(t, status.Blocked)
			})

			t.Run("rejects invalid input", func(t *testing.T) {
				store := f.new(t)
				emptyKey := entity.LimiterKey{}

				assert.Error(t, store.SaveTokenConfig(ctx, nil))
				assert.Error(t, store.SaveTokenConfig(ctx, entity.NewTokenConfig("", 5, 5, 5, 5)))
				assert.Error(t, store.SaveTokenConfig(ctx, entity.NewTokenConfig("zero-max", 5, 0, 5, 5)))
				assert.Error(t, store.SaveTokenConfig(ctx, entity.NewTokenConfig("zero-win", 0, 5, 5, 5)))
				assert.Error(t, store.SaveTokenConfig(ctx, entity.NewTokenConfig("neg-block", 5, 5, -1, 5)))
				assert.Error(t, store.SaveTokenConfig(ctx, entity.NewTokenConfig("zero-ttl", 5, 5, 5, 0)))
				assert.Error(t, store.Block(ctx, emptyKey, 5))
				assert.Error(t, store.Block(ctx, key, 0))
				assert.Error(t, store.Block(ctx, key, entity.MaxPolicySeconds+1))
				assert.Error(t, store.ResetKey(ctx, emptyKey))

				_, err := store.IsBlocked(ctx, emptyKey)
				assert.Error(t, err)

				for _, args := range [][3]int{{0, 5, 5}, {5, 0, 5}, {5, 5, -1}} {
					_, err = store.AddRequest(ctx, key, time.Now().UnixMilli(), args[0], args[1], args[2])
					assert.Error(t, err, "args %v", args)
				}
				_, err = store.AddRequest(ctx, emptyKey, time.Now().UnixMilli(), 5, 5, 5)
				assert.Error(t, err)
			})

			t.Run("honors cancelled contexts consistently across all operations", func(t *testing.T) {
				store := f.new(t)
				cancelled, cancel := context.WithCancel(ctx)
				cancel()

				assert.ErrorIs(t, store.SaveTokenConfig(cancelled, nil), context.Canceled)

				_, err := store.GetConfigByToken(cancelled, "")
				assert.ErrorIs(t, err, context.Canceled)

				_, err = store.AddRequest(cancelled, entity.LimiterKey{}, time.Now().UnixMilli(), 0, 0, -1)
				assert.ErrorIs(t, err, context.Canceled)

				assert.ErrorIs(t, store.Block(cancelled, entity.LimiterKey{}, 0), context.Canceled)

				_, err = store.IsBlocked(cancelled, entity.LimiterKey{})
				assert.ErrorIs(t, err, context.Canceled)

				assert.ErrorIs(t, store.ResetKey(cancelled, entity.LimiterKey{}), context.Canceled)
			})
		})
	}
}

func TestStoreConstructorsRejectUnsupportedAlgorithm(t *testing.T) {
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	_, err := redisStore.NewStoreWithAlgorithm(client, service.Algorithm("token_bucket"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported rate-limit algorithm")

	_, err = storage.NewInMemoryStoreWithAlgorithm(service.Algorithm("token_bucket"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported rate-limit algorithm")
}

func TestUseCaseIsBlocked(t *testing.T) {
	debugLogger := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelDebug}))

	for _, f := range storeFactories() {
		t.Run(f.name, func(t *testing.T) {
			ctx := context.Background()
			store := f.new(t)
			uc := usecase.NewRateLimiterUseCase(store, usecase.RateLimiterConfig{
				IPMaxRequests: 1, IPTimeWindowSec: 5, IPBlockedDuration: 30, EnableTokenLimiting: true, DefaultTokenTTL: 30,
			}, debugLogger)

			now := time.Now()
			blocked, remaining, err := uc.IsBlocked(ctx, *entity.NewLimiterKey("ip", "203.0.113.9"))
			require.NoError(t, err)
			assert.False(t, blocked)
			assert.Equal(t, 0, remaining)

			// Unknown token falls back to IP policy (also exercising debug logging paths).
			decision, err := uc.AllowRequest(ctx, "203.0.113.9", "unknown-token", now)
			require.NoError(t, err)
			assert.True(t, decision.Allowed)

			decision, err = uc.AllowRequest(ctx, "203.0.113.9", "", now)
			require.NoError(t, err)
			assert.False(t, decision.Allowed)

			// Subsequent call hits the active block path.
			decision, err = uc.AllowRequest(ctx, "203.0.113.9", "", now)
			require.NoError(t, err)
			assert.False(t, decision.Allowed)

			blocked, remaining, err = uc.IsBlocked(ctx, *entity.NewLimiterKey("ip", "203.0.113.9"))
			require.NoError(t, err)
			assert.True(t, blocked)
			assert.Positive(t, remaining)

			// Valid token takes precedence over blocked IP.
			tokCfg, err := uc.CreateToken(ctx, 5, 2, 10, 30)
			require.NoError(t, err)
			decision, err = uc.AllowRequest(ctx, "203.0.113.9", tokCfg.Token, now)
			require.NoError(t, err)
			assert.True(t, decision.Allowed)

			for _, params := range [][4]int{{0, 5, 5, 10}, {5, 0, 5, 10}, {5, 5, -1, 10}, {entity.MaxPolicySeconds + 1, 5, 5, 10}} {
				_, err = uc.CreateToken(ctx, params[0], params[1], params[2], params[3])
				assert.Error(t, err, "params %v", params)
			}
		})
	}
}

func TestInMemoryStorePeriodicSweep(t *testing.T) {
	ctx := context.Background()

	for _, alg := range []service.Algorithm{service.AlgorithmFixedWindow, service.AlgorithmSlidingWindow} {
		t.Run(string(alg), func(t *testing.T) {
			clock := newFakeClock()
			store, err := storage.NewInMemoryStoreWithAlgorithm(
				alg,
				storage.WithSweepInterval(10*time.Millisecond),
				storage.WithClock(clock.Now),
			)
			require.NoError(t, err)

			expiredKey := *entity.NewLimiterKey("ip", "203.0.113.71")
			expiredBlockKey := *entity.NewLimiterKey("ip", "203.0.113.72")
			triggerKey := *entity.NewLimiterKey("ip", "203.0.113.73")

			_, err = store.AddRequest(ctx, expiredKey, clock.Now().UnixMilli(), 5, 1, 1)
			require.NoError(t, err)
			require.NoError(t, store.Block(ctx, expiredBlockKey, 1))
			require.NoError(t, store.SaveTokenConfig(ctx, entity.NewTokenConfig("sweep-tok", 1, 5, 1, 1)))

			clock.Advance(expiryMargin(1))

			// Trigger sweep via an unrelated key and verify expired entries are gone.
			res, err := store.AddRequest(ctx, triggerKey, clock.Now().UnixMilli(), 5, 5, 5)
			require.NoError(t, err)
			assert.True(t, res.Allowed)

			st, err := store.IsBlocked(ctx, expiredBlockKey)
			require.NoError(t, err)
			assert.False(t, st.Blocked)

			gotCfg, err := store.GetConfigByToken(ctx, "sweep-tok")
			require.NoError(t, err)
			assert.Nil(t, gotCfg)
		})
	}
}

func TestDependenciesAndServerWiring(t *testing.T) {
	_, err := di.BuildDependencies(nil, discardLogger())
	require.Error(t, err)

	var nilDeps *di.Dependencies
	assert.Nil(t, nilDeps.HTTPHandlers())

	cfg := loadConfigWithOptions(t, "", defaultEnvOptions(config.StorageTypeMemory, config.AlgorithmFixedWindow))

	invalidAlgCfg := *cfg
	invalidAlgCfg.RateLimitAlgorithm = "token_bucket"
	_, err = di.BuildDependencies(&invalidAlgCfg, discardLogger())
	require.Error(t, err)

	defaultAlgCfg := *cfg
	defaultAlgCfg.RateLimitAlgorithm = ""
	defaultDeps, err := di.BuildDependencies(&defaultAlgCfg, discardLogger())
	require.NoError(t, err)
	require.NoError(t, defaultDeps.Close())

	deps, err := di.BuildDependencies(cfg, discardLogger())
	require.NoError(t, err)

	srv := httpInfra.NewServer(cfg, deps.HTTPHandlers(), discardLogger())
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rr := httptest.NewRecorder()
	srv.Router().ServeHTTP(rr, req)
	assert.Equal(t, http.StatusOK, rr.Code)

	nilSrv := httpInfra.NewServer(cfg, nil, discardLogger())
	nilRR := httptest.NewRecorder()
	nilSrv.Router().ServeHTTP(nilRR, httptest.NewRequest(http.MethodGet, "/health", nil))
	assert.Equal(t, http.StatusNotFound, nilRR.Code)

	require.NoError(t, deps.Close())
	require.NoError(t, deps.Close())
}
