package entity

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	tokenKeyPrefix = KeyPrefixToken + ":"

	// MaxPolicySeconds caps duration-like rate-limit policy fields (one year) so conversions to time.Duration cannot overflow.
	MaxPolicySeconds = 365 * 24 * 60 * 60
	// MaxPolicyRequests caps the per-window request limit accepted by HTTP and configuration boundaries.
	MaxPolicyRequests = 1_000_000
)

// NormalizeTokenID returns the canonical token identifier by trimming surrounding
// whitespace and stripping any leading "token:" prefixes idempotently.
func NormalizeTokenID(token string) string {
	for {
		trimmed := strings.TrimSpace(token)
		stripped, ok := strings.CutPrefix(trimmed, tokenKeyPrefix)
		if !ok {
			return trimmed
		}
		token = stripped
	}
}

// ValidateRateLimitPolicy verifies the numeric rate-limit invariants for a window and optional block duration.
func ValidateRateLimitPolicy(maxRequests, timeWindowSec, blockedDurationSec int) error {
	if maxRequests <= 0 {
		return fmt.Errorf("maxRequests must be positive, got %d", maxRequests)
	}
	if timeWindowSec <= 0 || timeWindowSec > MaxPolicySeconds {
		return fmt.Errorf("timeWindowSec must be between 1 and %d, got %d", MaxPolicySeconds, timeWindowSec)
	}
	if blockedDurationSec < 0 || blockedDurationSec > MaxPolicySeconds {
		return fmt.Errorf("blockedDuration must be between 0 and %d, got %d", MaxPolicySeconds, blockedDurationSec)
	}
	return nil
}

// ValidateTokenPolicy verifies the numeric rate-limit invariants and TTL for a token policy.
func ValidateTokenPolicy(timeWindowSec, maxRequests, blockedDurationSec, tokenTTLSec int) error {
	if err := ValidateRateLimitPolicy(maxRequests, timeWindowSec, blockedDurationSec); err != nil {
		return err
	}
	if tokenTTLSec <= 0 || tokenTTLSec > MaxPolicySeconds {
		return fmt.Errorf("token TTL must be between 1 and %d, got %d", MaxPolicySeconds, tokenTTLSec)
	}
	return nil
}

// TokenConfig represents the rate-limit configuration for an API token.
type TokenConfig struct {
	Token                  string
	TimeWindowSeconds      int
	MaxRequests            int
	BlockedDurationSeconds int
	TokenTTLSeconds        int
	CreatedAt              time.Time
	ExpiresAt              time.Time
}

// NewTokenConfig creates a new TokenConfig instance with computed creation and expiration timestamps.
func NewTokenConfig(token string, timeWindow, maxRequests, blockedDuration, tokenTTL int) *TokenConfig {
	now := time.Now()
	return &TokenConfig{
		Token:                  token,
		TimeWindowSeconds:      timeWindow,
		MaxRequests:            maxRequests,
		BlockedDurationSeconds: blockedDuration,
		TokenTTLSeconds:        tokenTTL,
		CreatedAt:              now,
		ExpiresAt:              now.Add(time.Duration(tokenTTL) * time.Second),
	}
}

// Validate verifies that t is non-nil, carries a non-empty canonical token ID, and satisfies all token policy invariants.
func (t *TokenConfig) Validate() error {
	if t == nil {
		return errors.New("config cannot be nil")
	}
	if NormalizeTokenID(t.Token) == "" {
		return errors.New("token cannot be empty")
	}
	return ValidateTokenPolicy(t.TimeWindowSeconds, t.MaxRequests, t.BlockedDurationSeconds, t.TokenTTLSeconds)
}

// BlockedDuration returns the block duration as a time.Duration.
func (t *TokenConfig) BlockedDuration() time.Duration {
	return time.Duration(t.BlockedDurationSeconds) * time.Second
}

// TimeWindow returns the rate-limit window as a time.Duration.
func (t *TokenConfig) TimeWindow() time.Duration {
	return time.Duration(t.TimeWindowSeconds) * time.Second
}

// TTL returns the remaining lifetime of the token until ExpiresAt.
func (t *TokenConfig) TTL() time.Duration {
	return time.Until(t.ExpiresAt)
}
