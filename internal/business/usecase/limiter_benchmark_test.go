package usecase_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Berchon/rate-limiter/internal/business/service"
	"github.com/Berchon/rate-limiter/internal/business/usecase"
	redisstore "github.com/Berchon/rate-limiter/internal/infra/redis"
	"github.com/Berchon/rate-limiter/internal/infra/storage"
	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"
)

const (
	benchIPPoolSize     = 64
	benchMaxRequests    = 1_000_000_000
	benchTimeWindowSec  = 60
	benchBlockedSec     = 60
	benchDefaultTokenTT = 300
)

func newBenchmarkIPPool(size int) []string {
	ips := make([]string, size)
	for i := range size {
		ips[i] = fmt.Sprintf("192.0.2.%d", i+1)
	}
	return ips
}

func newBenchmarkRedisStore(b *testing.B, alg service.Algorithm) service.LimiterStore {
	b.Helper()

	var addr string
	if envAddr := os.Getenv("REDIS_BENCH_ADDR"); envAddr != "" {
		addr = envAddr
	} else {
		mr := miniredis.RunT(b)
		addr = mr.Addr()
	}

	client := goredis.NewClient(&goredis.Options{
		Addr: addr,
	})
	b.Cleanup(func() {
		_ = client.Close()
	})

	store, err := redisstore.NewStoreWithAlgorithm(client, alg)
	if err != nil {
		b.Fatalf("creating redis store (%s): %v", alg, err)
	}
	return store
}

func newBenchmarkInMemoryStore(b *testing.B, alg service.Algorithm) service.LimiterStore {
	b.Helper()

	store, err := storage.NewInMemoryStoreWithAlgorithm(alg)
	if err != nil {
		b.Fatalf("creating in-memory store (%s): %v", alg, err)
	}
	return store
}

func runAllowRequestSequential(b *testing.B, uc usecase.RateLimiterUseCase, ips []string) {
	b.Helper()

	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0)
	poolLen := len(ips)

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		decision, err := uc.AllowRequest(ctx, ips[i%poolLen], "", now)
		if err != nil {
			b.Fatalf("AllowRequest failed: %v", err)
		}
		if !decision.Allowed {
			b.Fatalf("expected request to be allowed")
		}
	}
	b.StopTimer()
}

func runAllowRequestParallel(b *testing.B, uc usecase.RateLimiterUseCase, ips []string) {
	b.Helper()

	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0)
	poolLen := uint64(len(ips))
	var counter atomic.Uint64

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			idx := counter.Add(1) % poolLen
			decision, err := uc.AllowRequest(ctx, ips[idx], "", now)
			if err != nil {
				b.Fatalf("AllowRequest failed: %v", err)
			}
			if !decision.Allowed {
				b.Fatalf("expected request to be allowed")
			}
		}
	})
	b.StopTimer()
}

// BenchmarkAllowRequest measures throughput and memory allocations of RateLimiterUseCase.AllowRequest
// across InMemoryStore and RedisStore backends and supported rate-limiting algorithms.
// By default Redis benchmarks run against an embedded miniredis instance; set REDIS_BENCH_ADDR
// (e.g. "localhost:6379") to benchmark against a live Redis server.
func BenchmarkAllowRequest(b *testing.B) {
	ips := newBenchmarkIPPool(benchIPPoolSize)
	discardLogger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := usecase.RateLimiterConfig{
		IPMaxRequests:       benchMaxRequests,
		IPTimeWindowSec:     benchTimeWindowSec,
		IPBlockedDuration:   benchBlockedSec,
		EnableTokenLimiting: false,
		DefaultTokenTTL:     benchDefaultTokenTT,
	}

	backends := []struct {
		name  string
		build func(b *testing.B, alg service.Algorithm) service.LimiterStore
	}{
		{name: "InMemory", build: newBenchmarkInMemoryStore},
		{name: "Redis", build: newBenchmarkRedisStore},
	}

	algorithms := []struct {
		name string
		alg  service.Algorithm
	}{
		{name: "FixedWindow", alg: service.AlgorithmFixedWindow},
		{name: "SlidingWindow", alg: service.AlgorithmSlidingWindow},
	}

	for _, backend := range backends {
		for _, alg := range algorithms {
			b.Run(backend.name+"/"+alg.name+"/Sequential", func(b *testing.B) {
				store := backend.build(b, alg.alg)
				uc := usecase.NewRateLimiterUseCase(store, cfg, discardLogger)
				runAllowRequestSequential(b, uc, ips)
			})

			b.Run(backend.name+"/"+alg.name+"/Parallel", func(b *testing.B) {
				store := backend.build(b, alg.alg)
				uc := usecase.NewRateLimiterUseCase(store, cfg, discardLogger)
				runAllowRequestParallel(b, uc, ips)
			})
		}
	}
}
