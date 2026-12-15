package entity

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

const tokenKeyPrefix = KeyPrefixToken + ":"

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
	if timeWindowSec <= 0 {
		return fmt.Errorf("timeWindowSec must be positive, got %d", timeWindowSec)
	}
	if blockedDurationSec < 0 {
		return fmt.Errorf("blockedDuration cannot be negative, got %d", blockedDurationSec)
	}
	return nil
}

// ValidateTokenPolicy verifies the numeric rate-limit invariants and TTL for a token policy.
func ValidateTokenPolicy(timeWindowSec, maxRequests, blockedDurationSec, tokenTTLSec int) error {
	if err := ValidateRateLimitPolicy(maxRequests, timeWindowSec, blockedDurationSec); err != nil {
		return err
	}
	if tokenTTLSec <= 0 {
		return fmt.Errorf("token TTL must be positive, got %d", tokenTTLSec)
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
