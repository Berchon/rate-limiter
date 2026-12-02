// Package service defines domain service and storage contracts for rate limiting.
package service

import (
	"context"

	"github.com/Berchon/rate-limiter/internal/business/entity"
)

// Algorithm identifies the rate-limiting window algorithm used by a LimiterStore.
type Algorithm string

const (
	// AlgorithmFixedWindow counts requests within discrete fixed-length time windows.
	AlgorithmFixedWindow Algorithm = "fixed_window"
	// AlgorithmSlidingWindow tracks exact request timestamps over a rolling time window.
	AlgorithmSlidingWindow Algorithm = "sliding_window"
)

// Valid reports whether a is one of the supported rate-limiting algorithms.
func (a Algorithm) Valid() bool {
	return a == AlgorithmFixedWindow || a == AlgorithmSlidingWindow
}

// AlgorithmSwitcher is implemented by stores whose rate-limiting algorithm can change while running.
type AlgorithmSwitcher interface {
	// SetAlgorithm makes subsequent AddRequest calls use alg. In-flight requests finish with the previous one.
	SetAlgorithm(alg Algorithm) error
}

// AddRequestResult represents the typed outcome of recording a request in the store.
type AddRequestResult struct {
	Allowed           bool
	Remaining         int
	ResetSeconds      int64
	RetryAfterSeconds int
}

// BlockStatus represents whether a key is currently blocked and its remaining block duration.
type BlockStatus struct {
	Blocked          bool
	RemainingSeconds int
}

// LimiterStore defines the persistence contract for the rate limiter.
type LimiterStore interface {
	// SaveTokenConfig persists a token configuration with its configured TTL.
	SaveTokenConfig(ctx context.Context, cfg *entity.TokenConfig) error

	// AddRequest records a request for the key and returns the typed rate-limit check result.
	AddRequest(ctx context.Context, key entity.LimiterKey, timestamp int64, maxRequests, timeWindowSec, blockedDuration int) (AddRequestResult, error)

	// GetConfigByToken returns the token configuration, or nil if it does not exist or has expired.
	GetConfigByToken(ctx context.Context, token string) (*entity.TokenConfig, error)

	// Block explicitly blocks the key for durationSec seconds.
	Block(ctx context.Context, key entity.LimiterKey, durationSec int) error

	// IsBlocked checks whether the key is currently blocked and returns the remaining block time.
	IsBlocked(ctx context.Context, key entity.LimiterKey) (BlockStatus, error)

	// ResetKey clears counters, block state, and stored configuration for the key.
	ResetKey(ctx context.Context, key entity.LimiterKey) error
}
