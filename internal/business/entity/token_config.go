package entity

import (
	"strings"
	"time"
)

const tokenKeyPrefix = "token:"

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
