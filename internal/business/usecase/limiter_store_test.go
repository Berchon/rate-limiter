package usecase_test

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Berchon/rate-limiter/internal/business/entity"
	"github.com/Berchon/rate-limiter/internal/business/service"
	"github.com/Berchon/rate-limiter/internal/business/usecase"
	redisstore "github.com/Berchon/rate-limiter/internal/infra/redis"
	"github.com/Berchon/rate-limiter/internal/infra/storage"
	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newQuietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestRateLimiterUseCase_ConcurrentOperationsWithInMemoryStore(t *testing.T) {
	store := storage.NewInMemoryStore()
	uc := usecase.NewRateLimiterUseCase(store, usecase.RateLimiterConfig{
		IPMaxRequests:       10,
		IPTimeWindowSec:     60,
		IPBlockedDuration:   30,
		EnableTokenLimiting: true,
		DefaultTokenTTL:     300,
	}, newQuietLogger())

	ctx := context.Background()
	now := time.Now()

	tokCfg, err := uc.CreateToken(ctx, 60, 5, 30, 300)
	require.NoError(t, err)

	const (
		ipRequests    = 30
		tokenRequests = 20
	)

	var (
		ipAllowed    atomic.Int32
		ipRejected   atomic.Int32
		tokAllowed   atomic.Int32
		tokRejected  atomic.Int32
		wg           sync.WaitGroup
		unexpectedMu sync.Mutex
		unexpected   []error
	)

	recordErr := func(err error) {
		unexpectedMu.Lock()
		unexpected = append(unexpected, err)
		unexpectedMu.Unlock()
	}

	for range ipRequests {
		wg.Add(1)
		go func() {
			defer wg.Done()
			dec, callErr := uc.AllowRequest(ctx, "203.0.113.10", "", now)
			if callErr != nil {
				recordErr(callErr)
				return
			}
			if dec.Allowed {
				ipAllowed.Add(1)
			} else {
				ipRejected.Add(1)
			}
		}()
	}

	for range tokenRequests {
		wg.Add(1)
		go func() {
			defer wg.Done()
			dec, callErr := uc.AllowRequest(ctx, "203.0.113.10", tokCfg.Token, now)
			if callErr != nil {
				recordErr(callErr)
				return
			}
			if dec.Allowed {
				tokAllowed.Add(1)
			} else {
				tokRejected.Add(1)
			}
		}()
	}

	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, callErr := uc.CreateToken(ctx, 10, 5, 10, 60); callErr != nil {
				recordErr(callErr)
			}
			if _, _, callErr := uc.IsBlocked(ctx, *entity.NewLimiterKey("ip", "203.0.113.10")); callErr != nil {
				recordErr(callErr)
			}
		}()
	}

	wg.Wait()

	require.Empty(t, unexpected)
	assert.Equal(t, int32(10), ipAllowed.Load())
	assert.Equal(t, int32(ipRequests-10), ipRejected.Load())
	assert.Equal(t, int32(5), tokAllowed.Load())
	assert.Equal(t, int32(tokenRequests-5), tokRejected.Load())
}

func TestRateLimiterUseCase_RedisOrphanBlockedKeyRecovery(t *testing.T) {
	algorithms := []service.Algorithm{
		service.AlgorithmFixedWindow,
		service.AlgorithmSlidingWindow,
	}

	for _, alg := range algorithms {
		t.Run(string(alg), func(t *testing.T) {
			t.Run("heals orphan blocked key TTL when blockedDuration is positive and unblocks after expiry", func(t *testing.T) {
				mr := miniredis.RunT(t)
				client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
				t.Cleanup(func() { _ = client.Close() })

				store, err := redisstore.NewStoreWithAlgorithm(client, alg)
				require.NoError(t, err)

				uc := usecase.NewRateLimiterUseCase(store, usecase.RateLimiterConfig{
					IPMaxRequests:       3,
					IPTimeWindowSec:     10,
					IPBlockedDuration:   8,
					EnableTokenLimiting: true,
					DefaultTokenTTL:     60,
				}, newQuietLogger())

				require.NoError(t, mr.Set("ip:198.51.100.1:blocked", "1"))
				require.Equal(t, time.Duration(0), mr.TTL("ip:198.51.100.1:blocked"))

				now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
				decision, err := uc.AllowRequest(context.Background(), "198.51.100.1", "", now)
				require.NoError(t, err)
				assert.False(t, decision.Allowed)
				assert.Equal(t, 8, decision.RetryAfterSeconds)
				assert.Greater(t, mr.TTL("ip:198.51.100.1:blocked"), time.Duration(0))

				mr.FastForward(9 * time.Second)
				decision, err = uc.AllowRequest(context.Background(), "198.51.100.1", "", now.Add(9*time.Second))
				require.NoError(t, err)
				assert.True(t, decision.Allowed)
				assert.Equal(t, 2, decision.Remaining)
			})

			t.Run("removes stale orphan blocked key when blockedDuration is zero", func(t *testing.T) {
				mr := miniredis.RunT(t)
				client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
				t.Cleanup(func() { _ = client.Close() })

				store, err := redisstore.NewStoreWithAlgorithm(client, alg)
				require.NoError(t, err)

				uc := usecase.NewRateLimiterUseCase(store, usecase.RateLimiterConfig{
					IPMaxRequests:       3,
					IPTimeWindowSec:     10,
					IPBlockedDuration:   0,
					EnableTokenLimiting: true,
					DefaultTokenTTL:     60,
				}, newQuietLogger())

				require.NoError(t, mr.Set("ip:198.51.100.2:blocked", "1"))

				now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
				decision, err := uc.AllowRequest(context.Background(), "198.51.100.2", "", now)
				require.NoError(t, err)
				assert.True(t, decision.Allowed)
				assert.Equal(t, 2, decision.Remaining)
				assert.False(t, mr.Exists("ip:198.51.100.2:blocked"))
			})
		})
	}
}
