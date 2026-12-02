package redis

import (
	"context"
	"sync"
	"testing"

	"github.com/Berchon/rate-limiter/internal/business/entity"
	"github.com/Berchon/rate-limiter/internal/business/service"
	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStore_SetAlgorithm(t *testing.T) {
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	t.Run("switches between algorithms and rejects unsupported ones", func(t *testing.T) {
		store := NewStore(client)
		assert.IsType(t, fixedWindowStrategy{}, store.activeStrategy())

		require.NoError(t, store.SetAlgorithm(service.AlgorithmSlidingWindow))
		assert.IsType(t, &slidingWindowStrategy{}, store.activeStrategy())

		require.NoError(t, store.SetAlgorithm(service.AlgorithmFixedWindow))
		assert.IsType(t, fixedWindowStrategy{}, store.activeStrategy())

		err := store.SetAlgorithm(service.Algorithm("token_bucket"))
		require.ErrorContains(t, err, "unsupported rate-limit algorithm")
		assert.IsType(t, fixedWindowStrategy{}, store.activeStrategy(), "failed switch must keep previous algorithm")
	})

	t.Run("new algorithm applies to the next request", func(t *testing.T) {
		store := NewStore(client)
		key := *entity.NewLimiterKey("ip", "198.51.100.7")
		ctx := context.Background()

		require.NoError(t, store.SetAlgorithm(service.AlgorithmSlidingWindow))
		res, err := store.AddRequest(ctx, key, 1_000, 2, 60, 30)
		require.NoError(t, err)
		assert.True(t, res.Allowed)
		assert.True(t, mr.Exists(logKey(key)), "sliding window must keep a request log")
		assert.False(t, mr.Exists(countKey(key)))
	})

	t.Run("is safe under concurrent switching and requests", func(t *testing.T) {
		store := NewStore(client)
		ctx := context.Background()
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
				_, err := store.AddRequest(ctx, *entity.NewLimiterKey("ip", "203.0.113.9"), 1_000, 100, 60, 30)
				assert.NoError(t, err)
			}()
		}
		wg.Wait()
	})
}
