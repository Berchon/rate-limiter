// Package entity defines core domain entities for rate limiting.
package entity

import (
	"errors"
	"fmt"
	"strings"
)

const (
	// KeyPrefixIP is the canonical LimiterKey prefix for IP-based rate limiting.
	KeyPrefixIP = "ip"
	// KeyPrefixToken is the canonical LimiterKey prefix for token-based rate limiting.
	KeyPrefixToken = "token"
)

// LimiterKey represents a unified identifier for rate limiting.
// It can be based on an IP address or a token, e.g., "ip:192.168.0.1" or "token:abc123".
type LimiterKey struct {
	Prefix string
	Value  string
}

// NewLimiterKey creates a new LimiterKey with the given prefix and value.
func NewLimiterKey(prefix, value string) *LimiterKey {
	return &LimiterKey{
		Prefix: prefix,
		Value:  value,
	}
}

// TokenKey returns the canonical LimiterKey for a raw API token identifier.
func TokenKey(rawToken string) LimiterKey {
	return LimiterKey{
		Prefix: KeyPrefixToken,
		Value:  rawToken,
	}
}

// Validate checks that both Prefix and Value contain non-whitespace characters.
func (k LimiterKey) Validate() error {
	if strings.TrimSpace(k.Prefix) == "" || strings.TrimSpace(k.Value) == "" {
		return errors.New("limiter key prefix and value must be non-empty")
	}
	return nil
}

// String returns the canonical string representation of the key (e.g., "ip:192.168.0.1").
func (k LimiterKey) String() string {
	return fmt.Sprintf("%s:%s", k.Prefix, k.Value)
}
