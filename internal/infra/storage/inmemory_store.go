// Package storage implements an in-memory rate-limiter persistence store.
package storage

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/Berchon/rate-limiter/internal/business/entity"
	"github.com/Berchon/rate-limiter/internal/business/service"
)

const defaultSweepInterval = time.Minute

var (
	_ service.LimiterStore      = (*InMemoryStore)(nil)
	_ service.AlgorithmSwitcher = (*InMemoryStore)(nil)
)

type tokenConfigEntry struct {
	cfg       entity.TokenConfig
	expiresAt time.Time
}

// InMemoryStore is a concurrency-safe, in-memory implementation of service.LimiterStore
// that uses lazy expiration and amortized periodic sweeps instead of background goroutines.
type InMemoryStore struct {
	mu            sync.Mutex
	now           func() time.Time
	strategy      windowStrategy
	blocked       map[string]time.Time
	tokenConfigs  map[string]tokenConfigEntry
	sweepInterval time.Duration
	nextSweep     time.Time
}

// Option customizes optional behavior of an InMemoryStore.
type Option func(*InMemoryStore)

// WithSweepInterval sets how often expired entries are proactively evicted from internal maps.
// A non-positive interval disables periodic sweeps (falling back to per-key lazy expiration only).
func WithSweepInterval(interval time.Duration) Option {
	return func(s *InMemoryStore) {
		s.sweepInterval = interval
	}
}

// WithClock overrides the clock used for expiration and sweep scheduling.
// A nil function is ignored, keeping the default system clock.
func WithClock(now func() time.Time) Option {
	return func(s *InMemoryStore) {
		if now != nil {
			s.now = now
		}
	}
}

// NewInMemoryStore creates a new InMemoryStore backed by the system clock using the fixed-window algorithm.
func NewInMemoryStore() *InMemoryStore {
	return newInMemoryStore(newFixedWindowStrategy(), time.Now)
}

// NewInMemoryStoreWithAlgorithm creates a new InMemoryStore backed by the system clock and the given algorithm.
func NewInMemoryStoreWithAlgorithm(alg service.Algorithm, opts ...Option) (*InMemoryStore, error) {
	strategy, err := newWindowStrategy(alg)
	if err != nil {
		return nil, err
	}
	return newInMemoryStore(strategy, time.Now, opts...), nil
}

func newInMemoryStoreWithClock(now func() time.Time) *InMemoryStore {
	return newInMemoryStore(newFixedWindowStrategy(), now)
}

func newInMemoryStore(strategy windowStrategy, now func() time.Time, opts ...Option) *InMemoryStore {
	if now == nil {
		now = time.Now
	}
	if strategy == nil {
		strategy = newFixedWindowStrategy()
	}
	s := &InMemoryStore{
		now:           now,
		strategy:      strategy,
		blocked:       make(map[string]time.Time),
		tokenConfigs:  make(map[string]tokenConfigEntry),
		sweepInterval: defaultSweepInterval,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// SaveTokenConfig persists a token configuration in memory with lazy TTL expiration.
func (s *InMemoryStore) SaveTokenConfig(ctx context.Context, cfg *entity.TokenConfig) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("saving token config: %w", err)
	}

	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("saving token config: %w", err)
	}

	rawToken := entity.NormalizeTokenID(cfg.Token)
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.currentTime()
	s.sweepExpiredLocked(now)

	stored := *cfg
	stored.Token = rawToken
	s.tokenConfigs[entity.TokenKey(rawToken).String()] = tokenConfigEntry{
		cfg:       stored,
		expiresAt: now.Add(secondsToDuration(cfg.TokenTTLSeconds)),
	}
	return nil
}

// GetConfigByToken retrieves a token configuration from memory, returning nil if absent or expired.
func (s *InMemoryStore) GetConfigByToken(ctx context.Context, token string) (*entity.TokenConfig, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("getting token config: %w", err)
	}

	rawToken := entity.NormalizeTokenID(token)
	if rawToken == "" {
		return nil, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.currentTime()
	s.sweepExpiredLocked(now)

	return s.activeTokenConfigLocked(entity.TokenKey(rawToken).String(), now), nil
}

// AddRequest atomically evaluates block state, increments the request counter within the window,
// and applies a temporary block if maxRequests is exceeded.
func (s *InMemoryStore) AddRequest(
	ctx context.Context,
	key entity.LimiterKey,
	_ int64,
	maxRequests, timeWindowSec, blockedDuration int,
) (service.AddRequestResult, error) {
	if err := validateContextAndKey(ctx, key); err != nil {
		return service.AddRequestResult{}, fmt.Errorf("adding request: %w", err)
	}
	if err := entity.ValidateRateLimitPolicy(maxRequests, timeWindowSec, blockedDuration); err != nil {
		return service.AddRequestResult{}, fmt.Errorf("adding request: %w", err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.currentTime()
	s.sweepExpiredLocked(now)
	k := key.String()

	if remaining, blocked := s.activeBlockRemainingLocked(k, now); blocked {
		return rejectedResult(remaining), nil
	}

	allowed, remaining, resetSec := s.strategy.record(k, now, maxRequests, timeWindowSec)
	if !allowed {
		return s.blockOrRejectLocked(k, now, blockedDuration, resetSec), nil
	}

	return allowedResult(remaining, resetSec), nil
}

// Block explicitly blocks the given key for durationSec seconds.
func (s *InMemoryStore) Block(ctx context.Context, key entity.LimiterKey, durationSec int) error {
	if err := validateContextAndKey(ctx, key); err != nil {
		return fmt.Errorf("blocking key: %w", err)
	}
	if durationSec <= 0 {
		return fmt.Errorf("blocking key %s: duration must be positive, got %d", key.String(), durationSec)
	}
	if durationSec > entity.MaxPolicySeconds {
		return fmt.Errorf("blocking key %s: duration exceeds maximum %d, got %d", key.String(), entity.MaxPolicySeconds, durationSec)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.currentTime()
	s.sweepExpiredLocked(now)

	k := key.String()
	s.setBlockLocked(k, now, durationSec)
	s.strategy.delete(k)
	return nil
}

// IsBlocked checks whether the given key is currently blocked and returns its remaining block duration.
func (s *InMemoryStore) IsBlocked(ctx context.Context, key entity.LimiterKey) (service.BlockStatus, error) {
	if err := validateContextAndKey(ctx, key); err != nil {
		return service.BlockStatus{}, fmt.Errorf("checking block status: %w", err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.currentTime()
	s.sweepExpiredLocked(now)

	if remaining, blocked := s.activeBlockRemainingLocked(key.String(), now); blocked {
		return service.BlockStatus{
			Blocked:          true,
			RemainingSeconds: remaining,
		}, nil
	}
	return service.BlockStatus{}, nil
}

// ResetKey removes the counter, block state, and stored configuration for the given key.
func (s *InMemoryStore) ResetKey(ctx context.Context, key entity.LimiterKey) error {
	if err := validateContextAndKey(ctx, key); err != nil {
		return fmt.Errorf("resetting key: %w", err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	k := key.String()
	s.strategy.delete(k)
	delete(s.blocked, k)
	delete(s.tokenConfigs, k)
	return nil
}

// SetAlgorithm switches the rate-limiting algorithm used by subsequent AddRequest calls.
// Request counters of the previous algorithm are discarded; active blocks and token configs are preserved.
func (s *InMemoryStore) SetAlgorithm(alg service.Algorithm) error {
	strategy, err := newWindowStrategy(alg)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.strategy = strategy
	return nil
}

func (s *InMemoryStore) currentTime() time.Time {
	return s.now()
}

func (s *InMemoryStore) sweepExpiredLocked(now time.Time) {
	if s.sweepInterval <= 0 {
		return
	}
	if s.nextSweep.IsZero() {
		s.nextSweep = now.Add(s.sweepInterval)
		return
	}
	if now.Before(s.nextSweep) {
		return
	}

	for key, blockedUntil := range s.blocked {
		if !now.Before(blockedUntil) {
			delete(s.blocked, key)
		}
	}
	for key, entry := range s.tokenConfigs {
		if !now.Before(entry.expiresAt) {
			delete(s.tokenConfigs, key)
		}
	}
	s.strategy.pruneExpired(now)
	s.nextSweep = now.Add(s.sweepInterval)
}

func (s *InMemoryStore) activeTokenConfigLocked(key string, now time.Time) *entity.TokenConfig {
	entry, ok := s.tokenConfigs[key]
	if !ok {
		return nil
	}
	if !now.Before(entry.expiresAt) {
		delete(s.tokenConfigs, key)
		return nil
	}

	cfg := entry.cfg
	return &cfg
}

func (s *InMemoryStore) activeBlockRemainingLocked(key string, now time.Time) (int, bool) {
	blockedUntil, ok := s.blocked[key]
	if !ok {
		return 0, false
	}
	if now.Before(blockedUntil) {
		return durationToSeconds(blockedUntil.Sub(now)), true
	}

	delete(s.blocked, key)
	return 0, false
}

func (s *InMemoryStore) setBlockLocked(key string, now time.Time, durationSec int) {
	s.blocked[key] = now.Add(secondsToDuration(durationSec))
}

func (s *InMemoryStore) blockOrRejectLocked(key string, now time.Time, blockedDuration int, resetSec int64) service.AddRequestResult {
	if blockedDuration > 0 {
		s.setBlockLocked(key, now, blockedDuration)
		s.strategy.delete(key)
		return rejectedResult(blockedDuration)
	}
	return rejectedResult(int(resetSec))
}

func allowedResult(remaining int, resetSec int64) service.AddRequestResult {
	return service.AddRequestResult{
		Allowed:           true,
		Remaining:         remaining,
		ResetSeconds:      resetSec,
		RetryAfterSeconds: 0,
	}
}

func rejectedResult(retryAfterSec int) service.AddRequestResult {
	return service.AddRequestResult{
		Allowed:           false,
		Remaining:         0,
		ResetSeconds:      int64(retryAfterSec),
		RetryAfterSeconds: retryAfterSec,
	}
}

func secondsToDuration(sec int) time.Duration {
	return time.Duration(sec) * time.Second
}

func durationToSeconds(d time.Duration) int {
	sec := int(math.Ceil(d.Seconds()))
	if sec < 1 {
		return 1
	}
	return sec
}

func validateContextAndKey(ctx context.Context, key entity.LimiterKey) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return key.Validate()
}
