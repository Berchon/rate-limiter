// Package di wires application dependencies across infrastructure and business layers.
package di

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/Berchon/rate-limiter/internal/business/service"
	"github.com/Berchon/rate-limiter/internal/business/usecase"
	"github.com/Berchon/rate-limiter/internal/infra/config"
	"github.com/Berchon/rate-limiter/internal/infra/http/handler"
	"github.com/Berchon/rate-limiter/internal/infra/http/middleware"
	"github.com/Berchon/rate-limiter/internal/infra/http/routes"
	redisStore "github.com/Berchon/rate-limiter/internal/infra/redis"
	"github.com/Berchon/rate-limiter/internal/infra/storage"
	redis "github.com/redis/go-redis/v9"
)

const redisPingTimeout = 5 * time.Second

// Dependencies holds the wired application handlers, middleware, and resource closers.
type Dependencies struct {
	GetHealthHandler    handler.GetHealthHandler
	GetPingHandler      handler.GetPingHandler
	CreateAPIKeyHandler handler.CreateAPIKeyHandler
	PlaygroundHandler   handler.PlaygroundHandler
	RateLimitMiddleware middleware.RateLimitMiddleware

	logger    *slog.Logger
	closer    io.Closer
	closeOnce sync.Once
	closeErr  error
}

// Option customizes optional behavior when building application dependencies.
type Option func(*buildOptions)

type buildOptions struct {
	now func() time.Time
}

// WithClock overrides the clock used by the in-memory store and HTTP rate-limit middleware.
// A nil function is ignored, keeping the default system clock.
func WithClock(now func() time.Time) Option {
	return func(o *buildOptions) {
		if now != nil {
			o.now = now
		}
	}
}

// BuildDependencies initializes storage according to STORAGE_TYPE and RATE_LIMIT_ALGORITHM,
// along with use cases, handlers, and middleware.
func BuildDependencies(cfg *config.Config, logger *slog.Logger, opts ...Option) (*Dependencies, error) {
	logger = resolveLogger(logger)

	if cfg == nil {
		return nil, errors.New("config cannot be nil")
	}

	var buildOpts buildOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&buildOpts)
		}
	}

	alg, err := service.ParseAlgorithm(cfg.RateLimitAlgorithm)
	if err != nil {
		return nil, err
	}

	store, closer, err := buildStore(context.Background(), cfg, alg, buildOpts.now, logger)
	if err != nil {
		return nil, err
	}

	runtime, err := buildRuntimeConfig(store, cfg, alg, logger)
	if err != nil {
		if closer != nil {
			_ = closer.Close()
		}
		return nil, fmt.Errorf("building runtime config: %w", err)
	}

	rateLimiterUC := usecase.NewRateLimiterUseCaseWithSource(store, runtime, logger)

	return wireHTTPDependencies(runtime, rateLimiterUC, cfg, buildOpts.now, closer, logger), nil
}

// HTTPHandlers returns the route handler bundle for registering HTTP routes without coupling HTTP packages to di.
func (d *Dependencies) HTTPHandlers() *routes.Handlers {
	if d == nil {
		return nil
	}

	return &routes.Handlers{
		GetHealthHandler:    d.GetHealthHandler,
		GetPingHandler:      d.GetPingHandler,
		CreateAPIKeyHandler: d.CreateAPIKeyHandler,
		PlaygroundHandler:   d.PlaygroundHandler,
		RateLimitMiddleware: d.RateLimitMiddleware,
		Logger:              d.logger,
	}
}

// Close releases external resources owned by the dependency container, such as the Redis client.
// Subsequent calls are idempotent and return the cached close result.
func (d *Dependencies) Close() error {
	if d == nil || d.closer == nil {
		return nil
	}

	d.closeOnce.Do(func() {
		if err := d.closer.Close(); err != nil {
			d.closeErr = fmt.Errorf("closing storage client: %w", err)
		}
	})

	return d.closeErr
}

func resolveLogger(logger *slog.Logger) *slog.Logger {
	if logger == nil {
		return slog.Default()
	}
	return logger
}

func buildRuntimeConfig(store service.LimiterStore, cfg *config.Config, alg service.Algorithm, logger *slog.Logger) (*usecase.RuntimeConfig, error) {
	switcher, _ := store.(service.AlgorithmSwitcher)

	return usecase.NewRuntimeConfig(
		usecase.RuntimeSettings{
			RateLimiterConfig: usecase.RateLimiterConfig{
				IPMaxRequests:       cfg.RateByIPMaxRequests,
				IPTimeWindowSec:     cfg.RateByIPTimeWindow,
				IPBlockedDuration:   cfg.RateByIPBlockedDuration,
				EnableTokenLimiting: cfg.EnableTokenLimiting,
				DefaultTokenTTL:     cfg.DefaultTokenTTL,
			},
			FailOpen:   cfg.FailOpen,
			TrustProxy: cfg.TrustProxy,
			Algorithm:  alg,
		},
		switcher,
		logger,
	)
}

func wireHTTPDependencies(runtime *usecase.RuntimeConfig, rateLimiterUC usecase.RateLimiterUseCase, cfg *config.Config, now func() time.Time, closer io.Closer, logger *slog.Logger) *Dependencies {
	snapshot := runtime.Snapshot()

	return &Dependencies{
		GetHealthHandler:    handler.NewGetHealthHandler(logger),
		GetPingHandler:      handler.NewGetPingHandler(logger),
		CreateAPIKeyHandler: handler.NewCreateAPIKeyHandler(rateLimiterUC, logger),
		PlaygroundHandler: handler.NewPlaygroundHandler(handler.PlaygroundConfig{
			Environment:             cfg.AppEnv,
			Version:                 cfg.AppVersion,
			StorageType:             cfg.StorageType,
			RateLimitAlgorithm:      string(snapshot.Algorithm),
			FailOpen:                snapshot.FailOpen,
			TrustProxy:              snapshot.TrustProxy,
			RateByIPTimeWindow:      snapshot.IPTimeWindowSec,
			RateByIPMaxRequests:     snapshot.IPMaxRequests,
			RateByIPBlockedDuration: snapshot.IPBlockedDuration,
			EnableTokenLimiting:     snapshot.EnableTokenLimiting,
			DefaultTokenTTL:         snapshot.DefaultTokenTTL,
		}, logger, handler.WithRuntimeSettings(runtime)),
		RateLimitMiddleware: middleware.NewRateLimitMiddlewareWithPolicy(
			rateLimiterUC,
			runtime.FailOpen,
			logger,
			middleware.WithTrustProxyPolicy(runtime.TrustProxy),
			middleware.WithClock(now),
		),
		logger: logger,
		closer: closer,
	}
}

func buildStore(ctx context.Context, cfg *config.Config, alg service.Algorithm, now func() time.Time, logger *slog.Logger) (service.LimiterStore, io.Closer, error) {
	switch cfg.StorageType {
	case config.StorageTypeMemory:
		return buildInMemoryStore(alg, now, logger)
	case config.StorageTypeRedis:
		return buildRedisStore(ctx, cfg.RedisURL, alg, logger)
	default:
		return nil, nil, fmt.Errorf("unsupported storage type %q", cfg.StorageType)
	}
}

func buildInMemoryStore(alg service.Algorithm, now func() time.Time, logger *slog.Logger) (service.LimiterStore, io.Closer, error) {
	logger.Info("using in-memory storage backend", "algorithm", string(alg))
	store, err := storage.NewInMemoryStoreWithAlgorithm(alg, storage.WithClock(now))
	if err != nil {
		return nil, nil, err
	}
	return store, nil, nil
}

func buildRedisStore(ctx context.Context, rawRedisURL string, alg service.Algorithm, logger *slog.Logger) (service.LimiterStore, io.Closer, error) {
	redisOpts, err := redis.ParseURL(rawRedisURL)
	if err != nil {
		return nil, nil, errors.New("invalid REDIS_URL: check scheme (redis:// or rediss://) and URI format")
	}

	maskedURL := config.MaskRedisURL(rawRedisURL)
	logger.Info("connecting to redis storage backend",
		"redis_url", maskedURL,
		"addr", redisOpts.Addr,
		"algorithm", string(alg),
	)

	redisClient := redis.NewClient(redisOpts)
	verifyRedisConnection(ctx, redisClient, maskedURL, redisOpts.Addr, logger)

	store, err := redisStore.NewStoreWithAlgorithm(redisClient, alg)
	if err != nil {
		_ = redisClient.Close()
		return nil, nil, err
	}

	return store, redisClient, nil
}

func verifyRedisConnection(ctx context.Context, client *redis.Client, maskedURL, addr string, logger *slog.Logger) {
	pingCtx, cancel := context.WithTimeout(ctx, redisPingTimeout)
	defer cancel()

	pong, err := client.Ping(pingCtx).Result()
	if err != nil {
		logger.Warn("redis ping failed during startup",
			"redis_url", maskedURL,
			"addr", addr,
			"error", err,
		)
		return
	}

	logger.Info("redis connection verified",
		"redis_url", maskedURL,
		"addr", addr,
		"ping", pong,
	)
}
