package storage

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/Berchon/rate-limiter/internal/business/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock(start time.Time) *fakeClock {
	return &fakeClock{now: start}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func newTestStore(t *testing.T) (*InMemoryStore, *fakeClock) {
	t.Helper()
	clock := newFakeClock(time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC))
	return newInMemoryStoreWithClock(clock.Now), clock
}

func TestNewInMemoryStore(t *testing.T) {
	store := NewInMemoryStore()
	require.NotNil(t, store)

	res, err := store.AddRequest(context.Background(), *entity.NewLimiterKey("ip", "127.0.0.1"), 0, 5, 10, 30)
	require.NoError(t, err)
	assert.True(t, res.Allowed)
	assert.Equal(t, 4, res.Remaining)

	fallbackStore := newInMemoryStoreWithClock(nil)
	require.NotNil(t, fallbackStore)
	assert.False(t, fallbackStore.currentTime().IsZero())
}

func TestInMemoryStore_TokenConfig_LifecycleAndLazyExpiration(t *testing.T) {
	ctx := context.Background()

	t.Run("saves and retrieves using raw or prefixed token without mutating stored copy", func(t *testing.T) {
		store, _ := newTestStore(t)

		cfg := entity.NewTokenConfig("abc123", 10, 5, 30, 60)
		require.NoError(t, store.SaveTokenConfig(ctx, cfg))

		// Mutate caller copy to ensure store kept an isolated copy.
		cfg.MaxRequests = 999

		gotRaw, err := store.GetConfigByToken(ctx, "abc123")
		require.NoError(t, err)
		require.NotNil(t, gotRaw)
		assert.Equal(t, "abc123", gotRaw.Token)
		assert.Equal(t, 5, gotRaw.MaxRequests)
		assert.Equal(t, 60, gotRaw.TokenTTLSeconds)

		// Mutate returned copy and verify subsequent read via prefixed key is unaffected.
		gotRaw.MaxRequests = 123

		gotPrefixed, err := store.GetConfigByToken(ctx, "token:abc123")
		require.NoError(t, err)
		require.NotNil(t, gotPrefixed)
		assert.Equal(t, 5, gotPrefixed.MaxRequests)
	})

	t.Run("normalizes prefixed and whitespace-padded tokens on save and get", func(t *testing.T) {
		store, _ := newTestStore(t)

		cfg := entity.NewTokenConfig("  token:prefixed-1  ", 5, 3, 10, 30)
		require.NoError(t, store.SaveTokenConfig(ctx, cfg))

		gotByRaw, err := store.GetConfigByToken(ctx, "  prefixed-1  ")
		require.NoError(t, err)
		require.NotNil(t, gotByRaw)
		assert.Equal(t, "prefixed-1", gotByRaw.Token)
		assert.Equal(t, 3, gotByRaw.MaxRequests)

		gotByPrefixed, err := store.GetConfigByToken(ctx, "  token:prefixed-1  ")
		require.NoError(t, err)
		require.NotNil(t, gotByPrefixed)
		assert.Equal(t, "prefixed-1", gotByPrefixed.Token)
		assert.Equal(t, 3, gotByPrefixed.MaxRequests)
	})

	t.Run("overwrites existing token config and refreshes TTL", func(t *testing.T) {
		store, clock := newTestStore(t)

		initial := entity.NewTokenConfig("updatable", 10, 5, 30, 5)
		require.NoError(t, store.SaveTokenConfig(ctx, initial))

		clock.Advance(3 * time.Second)

		updated := entity.NewTokenConfig("updatable", 20, 50, 15, 30)
		require.NoError(t, store.SaveTokenConfig(ctx, updated))

		// Advance past original 5s TTL; updated 30s TTL must keep it active.
		clock.Advance(4 * time.Second)

		got, err := store.GetConfigByToken(ctx, "updatable")
		require.NoError(t, err)
		require.NotNil(t, got)
		assert.Equal(t, 50, got.MaxRequests)
		assert.Equal(t, 20, got.TimeWindowSeconds)
	})

	t.Run("lazily expires token at TTL boundary without leaking goroutines", func(t *testing.T) {
		store, clock := newTestStore(t)
		beforeGoroutines := runtime.NumGoroutine()

		for i := range 50 {
			cfg := entity.NewTokenConfig(fmt.Sprintf("token:expiring-key-%d", i), 10, 5, 30, 15)
			require.NoError(t, store.SaveTokenConfig(ctx, cfg))
		}

		assert.LessOrEqual(t, runtime.NumGoroutine(), beforeGoroutines+2)

		clock.Advance(14 * time.Second)
		got, err := store.GetConfigByToken(ctx, "expiring-key-0")
		require.NoError(t, err)
		require.NotNil(t, got)

		clock.Advance(999 * time.Millisecond)
		got, err = store.GetConfigByToken(ctx, "expiring-key-0")
		require.NoError(t, err)
		require.NotNil(t, got)

		clock.Advance(1 * time.Millisecond)
		got, err = store.GetConfigByToken(ctx, "expiring-key-0")
		require.NoError(t, err)
		assert.Nil(t, got)

		store.mu.Lock()
		_, stillPresent := store.tokenConfigs["token:expiring-key-0"]
		store.mu.Unlock()
		assert.False(t, stillPresent)
	})

	t.Run("returns nil for missing or empty token", func(t *testing.T) {
		store, _ := newTestStore(t)

		for _, token := range []string{"", "   ", "token:", "token:   ", "does-not-exist"} {
			got, err := store.GetConfigByToken(ctx, token)
			require.NoError(t, err)
			assert.Nil(t, got)
		}
	})
}

func TestInMemoryStore_SaveTokenConfig_ValidationErrors(t *testing.T) {
	store, _ := newTestStore(t)
	ctx := context.Background()

	tests := []struct {
		name            string
		cfg             *entity.TokenConfig
		wantErrContains string
	}{
		{name: "nil config", cfg: nil, wantErrContains: "config cannot be nil"},
		{name: "empty token", cfg: entity.NewTokenConfig("", 10, 5, 10, 60), wantErrContains: "token cannot be empty"},
		{name: "whitespace token", cfg: entity.NewTokenConfig("   ", 10, 5, 10, 60), wantErrContains: "token cannot be empty"},
		{name: "prefix-only token", cfg: entity.NewTokenConfig("token:  ", 10, 5, 10, 60), wantErrContains: "token cannot be empty"},
		{name: "zero maxRequests", cfg: entity.NewTokenConfig("abc", 10, 0, 10, 60), wantErrContains: "maxRequests must be positive"},
		{name: "negative maxRequests", cfg: entity.NewTokenConfig("abc", 10, -1, 10, 60), wantErrContains: "maxRequests must be positive"},
		{name: "zero timeWindowSec", cfg: entity.NewTokenConfig("abc", 0, 5, 10, 60), wantErrContains: "timeWindowSec must be positive"},
		{name: "negative timeWindowSec", cfg: entity.NewTokenConfig("abc", -5, 5, 10, 60), wantErrContains: "timeWindowSec must be positive"},
		{name: "negative blockedDuration", cfg: entity.NewTokenConfig("abc", 10, 5, -1, 60), wantErrContains: "blockedDuration cannot be negative"},
		{name: "zero TTL", cfg: entity.NewTokenConfig("abc", 10, 5, 10, 0), wantErrContains: "token TTL must be positive"},
		{name: "negative TTL", cfg: entity.NewTokenConfig("abc", 10, 5, 10, -5), wantErrContains: "token TTL must be positive"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := store.SaveTokenConfig(ctx, tc.cfg)
			require.Error(t, err)
			assert.ErrorContains(t, err, tc.wantErrContains)
		})
	}
}

func TestInMemoryStore_AddRequest_ValidationErrors(t *testing.T) {
	store, _ := newTestStore(t)
	ctx := context.Background()
	validKey := *entity.NewLimiterKey("ip", "127.0.0.1")

	tests := []struct {
		name            string
		key             entity.LimiterKey
		maxRequests     int
		timeWindowSec   int
		blockedDuration int
		wantErrContains string
	}{
		{name: "empty prefix", key: entity.LimiterKey{Prefix: "", Value: "127.0.0.1"}, maxRequests: 1, timeWindowSec: 1, blockedDuration: 1, wantErrContains: "prefix and value must be non-empty"},
		{name: "whitespace prefix", key: entity.LimiterKey{Prefix: "   ", Value: "127.0.0.1"}, maxRequests: 1, timeWindowSec: 1, blockedDuration: 1, wantErrContains: "prefix and value must be non-empty"},
		{name: "empty value", key: entity.LimiterKey{Prefix: "ip", Value: ""}, maxRequests: 1, timeWindowSec: 1, blockedDuration: 1, wantErrContains: "prefix and value must be non-empty"},
		{name: "whitespace value", key: entity.LimiterKey{Prefix: "ip", Value: "  "}, maxRequests: 1, timeWindowSec: 1, blockedDuration: 1, wantErrContains: "prefix and value must be non-empty"},
		{name: "zero maxRequests", key: validKey, maxRequests: 0, timeWindowSec: 1, blockedDuration: 1, wantErrContains: "maxRequests must be positive"},
		{name: "negative maxRequests", key: validKey, maxRequests: -1, timeWindowSec: 1, blockedDuration: 1, wantErrContains: "maxRequests must be positive"},
		{name: "zero timeWindowSec", key: validKey, maxRequests: 1, timeWindowSec: 0, blockedDuration: 1, wantErrContains: "timeWindowSec must be positive"},
		{name: "negative timeWindowSec", key: validKey, maxRequests: 1, timeWindowSec: -2, blockedDuration: 1, wantErrContains: "timeWindowSec must be positive"},
		{name: "negative blockedDuration", key: validKey, maxRequests: 1, timeWindowSec: 1, blockedDuration: -1, wantErrContains: "blockedDuration cannot be negative"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := store.AddRequest(ctx, tc.key, 0, tc.maxRequests, tc.timeWindowSec, tc.blockedDuration)
			require.Error(t, err)
			assert.ErrorContains(t, err, tc.wantErrContains)
		})
	}
}

func TestInMemoryStore_BlockAndIsBlocked(t *testing.T) {
	store, clock := newTestStore(t)
	ctx := context.Background()
	key := *entity.NewLimiterKey("ip", "192.168.0.2")

	status, err := store.IsBlocked(ctx, key)
	require.NoError(t, err)
	assert.False(t, status.Blocked)
	assert.Equal(t, 0, status.RemainingSeconds)

	require.NoError(t, store.Block(ctx, key, 20))

	clock.Advance(3400 * time.Millisecond)
	status, err = store.IsBlocked(ctx, key)
	require.NoError(t, err)
	assert.True(t, status.Blocked)
	assert.Equal(t, 17, status.RemainingSeconds)

	// Sub-second remaining (500ms) must ceil to 1s.
	clock.Advance(16100 * time.Millisecond)
	status, err = store.IsBlocked(ctx, key)
	require.NoError(t, err)
	assert.True(t, status.Blocked)
	assert.Equal(t, 1, status.RemainingSeconds)

	// Exact expiration must lazily evict entry from s.blocked.
	clock.Advance(500 * time.Millisecond)
	status, err = store.IsBlocked(ctx, key)
	require.NoError(t, err)
	assert.False(t, status.Blocked)
	assert.Equal(t, 0, status.RemainingSeconds)

	store.mu.Lock()
	_, stillPresent := store.blocked[key.String()]
	store.mu.Unlock()
	assert.False(t, stillPresent)

	require.ErrorContains(t, store.Block(ctx, entity.LimiterKey{}, 10), "prefix and value must be non-empty")
	require.ErrorContains(t, store.Block(ctx, key, 0), "duration must be positive")
	require.ErrorContains(t, store.Block(ctx, key, -5), "duration must be positive")
	_, err = store.IsBlocked(ctx, entity.LimiterKey{Prefix: "ip", Value: ""})
	require.ErrorContains(t, err, "prefix and value must be non-empty")

	t.Run("explicit Block clears active window state and overwrites existing block duration", func(t *testing.T) {
		store, clock := newTestStore(t)
		k := *entity.NewLimiterKey("ip", "192.168.0.22")

		// Exhaust window (30s) then explicitly block for shorter duration (5s).
		res, err := store.AddRequest(ctx, k, 0, 1, 30, 0)
		require.NoError(t, err)
		require.True(t, res.Allowed)

		require.NoError(t, store.Block(ctx, k, 20))
		require.NoError(t, store.Block(ctx, k, 5))

		store.mu.Lock()
		hasWindowState := store.strategy.hasState(k.String())
		store.mu.Unlock()
		assert.False(t, hasWindowState)

		st, err := store.IsBlocked(ctx, k)
		require.NoError(t, err)
		assert.True(t, st.Blocked)
		assert.Equal(t, 5, st.RemainingSeconds)

		// Once 5s block expires, caller gets fresh quota without hitting stale 30s window.
		clock.Advance(5 * time.Second)
		res, err = store.AddRequest(ctx, k, 0, 1, 30, 5)
		require.NoError(t, err)
		assert.True(t, res.Allowed)
		assert.Equal(t, 0, res.Remaining)
	})
}

func TestInMemoryStore_ResetKey(t *testing.T) {
	store, _ := newTestStore(t)
	ctx := context.Background()
	tokenKey := *entity.NewLimiterKey("token", "my-api-token")

	cfg := entity.NewTokenConfig("my-api-token", 10, 5, 30, 60)
	require.NoError(t, store.SaveTokenConfig(ctx, cfg))

	_, err := store.AddRequest(ctx, tokenKey, 0, 5, 10, 30)
	require.NoError(t, err)
	require.NoError(t, store.ResetKey(ctx, tokenKey))

	gotCfg, err := store.GetConfigByToken(ctx, "my-api-token")
	require.NoError(t, err)
	assert.Nil(t, gotCfg)

	// Verify ResetKey also clears active blocks and is idempotent on missing keys.
	require.NoError(t, store.Block(ctx, tokenKey, 30))
	require.NoError(t, store.ResetKey(ctx, tokenKey))
	require.NoError(t, store.ResetKey(ctx, *entity.NewLimiterKey("ip", "192.0.2.99")))

	status, err := store.IsBlocked(ctx, tokenKey)
	require.NoError(t, err)
	assert.False(t, status.Blocked)

	res, err := store.AddRequest(ctx, tokenKey, 0, 5, 10, 30)
	require.NoError(t, err)
	assert.True(t, res.Allowed)
	assert.Equal(t, 4, res.Remaining)

	require.ErrorContains(t, store.ResetKey(ctx, entity.LimiterKey{Prefix: "", Value: "x"}), "prefix and value must be non-empty")
}

func TestInMemoryStore_ContextCancellation(t *testing.T) {
	store, _ := newTestStore(t)
	key := *entity.NewLimiterKey("ip", "127.0.0.1")
	cfg := entity.NewTokenConfig("tok", 10, 5, 30, 60)

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	expiredCtx, expireCancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer expireCancel()

	cases := []struct {
		name    string
		ctx     context.Context
		wantErr error
	}{
		{name: "context canceled", ctx: canceledCtx, wantErr: context.Canceled},
		{name: "context deadline exceeded", ctx: expiredCtx, wantErr: context.DeadlineExceeded},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.ErrorIs(t, store.SaveTokenConfig(tc.ctx, cfg), tc.wantErr)

			_, err := store.GetConfigByToken(tc.ctx, "tok")
			assert.ErrorIs(t, err, tc.wantErr)

			_, err = store.GetConfigByToken(tc.ctx, "")
			assert.ErrorIs(t, err, tc.wantErr)

			_, err = store.AddRequest(tc.ctx, key, 0, 5, 10, 30)
			assert.ErrorIs(t, err, tc.wantErr)

			assert.ErrorIs(t, store.Block(tc.ctx, key, 10), tc.wantErr)

			_, err = store.IsBlocked(tc.ctx, key)
			assert.ErrorIs(t, err, tc.wantErr)

			assert.ErrorIs(t, store.ResetKey(tc.ctx, key), tc.wantErr)
		})
	}
}

func TestInMemoryStore_DurationToSecondsFloor(t *testing.T) {
	assert.Equal(t, 1, durationToSeconds(0))
	assert.Equal(t, 1, durationToSeconds(-time.Second))
	assert.Equal(t, 1, durationToSeconds(50*time.Millisecond))
	assert.Equal(t, 2, durationToSeconds(1001*time.Millisecond))
}

func TestInMemoryStore_ConcurrentAccess(t *testing.T) {
	store, clock := newTestStore(t)
	ctx := context.Background()

	// Mixed concurrent token, request, block, and clock operations to stress mutex protection under -race.
	tokenKey := *entity.NewLimiterKey("token", "concurrent-token")
	cfg := entity.NewTokenConfig("concurrent-token", 10, 5, 30, 60)

	errCh := make(chan error, 60)
	var mixedWG sync.WaitGroup
	mixedWG.Add(42)
	for i := range 42 {
		go func(idx int) {
			defer mixedWG.Done()
			switch idx % 7 {
			case 0:
				if err := store.SaveTokenConfig(ctx, cfg); err != nil {
					errCh <- err
				}
			case 1:
				if _, err := store.GetConfigByToken(ctx, "concurrent-token"); err != nil {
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
			case 6:
				clock.Advance(2 * time.Second)
			}
		}(i)
	}
	mixedWG.Wait()
	close(errCh)

	for err := range errCh {
		require.NoError(t, err)
	}
}
