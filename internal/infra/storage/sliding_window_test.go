package storage

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Berchon/rate-limiter/internal/business/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newSlidingTestStore(t *testing.T) (*InMemoryStore, *fakeClock) {
	t.Helper()
	clock := newFakeClock(time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC))
	return newInMemoryStore(newSlidingWindowStrategy(), clock.Now), clock
}

func TestInMemoryStore_SlidingWindow_AddRequest(t *testing.T) {
	ctx := context.Background()

	t.Run("prevents boundary bursts across rolling window", func(t *testing.T) {
		store, clock := newSlidingTestStore(t)
		key := *entity.NewLimiterKey("ip", "192.168.10.1")

		res, err := store.AddRequest(ctx, key, 0, 2, 10, 0)
		require.NoError(t, err)
		assert.True(t, res.Allowed)
		assert.Equal(t, 1, res.Remaining)
		assert.Equal(t, int64(10), res.ResetSeconds)
		assert.Equal(t, 0, res.RetryAfterSeconds)

		clock.Advance(9 * time.Second)
		res, err = store.AddRequest(ctx, key, 0, 2, 10, 0)
		require.NoError(t, err)
		assert.True(t, res.Allowed)
		assert.Equal(t, 0, res.Remaining)
		assert.Equal(t, int64(1), res.ResetSeconds)

		clock.Advance(500 * time.Millisecond)
		res, err = store.AddRequest(ctx, key, 0, 2, 10, 0)
		require.NoError(t, err)
		assert.False(t, res.Allowed)
		assert.Equal(t, 0, res.Remaining)
		assert.Equal(t, int64(1), res.ResetSeconds)
		assert.Equal(t, 1, res.RetryAfterSeconds)

		clock.Advance(500 * time.Millisecond)
		res, err = store.AddRequest(ctx, key, 0, 2, 10, 0)
		require.NoError(t, err)
		assert.True(t, res.Allowed)
		assert.Equal(t, 0, res.Remaining)
		assert.Equal(t, int64(9), res.ResetSeconds)

		clock.Advance(500 * time.Millisecond)
		res, err = store.AddRequest(ctx, key, 0, 2, 10, 0)
		require.NoError(t, err)
		assert.False(t, res.Allowed)
		assert.Equal(t, 0, res.Remaining)
		assert.Equal(t, int64(9), res.ResetSeconds)
		assert.Equal(t, 9, res.RetryAfterSeconds)

		clock.Advance(8500 * time.Millisecond)
		res, err = store.AddRequest(ctx, key, 0, 2, 10, 0)
		require.NoError(t, err)
		assert.True(t, res.Allowed)
		assert.Equal(t, 0, res.Remaining)
		assert.Equal(t, int64(1), res.ResetSeconds)
	})

	t.Run("blocks key when limit exceeded and clears log state to avoid re-block loop", func(t *testing.T) {
		store, clock := newSlidingTestStore(t)
		key := *entity.NewLimiterKey("ip", "192.168.10.2")

		for range 2 {
			res, err := store.AddRequest(ctx, key, 0, 2, 30, 5)
			require.NoError(t, err)
			assert.True(t, res.Allowed)
		}

		res, err := store.AddRequest(ctx, key, 0, 2, 30, 5)
		require.NoError(t, err)
		assert.False(t, res.Allowed)
		assert.Equal(t, int64(5), res.ResetSeconds)
		assert.Equal(t, 5, res.RetryAfterSeconds)

		store.mu.Lock()
		hasLog := store.strategy.hasState(key.String())
		store.mu.Unlock()
		assert.False(t, hasLog)

		clock.Advance(4500 * time.Millisecond)
		res, err = store.AddRequest(ctx, key, 0, 2, 30, 5)
		require.NoError(t, err)
		assert.False(t, res.Allowed)
		assert.Equal(t, 1, res.RetryAfterSeconds)

		clock.Advance(500 * time.Millisecond)
		res, err = store.AddRequest(ctx, key, 0, 2, 30, 5)
		require.NoError(t, err)
		assert.True(t, res.Allowed)
		assert.Equal(t, 1, res.Remaining)
		assert.Equal(t, int64(30), res.ResetSeconds)
	})

	t.Run("isolates logs and blocks across distinct keys", func(t *testing.T) {
		store, _ := newSlidingTestStore(t)
		ipA := *entity.NewLimiterKey("ip", "192.168.10.11")
		ipB := *entity.NewLimiterKey("ip", "192.168.10.12")
		tokenKey := *entity.NewLimiterKey("token", "192.168.10.11")

		res, err := store.AddRequest(ctx, ipA, 0, 1, 10, 15)
		require.NoError(t, err)
		assert.True(t, res.Allowed)

		res, err = store.AddRequest(ctx, ipA, 0, 1, 10, 15)
		require.NoError(t, err)
		assert.False(t, res.Allowed)

		res, err = store.AddRequest(ctx, ipB, 0, 1, 10, 15)
		require.NoError(t, err)
		assert.True(t, res.Allowed)

		res, err = store.AddRequest(ctx, tokenKey, 0, 1, 10, 15)
		require.NoError(t, err)
		assert.True(t, res.Allowed)
	})

	t.Run("keeps key blocked beyond time window when block duration exceeds window", func(t *testing.T) {
		store, clock := newSlidingTestStore(t)
		key := *entity.NewLimiterKey("ip", "192.168.10.13")

		res, err := store.AddRequest(ctx, key, 0, 1, 5, 15)
		require.NoError(t, err)
		assert.True(t, res.Allowed)

		res, err = store.AddRequest(ctx, key, 0, 1, 5, 15)
		require.NoError(t, err)
		assert.False(t, res.Allowed)
		assert.Equal(t, 15, res.RetryAfterSeconds)

		clock.Advance(6 * time.Second)
		res, err = store.AddRequest(ctx, key, 0, 1, 5, 15)
		require.NoError(t, err)
		assert.False(t, res.Allowed)
		assert.Equal(t, 9, res.RetryAfterSeconds)
		assert.Equal(t, int64(9), res.ResetSeconds)

		clock.Advance(9 * time.Second)
		res, err = store.AddRequest(ctx, key, 0, 1, 5, 15)
		require.NoError(t, err)
		assert.True(t, res.Allowed)
		assert.Equal(t, 0, res.Remaining)
	})

	t.Run("rejected requests with zero blockedDuration do not pollute the sliding window", func(t *testing.T) {
		store, clock := newSlidingTestStore(t)
		key := *entity.NewLimiterKey("ip", "192.168.10.14")

		res, err := store.AddRequest(ctx, key, 0, 1, 10, 0)
		require.NoError(t, err)
		assert.True(t, res.Allowed)

		clock.Advance(5 * time.Second)
		for expectedRetry := 5; expectedRetry >= 1; expectedRetry-- {
			res, err = store.AddRequest(ctx, key, 0, 1, 10, 0)
			require.NoError(t, err)
			assert.False(t, res.Allowed)
			assert.Equal(t, expectedRetry, res.RetryAfterSeconds)
			clock.Advance(1 * time.Second)
		}

		res, err = store.AddRequest(ctx, key, 0, 1, 10, 0)
		require.NoError(t, err)
		assert.True(t, res.Allowed)
		assert.Equal(t, 0, res.Remaining)
		assert.Equal(t, int64(10), res.ResetSeconds)
	})

	t.Run("resets quota and compacts slice after all entries age out", func(t *testing.T) {
		store, clock := newSlidingTestStore(t)
		key := *entity.NewLimiterKey("ip", "192.168.10.15")

		res, err := store.AddRequest(ctx, key, 0, 2, 10, 0)
		require.NoError(t, err)
		assert.True(t, res.Allowed)

		clock.Advance(2 * time.Second)
		res, err = store.AddRequest(ctx, key, 0, 2, 10, 0)
		require.NoError(t, err)
		assert.True(t, res.Allowed)

		clock.Advance(13 * time.Second)
		res, err = store.AddRequest(ctx, key, 0, 2, 10, 0)
		require.NoError(t, err)
		assert.True(t, res.Allowed)
		assert.Equal(t, 1, res.Remaining)
		assert.Equal(t, int64(10), res.ResetSeconds)

		sw, ok := store.strategy.(*slidingWindowStrategy)
		require.True(t, ok)
		store.mu.Lock()
		log, exists := sw.logs[key.String()]
		logLen := len(log.timestamps)
		store.mu.Unlock()
		require.True(t, exists)
		assert.Equal(t, 1, logLen)
	})

	t.Run("ResetKey clears sliding window log, block state, and token config", func(t *testing.T) {
		store, _ := newSlidingTestStore(t)
		key := *entity.NewLimiterKey("token", "sliding-reset")

		cfg := entity.NewTokenConfig("sliding-reset", 10, 5, 30, 60)
		require.NoError(t, store.SaveTokenConfig(ctx, cfg))

		_, err := store.AddRequest(ctx, key, 0, 5, 10, 30)
		require.NoError(t, err)

		store.mu.Lock()
		assert.True(t, store.strategy.hasState(key.String()))
		store.mu.Unlock()

		require.NoError(t, store.ResetKey(ctx, key))

		store.mu.Lock()
		assert.False(t, store.strategy.hasState(key.String()))
		store.mu.Unlock()

		gotCfg, err := store.GetConfigByToken(ctx, "sliding-reset")
		require.NoError(t, err)
		assert.Nil(t, gotCfg)

		require.NoError(t, store.Block(ctx, key, 30))
		require.NoError(t, store.ResetKey(ctx, key))

		status, err := store.IsBlocked(ctx, key)
		require.NoError(t, err)
		assert.False(t, status.Blocked)

		res, err := store.AddRequest(ctx, key, 0, 5, 10, 30)
		require.NoError(t, err)
		assert.True(t, res.Allowed)
		assert.Equal(t, 4, res.Remaining)
	})

	t.Run("enforces exact 1ms expiry boundary and allows multiple requests at identical timestamp", func(t *testing.T) {
		store, clock := newSlidingTestStore(t)
		key := *entity.NewLimiterKey("ip", "192.168.10.16")

		res1, err := store.AddRequest(ctx, key, 0, 2, 10, 0)
		require.NoError(t, err)
		assert.True(t, res1.Allowed)
		assert.Equal(t, 1, res1.Remaining)

		// Second request at the exact same timestamp must be counted independently.
		res2, err := store.AddRequest(ctx, key, 0, 2, 10, 0)
		require.NoError(t, err)
		assert.True(t, res2.Allowed)
		assert.Equal(t, 0, res2.Remaining)

		clock.Advance(9999 * time.Millisecond)
		res3, err := store.AddRequest(ctx, key, 0, 2, 10, 0)
		require.NoError(t, err)
		assert.False(t, res3.Allowed)
		assert.Equal(t, int64(1), res3.ResetSeconds)

		clock.Advance(1 * time.Millisecond)
		res4, err := store.AddRequest(ctx, key, 0, 2, 10, 0)
		require.NoError(t, err)
		assert.True(t, res4.Allowed)
		assert.Equal(t, 1, res4.Remaining)
		assert.Equal(t, int64(10), res4.ResetSeconds)
	})

	t.Run("maintains sorted timestamps across backwards clock jump so older entries still prune", func(t *testing.T) {
		store, clock := newSlidingTestStore(t)
		key := *entity.NewLimiterKey("ip", "192.168.10.17")

		// Record at t=0, jump backwards to t=-3s, then advance to t=+8s so t=-3s expires while t=0 remains active.
		res1, err := store.AddRequest(ctx, key, 0, 2, 10, 0)
		require.NoError(t, err)
		assert.True(t, res1.Allowed)

		clock.Advance(-3 * time.Second)
		res2, err := store.AddRequest(ctx, key, 0, 2, 10, 0)
		require.NoError(t, err)
		assert.True(t, res2.Allowed)
		assert.Equal(t, 0, res2.Remaining)

		clock.Advance(11 * time.Second)
		res3, err := store.AddRequest(ctx, key, 0, 2, 10, 0)
		require.NoError(t, err)
		assert.True(t, res3.Allowed)
		assert.Equal(t, 0, res3.Remaining)
		assert.Equal(t, int64(2), res3.ResetSeconds)
	})
}

func TestInsertSortedTimestamp(t *testing.T) {
	base := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	t1 := base.Add(1 * time.Second)
	t2 := base.Add(2 * time.Second)
	t3 := base.Add(3 * time.Second)

	tests := []struct {
		name    string
		entries []time.Time
		now     time.Time
		want    []time.Time
	}{
		{name: "empty slice", entries: nil, now: t1, want: []time.Time{t1}},
		{name: "monotonic append at end", entries: []time.Time{t1, t2}, now: t3, want: []time.Time{t1, t2, t3}},
		{name: "equal timestamp at end", entries: []time.Time{t1, t2}, now: t2, want: []time.Time{t1, t2, t2}},
		{name: "backwards jump inserts at front", entries: []time.Time{t2, t3}, now: t1, want: []time.Time{t1, t2, t3}},
		{name: "backwards jump inserts in middle", entries: []time.Time{t1, t3}, now: t2, want: []time.Time{t1, t2, t3}},
		{name: "equal timestamp in middle preserves order", entries: []time.Time{t1, t2, t3}, now: t2, want: []time.Time{t1, t2, t2, t3}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := append([]time.Time(nil), tc.entries...)
			got := insertSortedTimestamp(in, tc.now)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestPruneExpiredTimestamps(t *testing.T) {
	base := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

	t.Run("empty slice returns empty", func(t *testing.T) {
		got := pruneExpiredTimestamps(nil, base)
		assert.Empty(t, got)
	})

	t.Run("keeps all entries when none are expired", func(t *testing.T) {
		entries := []time.Time{base.Add(time.Millisecond), base.Add(time.Second)}
		got := pruneExpiredTimestamps(entries, base)
		assert.Equal(t, entries, got)
	})

	t.Run("prunes exact boundary entry equal to windowStart and clears backing tail", func(t *testing.T) {
		backing := []time.Time{
			base.Add(-time.Second),
			base,
			base.Add(time.Millisecond),
			base.Add(2 * time.Second),
		}
		got := pruneExpiredTimestamps(backing, base)
		assert.Equal(t, []time.Time{base.Add(time.Millisecond), base.Add(2 * time.Second)}, got)
		assert.True(t, backing[2].IsZero(), "compacted tail slot must be zeroed")
		assert.True(t, backing[3].IsZero(), "compacted tail slot must be zeroed")
	})

	t.Run("prunes all entries when all are expired", func(t *testing.T) {
		backing := []time.Time{base.Add(-2 * time.Second), base}
		got := pruneExpiredTimestamps(backing, base)
		assert.Empty(t, got)
		assert.True(t, backing[0].IsZero())
		assert.True(t, backing[1].IsZero())
	})
}

func TestSlidingResetSeconds(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	window := 10 * time.Second

	tests := []struct {
		name   string
		oldest time.Time
		want   int64
	}{
		{name: "oldest equals now returns full window", oldest: now, want: 10},
		{name: "sub-second remaining rounds up", oldest: now.Add(-9500 * time.Millisecond), want: 1},
		{name: "non-positive remaining floors to 1", oldest: now.Add(-12 * time.Second), want: 1},
		{name: "oldest ahead of now clamps to window", oldest: now.Add(5 * time.Second), want: 10},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, slidingResetSeconds(tc.oldest, now, window))
		})
	}
}

func TestSlidingWindowStrategy_NonPositiveMaxRequestsDoesNotPanic(t *testing.T) {
	s := newSlidingWindowStrategy()
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

	allowed, remaining, resetSec := s.record("ip:127.0.0.1", now, 0, 10)
	assert.False(t, allowed)
	assert.Equal(t, 0, remaining)
	assert.Equal(t, int64(10), resetSec)
}

func TestInMemoryStore_SlidingWindow_ConcurrentAccess(t *testing.T) {
	store, _ := newSlidingTestStore(t)
	ctx := context.Background()
	key := *entity.NewLimiterKey("ip", "203.0.113.15")

	const (
		goroutines  = 50
		maxRequests = 10
	)

	var (
		allowedCount atomic.Int32
		blockedCount atomic.Int32
		wg           sync.WaitGroup
	)

	wg.Add(goroutines)
	for range goroutines {
		go func() {
			defer wg.Done()
			res, err := store.AddRequest(ctx, key, 0, maxRequests, 60, 30)
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if res.Allowed {
				allowedCount.Add(1)
			} else {
				blockedCount.Add(1)
			}
		}()
	}
	wg.Wait()

	assert.Equal(t, int32(maxRequests), allowedCount.Load())
	assert.Equal(t, int32(goroutines-maxRequests), blockedCount.Load())
}
