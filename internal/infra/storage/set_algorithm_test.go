package storage

import (
	"context"
	"sync"
	"testing"

	"github.com/Berchon/rate-limiter/internal/business/entity"
	"github.com/Berchon/rate-limiter/internal/business/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInMemoryStore_SetAlgorithm(t *testing.T) {
	ctx := context.Background()
	key := *entity.NewLimiterKey("ip", "198.51.100.7")

	t.Run("switches algorithm and rejects unsupported ones", func(t *testing.T) {
		store := NewInMemoryStore()
		assert.IsType(t, &fixedWindowStrategy{}, store.strategy)

		require.NoError(t, store.SetAlgorithm(service.AlgorithmSlidingWindow))
		assert.IsType(t, &slidingWindowStrategy{}, store.strategy)

		err := store.SetAlgorithm(service.Algorithm("leaky_bucket"))
		require.ErrorContains(t, err, "unsupported rate-limit algorithm")
		assert.IsType(t, &slidingWindowStrategy{}, store.strategy, "failed switch must keep previous algorithm")
	})

	t.Run("discards old counters but keeps active blocks", func(t *testing.T) {
		store := NewInMemoryStore()

		_, err := store.AddRequest(ctx, key, 0, 2, 60, 30)
		require.NoError(t, err)
		require.True(t, store.strategy.hasState(key.String()))
		require.NoError(t, store.Block(ctx, *entity.NewLimiterKey("ip", "203.0.113.50"), 30))

		require.NoError(t, store.SetAlgorithm(service.AlgorithmSlidingWindow))

		assert.False(t, store.strategy.hasState(key.String()), "counters of the previous algorithm are dropped")
		status, err := store.IsBlocked(ctx, *entity.NewLimiterKey("ip", "203.0.113.50"))
		require.NoError(t, err)
		assert.True(t, status.Blocked, "active blocks survive an algorithm switch")
	})

	t.Run("enforces limits with the new algorithm immediately", func(t *testing.T) {
		store := NewInMemoryStore()
		require.NoError(t, store.SetAlgorithm(service.AlgorithmSlidingWindow))

		for range 2 {
			res, err := store.AddRequest(ctx, key, 0, 2, 60, 30)
			require.NoError(t, err)
			assert.True(t, res.Allowed)
		}
		res, err := store.AddRequest(ctx, key, 0, 2, 60, 30)
		require.NoError(t, err)
		assert.False(t, res.Allowed)
	})

	t.Run("is safe under concurrent switching and requests", func(t *testing.T) {
		store := NewInMemoryStore()
		var wg sync.WaitGroup

		for i := range 20 {
			wg.Add(2)
			go func() {
				defer wg.Done()
				alg := service.AlgorithmFixedWindow
				if i%2 == 0 {
					alg = service.AlgorithmSlidingWindow
				}
				assert.NoError(t, store.SetAlgorithm(alg))
			}()
			go func() {
				defer wg.Done()
				_, err := store.AddRequest(ctx, key, 0, 1000, 60, 30)
				assert.NoError(t, err)
			}()
		}
		wg.Wait()
	})
}
