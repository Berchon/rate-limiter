package usecase

import (
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/Berchon/rate-limiter/internal/business/entity"
	"github.com/Berchon/rate-limiter/internal/business/service"
)

var (
	// ErrInvalidRuntimeSettings is returned when a runtime settings snapshot violates a validation rule.
	ErrInvalidRuntimeSettings = errors.New("invalid runtime settings")

	// ErrAlgorithmSwitchUnsupported is returned when the algorithm changes but the store cannot switch at runtime.
	ErrAlgorithmSwitchUnsupported = errors.New("store does not support runtime algorithm switching")
)

// RuntimeSettings is the complete set of rate-limit parameters that can be changed while the app is running.
type RuntimeSettings struct {
	RateLimiterConfig
	FailOpen   bool
	TrustProxy bool
	Algorithm  service.Algorithm
}

const (
	// MaxRuntimeSeconds caps every duration-like runtime setting (one year) so conversions to time.Duration cannot overflow.
	MaxRuntimeSeconds = entity.MaxPolicySeconds
	// MaxRuntimeRequests caps the per-window request limit that can be set at runtime.
	MaxRuntimeRequests = entity.MaxPolicyRequests
)

// Validate checks that every parameter is within its allowed range.
func (s RuntimeSettings) Validate() error {
	bounded := []struct {
		name  string
		value int
		max   int
	}{
		{"RATE_BY_IP_TIME_WINDOW", s.IPTimeWindowSec, MaxRuntimeSeconds},
		{"RATE_BY_IP_MAX_REQUESTS", s.IPMaxRequests, MaxRuntimeRequests},
		{"RATE_BY_IP_BLOCKED_DURATION", s.IPBlockedDuration, MaxRuntimeSeconds},
		{"DEFAULT_TOKEN_TTL", s.DefaultTokenTTL, MaxRuntimeSeconds},
	}
	for _, p := range bounded {
		if p.value <= 0 || p.value > p.max {
			return fmt.Errorf("%w: %s must be between 1 and %d, got %d", ErrInvalidRuntimeSettings, p.name, p.max, p.value)
		}
	}

	if !s.Algorithm.Valid() {
		return fmt.Errorf("%w: RATE_LIMIT_ALGORITHM %q must be %q or %q",
			ErrInvalidRuntimeSettings, s.Algorithm, service.AlgorithmFixedWindow, service.AlgorithmSlidingWindow)
	}
	return nil
}

// RuntimeConfig holds the live, concurrency-safe rate-limit settings and applies updates to the store.
type RuntimeConfig struct {
	mu       sync.RWMutex
	settings RuntimeSettings
	switcher service.AlgorithmSwitcher
	logger   *slog.Logger
}

// NewRuntimeConfig creates a RuntimeConfig seeded with initial settings.
// switcher may be nil when the store cannot change algorithm at runtime.
func NewRuntimeConfig(initial RuntimeSettings, switcher service.AlgorithmSwitcher, logger *slog.Logger) (*RuntimeConfig, error) {
	if err := initial.Validate(); err != nil {
		return nil, err
	}
	if logger == nil {
		logger = slog.Default()
	}

	return &RuntimeConfig{settings: initial, switcher: switcher, logger: logger}, nil
}

// Snapshot returns a consistent copy of the settings currently in effect.
func (rc *RuntimeConfig) Snapshot() RuntimeSettings {
	rc.mu.RLock()
	defer rc.mu.RUnlock()

	return rc.settings
}

// Current implements ConfigSource.
func (rc *RuntimeConfig) Current() RateLimiterConfig {
	return rc.Snapshot().RateLimiterConfig
}

// FailOpen reports whether requests are allowed through when the limiter backend is unavailable.
func (rc *RuntimeConfig) FailOpen() bool {
	return rc.Snapshot().FailOpen
}

// TrustProxy reports whether X-Forwarded-For is trusted when resolving the client IP.
func (rc *RuntimeConfig) TrustProxy() bool {
	return rc.Snapshot().TrustProxy
}

// Update validates next and atomically replaces the active settings.
// Nothing changes when validation or the algorithm switch fails.
func (rc *RuntimeConfig) Update(next RuntimeSettings) error {
	if err := next.Validate(); err != nil {
		return err
	}

	rc.mu.Lock()
	defer rc.mu.Unlock()

	if next.Algorithm != rc.settings.Algorithm {
		if err := rc.switchAlgorithm(next.Algorithm); err != nil {
			return err
		}
	}

	previous := rc.settings
	rc.settings = next
	rc.logger.Info("runtime settings updated",
		"previous_algorithm", string(previous.Algorithm),
		"algorithm", string(next.Algorithm),
		"fail_open", next.FailOpen,
		"trust_proxy", next.TrustProxy,
		"ip_time_window_sec", next.IPTimeWindowSec,
		"ip_max_requests", next.IPMaxRequests,
		"ip_blocked_duration_sec", next.IPBlockedDuration,
		"enable_token_limiting", next.EnableTokenLimiting,
		"default_token_ttl_sec", next.DefaultTokenTTL,
	)
	return nil
}

func (rc *RuntimeConfig) switchAlgorithm(alg service.Algorithm) error {
	if rc.switcher == nil {
		return ErrAlgorithmSwitchUnsupported
	}
	if err := rc.switcher.SetAlgorithm(alg); err != nil {
		return fmt.Errorf("switching algorithm to %q: %w", alg, err)
	}
	return nil
}
