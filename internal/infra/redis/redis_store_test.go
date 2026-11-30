package redis

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Berchon/rate-limiter/internal/business/entity"
	"github.com/Berchon/rate-limiter/internal/business/service"
	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubWindowStrategy struct {
	res []int64
	err error
}

func (s stubWindowStrategy) addRequest(
	_ context.Context,
	_ *goredis.Client,
	_ entity.LimiterKey,
	_ int64,
	_, _, _ int,
) ([]int64, error) {
	return s.res, s.err
}

func newTestStore(t *testing.T) (*miniredis.Miniredis, *goredis.Client, *Store) {
	t.Helper()

	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{
		Addr: mr.Addr(),
	})
	t.Cleanup(func() {
		_ = client.Close()
	})

	return mr, client, NewStore(client)
}

func TestStore_NilClientAndReceiver(t *testing.T) {
	ctx := context.Background()
	key := *entity.NewLimiterKey("ip", "127.0.0.1")
	cfg := entity.NewTokenConfig("tok", 10, 5, 10, 60)

	cases := []struct {
		name  string
		store *Store
	}{
		{name: "nil client", store: NewStore(nil)},
		{name: "nil store receiver", store: nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.ErrorContains(t, tc.store.SaveTokenConfig(ctx, cfg), "redis client cannot be nil")
			_, err := tc.store.GetConfigByToken(ctx, "tok")
			require.ErrorContains(t, err, "redis client cannot be nil")
			_, err = tc.store.AddRequest(ctx, key, 0, 5, 10, 5)
			require.ErrorContains(t, err, "redis client cannot be nil")
			require.ErrorContains(t, tc.store.Block(ctx, key, 5), "redis client cannot be nil")
			_, err = tc.store.IsBlocked(ctx, key)
			require.ErrorContains(t, err, "redis client cannot be nil")
			require.ErrorContains(t, tc.store.ResetKey(ctx, key), "redis client cannot be nil")
		})
	}
}

func TestParseAddRequestResult(t *testing.T) {
	key := *entity.NewLimiterKey("ip", "127.0.0.1")

	cases := []struct {
		name            string
		raw             []int64
		want            service.AddRequestResult
		wantErrContains string
	}{
		{
			name: "allowed result",
			raw:  []int64{1, 4, 10, 0},
			want: service.AddRequestResult{Allowed: true, Remaining: 4, ResetSeconds: 10, RetryAfterSeconds: 0},
		},
		{
			name: "denied result",
			raw:  []int64{0, 0, 15, 15},
			want: service.AddRequestResult{Allowed: false, Remaining: 0, ResetSeconds: 15, RetryAfterSeconds: 15},
		},
		{
			name:            "nil slice",
			raw:             nil,
			wantErrContains: "unexpected result length",
		},
		{
			name:            "empty slice",
			raw:             []int64{},
			wantErrContains: "unexpected result length",
		},
		{
			name:            "too few elements",
			raw:             []int64{1, 2, 3},
			wantErrContains: "unexpected result length",
		},
		{
			name:            "too many elements",
			raw:             []int64{1, 2, 3, 4, 5},
			wantErrContains: "unexpected result length",
		},
		{
			name:            "invalid allowed flag above 1",
			raw:             []int64{2, 0, 10, 0},
			wantErrContains: "invalid allowed flag",
		},
		{
			name:            "negative allowed flag",
			raw:             []int64{-1, 0, 10, 0},
			wantErrContains: "invalid allowed flag",
		},
		{
			name:            "negative remaining",
			raw:             []int64{1, -1, 10, 0},
			wantErrContains: "negative counter in result",
		},
		{
			name:            "negative resetSeconds",
			raw:             []int64{0, 0, -5, 10},
			wantErrContains: "negative counter in result",
		},
		{
			name:            "negative retryAfterSeconds",
			raw:             []int64{0, 0, 10, -2},
			wantErrContains: "negative counter in result",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseAddRequestResult(key, tc.raw)
			if tc.wantErrContains != "" {
				require.Error(t, err)
				assert.ErrorContains(t, err, tc.wantErrContains)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestStore_AddRequest_SharedValidationAndMalformedReply(t *testing.T) {
	t.Run("returns validation errors on invalid arguments", func(t *testing.T) {
		_, _, store := newTestStore(t)
		ctx := context.Background()
		validKey := *entity.NewLimiterKey("ip", "127.0.0.1")

		cases := []struct {
			name            string
			key             entity.LimiterKey
			maxRequests     int
			timeWindowSec   int
			blockedDuration int
			wantErrContains string
		}{
			{name: "empty prefix", key: entity.LimiterKey{Prefix: "", Value: "127.0.0.1"}, maxRequests: 5, timeWindowSec: 10, blockedDuration: 5, wantErrContains: "prefix and value must be non-empty"},
			{name: "whitespace prefix", key: entity.LimiterKey{Prefix: "   ", Value: "127.0.0.1"}, maxRequests: 5, timeWindowSec: 10, blockedDuration: 5, wantErrContains: "prefix and value must be non-empty"},
			{name: "empty value", key: entity.LimiterKey{Prefix: "ip", Value: ""}, maxRequests: 5, timeWindowSec: 10, blockedDuration: 5, wantErrContains: "prefix and value must be non-empty"},
			{name: "whitespace value", key: entity.LimiterKey{Prefix: "ip", Value: "   "}, maxRequests: 5, timeWindowSec: 10, blockedDuration: 5, wantErrContains: "prefix and value must be non-empty"},
			{name: "zero maxRequests", key: validKey, maxRequests: 0, timeWindowSec: 10, blockedDuration: 5, wantErrContains: "maxRequests must be positive"},
			{name: "negative maxRequests", key: validKey, maxRequests: -1, timeWindowSec: 10, blockedDuration: 5, wantErrContains: "maxRequests must be positive"},
			{name: "zero timeWindowSec", key: validKey, maxRequests: 5, timeWindowSec: 0, blockedDuration: 5, wantErrContains: "timeWindowSec must be positive"},
			{name: "negative timeWindowSec", key: validKey, maxRequests: 5, timeWindowSec: -5, blockedDuration: 5, wantErrContains: "timeWindowSec must be positive"},
			{name: "negative blockedDuration", key: validKey, maxRequests: 5, timeWindowSec: 10, blockedDuration: -1, wantErrContains: "blockedDuration cannot be negative"},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := store.AddRequest(ctx, tc.key, 0, tc.maxRequests, tc.timeWindowSec, tc.blockedDuration)
				require.Error(t, err)
				assert.ErrorContains(t, err, tc.wantErrContains)
			})
		}
	})

	t.Run("returns error when strategy yields malformed script reply", func(t *testing.T) {
		_, client, _ := newTestStore(t)
		store := &Store{
			client:   client,
			strategy: stubWindowStrategy{res: []int64{1, 2}},
		}

		_, err := store.AddRequest(context.Background(), *entity.NewLimiterKey("ip", "127.0.0.1"), 0, 5, 10, 5)
		require.ErrorContains(t, err, "unexpected result length 2")
	})
}

func TestStore_SaveAndGetTokenConfig(t *testing.T) {
	t.Run("saves and retrieves token with raw ID", func(t *testing.T) {
		_, _, store := newTestStore(t)
		ctx := context.Background()

		cfg := entity.NewTokenConfig("abc123", 10, 5, 30, 60)
		require.NoError(t, store.SaveTokenConfig(ctx, cfg))

		got, err := store.GetConfigByToken(ctx, "abc123")
		require.NoError(t, err)
		require.NotNil(t, got)
		assert.Equal(t, cfg.Token, got.Token)
		assert.Equal(t, cfg.MaxRequests, got.MaxRequests)
		assert.Equal(t, cfg.TimeWindowSeconds, got.TimeWindowSeconds)
		assert.Equal(t, cfg.BlockedDurationSeconds, got.BlockedDurationSeconds)
		assert.Equal(t, cfg.TokenTTLSeconds, got.TokenTTLSeconds)
	})

	t.Run("overwrites existing token config and refreshes TTL", func(t *testing.T) {
		mr, _, store := newTestStore(t)
		ctx := context.Background()

		initial := entity.NewTokenConfig("updatable", 10, 5, 30, 5)
		require.NoError(t, store.SaveTokenConfig(ctx, initial))

		mr.FastForward(3 * time.Second)

		updated := entity.NewTokenConfig("updatable", 20, 50, 15, 30)
		require.NoError(t, store.SaveTokenConfig(ctx, updated))

		mr.FastForward(4 * time.Second)

		got, err := store.GetConfigByToken(ctx, "updatable")
		require.NoError(t, err)
		require.NotNil(t, got)
		assert.Equal(t, 50, got.MaxRequests)
		assert.Equal(t, 20, got.TimeWindowSeconds)
	})

	t.Run("normalizes prefixed and whitespace-padded tokens on save and get", func(t *testing.T) {
		mr, _, store := newTestStore(t)
		ctx := context.Background()

		cfg := entity.NewTokenConfig("  token:prefixed-1  ", 5, 3, 10, 30)
		require.NoError(t, store.SaveTokenConfig(ctx, cfg))
		assert.True(t, mr.Exists("token:prefixed-1"))

		gotByRaw, err := store.GetConfigByToken(ctx, "  prefixed-1  ")
		require.NoError(t, err)
		require.NotNil(t, gotByRaw)
		assert.Equal(t, "prefixed-1", gotByRaw.Token)
		assert.Equal(t, 3, gotByRaw.MaxRequests)

		gotByPrefixed, err := store.GetConfigByToken(ctx, "token:prefixed-1")
		require.NoError(t, err)
		require.NotNil(t, gotByPrefixed)
		assert.Equal(t, "prefixed-1", gotByPrefixed.Token)
		assert.Equal(t, 3, gotByPrefixed.MaxRequests)
	})

	t.Run("returns nil when token does not exist or normalizes to empty", func(t *testing.T) {
		_, _, store := newTestStore(t)
		ctx := context.Background()

		for _, token := range []string{"non-existent", "", "   ", "token:", "  token:  "} {
			got, err := store.GetConfigByToken(ctx, token)
			require.NoError(t, err)
			assert.Nil(t, got)
		}
	})

	t.Run("expires token config at exact TTL boundary", func(t *testing.T) {
		mr, _, store := newTestStore(t)
		ctx := context.Background()

		cfg := entity.NewTokenConfig("ephemeral", 10, 5, 30, 5)
		require.NoError(t, store.SaveTokenConfig(ctx, cfg))

		mr.FastForward(4999 * time.Millisecond)
		got, err := store.GetConfigByToken(ctx, "ephemeral")
		require.NoError(t, err)
		require.NotNil(t, got)

		mr.FastForward(1 * time.Millisecond)
		got, err = store.GetConfigByToken(ctx, "ephemeral")
		require.NoError(t, err)
		assert.Nil(t, got)
	})

	t.Run("returns validation errors on invalid token config", func(t *testing.T) {
		_, _, store := newTestStore(t)
		ctx := context.Background()

		cases := []struct {
			name            string
			cfg             *entity.TokenConfig
			wantErrContains string
		}{
			{name: "nil config", cfg: nil, wantErrContains: "config cannot be nil"},
			{name: "empty token", cfg: entity.NewTokenConfig("", 10, 5, 10, 60), wantErrContains: "token cannot be empty"},
			{name: "whitespace token", cfg: entity.NewTokenConfig("   ", 10, 5, 10, 60), wantErrContains: "token cannot be empty"},
			{name: "prefix only token", cfg: entity.NewTokenConfig("token:", 10, 5, 10, 60), wantErrContains: "token cannot be empty"},
			{name: "prefix with whitespace token", cfg: entity.NewTokenConfig("  token:  ", 10, 5, 10, 60), wantErrContains: "token cannot be empty"},
			{name: "zero maxRequests", cfg: entity.NewTokenConfig("tok1", 10, 0, 10, 60), wantErrContains: "maxRequests must be positive"},
			{name: "negative maxRequests", cfg: entity.NewTokenConfig("tok1", 10, -1, 10, 60), wantErrContains: "maxRequests must be positive"},
			{name: "zero timeWindowSec", cfg: entity.NewTokenConfig("tok1", 0, 5, 10, 60), wantErrContains: "timeWindowSec must be positive"},
			{name: "negative timeWindowSec", cfg: entity.NewTokenConfig("tok1", -2, 5, 10, 60), wantErrContains: "timeWindowSec must be positive"},
			{name: "negative blockedDuration", cfg: entity.NewTokenConfig("tok1", 10, 5, -1, 60), wantErrContains: "blockedDuration cannot be negative"},
			{name: "zero ttl", cfg: entity.NewTokenConfig("tok1", 10, 5, 10, 0), wantErrContains: "token TTL must be positive"},
			{name: "negative ttl", cfg: entity.NewTokenConfig("tok1", 10, 5, 10, -5), wantErrContains: "token TTL must be positive"},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				err := store.SaveTokenConfig(ctx, tc.cfg)
				require.Error(t, err)
				assert.ErrorContains(t, err, tc.wantErrContains)
			})
		}
	})

	t.Run("returns error on corrupted JSON payload or WRONGTYPE key", func(t *testing.T) {
		mr, _, store := newTestStore(t)
		ctx := context.Background()

		require.NoError(t, mr.Set("token:corrupted", "{not-valid-json"))
		got, err := store.GetConfigByToken(ctx, "corrupted")
		require.Error(t, err)
		assert.Nil(t, got)
		assert.Contains(t, err.Error(), "unmarshaling token config")

		mr.HSet("token:wrongtype", "field", "value")
		got, err = store.GetConfigByToken(ctx, "wrongtype")
		require.Error(t, err)
		assert.Nil(t, got)
		assert.Contains(t, err.Error(), "WRONGTYPE")
	})

	t.Run("propagates context cancellation, deadline exceeded, and redis errors", func(t *testing.T) {
		mr, _, store := newTestStore(t)

		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()

		expiredCtx, expireCancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer expireCancel()

		cfg := entity.NewTokenConfig("tok-ctx", 10, 5, 10, 60)
		for _, tc := range []struct {
			ctx     context.Context
			wantErr error
		}{
			{ctx: canceledCtx, wantErr: context.Canceled},
			{ctx: expiredCtx, wantErr: context.DeadlineExceeded},
		} {
			require.ErrorIs(t, store.SaveTokenConfig(tc.ctx, cfg), tc.wantErr)
			_, err := store.GetConfigByToken(tc.ctx, "tok-ctx")
			require.ErrorIs(t, err, tc.wantErr)
			_, err = store.GetConfigByToken(tc.ctx, "")
			require.ErrorIs(t, err, tc.wantErr)
		}

		mr.Close()
		err := store.SaveTokenConfig(context.Background(), cfg)
		require.Error(t, err)
		_, err = store.GetConfigByToken(context.Background(), "tok-ctx")
		require.Error(t, err)
	})
}

func TestStore_BlockAndIsBlocked(t *testing.T) {
	t.Run("blocks key and reports remaining time until expiration", func(t *testing.T) {
		mr, _, store := newTestStore(t)
		ctx := context.Background()
		key := *entity.NewLimiterKey("ip", "10.10.0.5")

		status, err := store.IsBlocked(ctx, key)
		require.NoError(t, err)
		assert.False(t, status.Blocked)
		assert.Equal(t, 0, status.RemainingSeconds)

		require.NoError(t, store.Block(ctx, key, 5))

		status, err = store.IsBlocked(ctx, key)
		require.NoError(t, err)
		assert.True(t, status.Blocked)
		assert.Equal(t, 5, status.RemainingSeconds)

		mr.FastForward(4500 * time.Millisecond)
		status, err = store.IsBlocked(ctx, key)
		require.NoError(t, err)
		assert.True(t, status.Blocked)
		assert.Equal(t, 1, status.RemainingSeconds)

		mr.FastForward(1 * time.Second)
		status, err = store.IsBlocked(ctx, key)
		require.NoError(t, err)
		assert.False(t, status.Blocked)
		assert.Equal(t, 0, status.RemainingSeconds)
	})

	t.Run("reports blocked when orphan blocked key has no TTL", func(t *testing.T) {
		mr, _, store := newTestStore(t)
		ctx := context.Background()
		key := *entity.NewLimiterKey("ip", "10.10.0.9")

		require.NoError(t, mr.Set(blockedKey(key), "1"))

		status, err := store.IsBlocked(ctx, key)
		require.NoError(t, err)
		assert.True(t, status.Blocked)
		assert.Equal(t, 0, status.RemainingSeconds)
	})

	t.Run("explicit Block clears window keys and overwrites active block duration", func(t *testing.T) {
		mr, _, store := newTestStore(t)
		ctx := context.Background()
		key := *entity.NewLimiterKey("ip", "10.10.0.10")

		res, err := store.AddRequest(ctx, key, 0, 1, 30, 0)
		require.NoError(t, err)
		require.True(t, res.Allowed)
		require.True(t, mr.Exists(countKey(key)))

		_, err = mr.ZAdd(logKey(key), 1, "m1")
		require.NoError(t, err)
		require.True(t, mr.Exists(logKey(key)))

		require.NoError(t, store.Block(ctx, key, 20))
		require.NoError(t, store.Block(ctx, key, 5))

		assert.False(t, mr.Exists(countKey(key)))
		assert.False(t, mr.Exists(logKey(key)))

		status, err := store.IsBlocked(ctx, key)
		require.NoError(t, err)
		assert.True(t, status.Blocked)
		assert.Equal(t, 5, status.RemainingSeconds)

		// After 5s block expires, fresh quota is available without re-block loop from 30s window.
		mr.FastForward(5 * time.Second)
		res, err = store.AddRequest(ctx, key, 0, 1, 30, 5)
		require.NoError(t, err)
		assert.True(t, res.Allowed)
	})

	t.Run("returns validation errors on invalid inputs", func(t *testing.T) {
		_, _, store := newTestStore(t)
		ctx := context.Background()
		validKey := *entity.NewLimiterKey("ip", "10.10.0.6")

		require.ErrorContains(t, store.Block(ctx, entity.LimiterKey{}, 5), "prefix and value must be non-empty")
		require.ErrorContains(t, store.Block(ctx, entity.LimiterKey{Prefix: "   ", Value: "x"}, 5), "prefix and value must be non-empty")
		require.ErrorContains(t, store.Block(ctx, entity.LimiterKey{Prefix: "ip", Value: "   "}, 5), "prefix and value must be non-empty")
		require.ErrorContains(t, store.Block(ctx, validKey, 0), "duration must be positive")
		require.ErrorContains(t, store.Block(ctx, validKey, -3), "duration must be positive")

		_, err := store.IsBlocked(ctx, entity.LimiterKey{})
		require.ErrorContains(t, err, "prefix and value must be non-empty")
		_, err = store.IsBlocked(ctx, entity.LimiterKey{Prefix: "ip", Value: "   "})
		require.ErrorContains(t, err, "prefix and value must be non-empty")
	})

	t.Run("propagates context cancellation, deadline exceeded, and redis errors", func(t *testing.T) {
		mr, _, store := newTestStore(t)
		key := *entity.NewLimiterKey("ip", "10.10.0.7")

		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()

		expiredCtx, expireCancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer expireCancel()

		for _, tc := range []struct {
			ctx     context.Context
			wantErr error
		}{
			{ctx: canceledCtx, wantErr: context.Canceled},
			{ctx: expiredCtx, wantErr: context.DeadlineExceeded},
		} {
			require.ErrorIs(t, store.Block(tc.ctx, key, 5), tc.wantErr)
			_, err := store.IsBlocked(tc.ctx, key)
			require.ErrorIs(t, err, tc.wantErr)
		}

		mr.Close()
		require.Error(t, store.Block(context.Background(), key, 5))
		_, err := store.IsBlocked(context.Background(), key)
		require.Error(t, err)
	})
}

func TestStore_ResetKey(t *testing.T) {
	t.Run("deletes count, blocked, and token config keys", func(t *testing.T) {
		mr, _, store := newTestStore(t)
		ctx := context.Background()
		key := *entity.NewLimiterKey("token", "reset-me")

		cfg := entity.NewTokenConfig("reset-me", 10, 5, 10, 60)
		require.NoError(t, store.SaveTokenConfig(ctx, cfg))
		_, err := store.AddRequest(ctx, key, 0, 5, 10, 10)
		require.NoError(t, err)

		require.True(t, mr.Exists(key.String()))
		require.True(t, mr.Exists(countKey(key)))

		require.NoError(t, store.ResetKey(ctx, key))
		assert.False(t, mr.Exists(key.String()))
		assert.False(t, mr.Exists(countKey(key)))

		require.NoError(t, store.Block(ctx, key, 10))
		require.True(t, mr.Exists(blockedKey(key)))
		require.NoError(t, store.ResetKey(ctx, key))
		assert.False(t, mr.Exists(blockedKey(key)))
	})

	t.Run("is idempotent when key does not exist", func(t *testing.T) {
		_, _, store := newTestStore(t)
		key := *entity.NewLimiterKey("ip", "10.10.0.99")

		require.NoError(t, store.ResetKey(context.Background(), key))
	})

	t.Run("returns validation, context cancellation, deadline exceeded, and redis errors", func(t *testing.T) {
		mr, _, store := newTestStore(t)
		key := *entity.NewLimiterKey("ip", "10.10.0.8")

		require.ErrorContains(t, store.ResetKey(context.Background(), entity.LimiterKey{}), "prefix and value must be non-empty")
		require.ErrorContains(t, store.ResetKey(context.Background(), entity.LimiterKey{Prefix: "ip", Value: "   "}), "prefix and value must be non-empty")

		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()
		require.ErrorIs(t, store.ResetKey(canceledCtx, key), context.Canceled)

		expiredCtx, expireCancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer expireCancel()
		require.ErrorIs(t, store.ResetKey(expiredCtx, key), context.DeadlineExceeded)

		mr.Close()
		require.Error(t, store.ResetKey(context.Background(), key))
	})
}

func TestStore_MixedConcurrentOperations(t *testing.T) {
	_, _, store := newTestStore(t)
	ctx := context.Background()
	tokenKey := *entity.NewLimiterKey("token", "concurrent-redis-tok")
	cfg := entity.NewTokenConfig("concurrent-redis-tok", 10, 5, 10, 60)

	errCh := make(chan error, 36)
	var wg sync.WaitGroup
	wg.Add(36)

	for i := range 36 {
		go func(idx int) {
			defer wg.Done()
			switch idx % 6 {
			case 0:
				if err := store.SaveTokenConfig(ctx, cfg); err != nil {
					errCh <- err
				}
			case 1:
				if _, err := store.GetConfigByToken(ctx, "concurrent-redis-tok"); err != nil {
					errCh <- err
				}
			case 2:
				if _, err := store.AddRequest(ctx, tokenKey, 0, 5, 10, 5); err != nil {
					errCh <- err
				}
			case 3:
				if err := store.Block(ctx, tokenKey, 5); err != nil {
					errCh <- err
				}
			case 4:
				if _, err := store.IsBlocked(ctx, tokenKey); err != nil {
					errCh <- err
				}
			case 5:
				if err := store.ResetKey(ctx, tokenKey); err != nil {
					errCh <- err
				}
			}
		}(i)
	}

	wg.Wait()
	close(errCh)

	for err := range errCh {
		require.NoError(t, err)
	}
}
