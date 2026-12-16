package entity_test

import (
	"testing"
	"time"

	"github.com/Berchon/rate-limiter/internal/business/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewTokenConfig(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		token           string
		timeWindow      int
		maxRequests     int
		blockedDuration int
		tokenTTL        int
	}{
		{
			name:            "standard token config",
			token:           "tok-123",
			timeWindow:      60,
			maxRequests:     100,
			blockedDuration: 300,
			tokenTTL:        3600,
		},
		{
			name:            "zero blocked duration",
			token:           "tok-456",
			timeWindow:      10,
			maxRequests:     5,
			blockedDuration: 0,
			tokenTTL:        120,
		},
		{
			name:            "zero token TTL sets ExpiresAt equal to CreatedAt",
			token:           "tok-789",
			timeWindow:      10,
			maxRequests:     5,
			blockedDuration: 0,
			tokenTTL:        0,
		},
		{
			name:            "negative token TTL sets ExpiresAt before CreatedAt",
			token:           "tok-000",
			timeWindow:      10,
			maxRequests:     5,
			blockedDuration: 0,
			tokenTTL:        -30,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			before := time.Now()
			cfg := entity.NewTokenConfig(tc.token, tc.timeWindow, tc.maxRequests, tc.blockedDuration, tc.tokenTTL)
			after := time.Now()

			require.NotNil(t, cfg)
			assert.Equal(t, tc.token, cfg.Token)
			assert.Equal(t, tc.timeWindow, cfg.TimeWindowSeconds)
			assert.Equal(t, tc.maxRequests, cfg.MaxRequests)
			assert.Equal(t, tc.blockedDuration, cfg.BlockedDurationSeconds)
			assert.Equal(t, tc.tokenTTL, cfg.TokenTTLSeconds)

			assert.False(t, cfg.CreatedAt.Before(before))
			assert.False(t, cfg.CreatedAt.After(after))

			expectedExpiresAt := cfg.CreatedAt.Add(time.Duration(tc.tokenTTL) * time.Second)
			assert.Equal(t, expectedExpiresAt, cfg.ExpiresAt)
		})
	}
}

func TestTokenConfigDurations(t *testing.T) {
	t.Parallel()

	t.Run("BlockedDuration and TimeWindow", func(t *testing.T) {
		t.Parallel()

		cfg := &entity.TokenConfig{
			TimeWindowSeconds:      30,
			BlockedDurationSeconds: 120,
		}

		assert.Equal(t, 30*time.Second, cfg.TimeWindow())
		assert.Equal(t, 120*time.Second, cfg.BlockedDuration())
	})

	t.Run("TTL returns positive duration for future expiration", func(t *testing.T) {
		t.Parallel()

		cfg := &entity.TokenConfig{
			ExpiresAt: time.Now().Add(10 * time.Second),
		}

		ttl := cfg.TTL()
		assert.Greater(t, ttl, 8*time.Second)
		assert.LessOrEqual(t, ttl, 10*time.Second)
	})

	t.Run("TTL returns negative duration for past expiration", func(t *testing.T) {
		t.Parallel()

		cfg := &entity.TokenConfig{
			ExpiresAt: time.Now().Add(-5 * time.Second),
		}

		assert.Less(t, cfg.TTL(), time.Duration(0))
	})

	t.Run("TTL returns negative duration when ExpiresAt is zero", func(t *testing.T) {
		t.Parallel()

		cfg := &entity.TokenConfig{}

		assert.Less(t, cfg.TTL(), time.Duration(0))
	})
}

func TestNormalizeTokenID(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "raw token", input: "abc123", want: "abc123"},
		{name: "surrounding whitespace", input: "  abc123  ", want: "abc123"},
		{name: "tabs and newlines around prefixed token", input: "\t\ntoken:\t abc123 \r\n", want: "abc123"},
		{name: "single prefix", input: "token:abc123", want: "abc123"},
		{name: "double prefix", input: "token:token:abc123", want: "abc123"},
		{name: "spaced repeated prefixes", input: "  token: token: abc123  ", want: "abc123"},
		{name: "uppercase prefix is preserved case-sensitively", input: "TOKEN:abc123", want: "TOKEN:abc123"},
		{name: "mixed-case prefix is preserved case-sensitively", input: "Token:abc123", want: "Token:abc123"},
		{name: "mid-string token prefix is preserved", input: "abc-token:123", want: "abc-token:123"},
		{name: "bare token word without colon is preserved", input: "token", want: "token"},
		{name: "empty string", input: "", want: ""},
		{name: "whitespace only", input: "   ", want: ""},
		{name: "prefix only", input: "token:", want: ""},
		{name: "repeated prefixes only", input: "  token: token:  ", want: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := entity.NormalizeTokenID(tc.input)
			assert.Equal(t, tc.want, got)
			assert.Equal(t, got, entity.NormalizeTokenID(got), "NormalizeTokenID must be idempotent")
		})
	}
}

func TestValidateRateLimitPolicy(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		maxRequests     int
		timeWindowSec   int
		blockedDuration int
		wantErrContains string
	}{
		{name: "valid with zero block", maxRequests: 1, timeWindowSec: 1, blockedDuration: 0},
		{name: "valid with positive block", maxRequests: 100, timeWindowSec: 60, blockedDuration: 300},
		{name: "valid at upper duration bounds", maxRequests: 100, timeWindowSec: entity.MaxPolicySeconds, blockedDuration: entity.MaxPolicySeconds},
		{name: "zero maxRequests", maxRequests: 0, timeWindowSec: 10, blockedDuration: 5, wantErrContains: "maxRequests must be positive"},
		{name: "negative maxRequests", maxRequests: -2, timeWindowSec: 10, blockedDuration: 5, wantErrContains: "maxRequests must be positive"},
		{name: "zero timeWindowSec", maxRequests: 5, timeWindowSec: 0, blockedDuration: 5, wantErrContains: "timeWindowSec must be between 1 and"},
		{name: "negative timeWindowSec", maxRequests: 5, timeWindowSec: -1, blockedDuration: 5, wantErrContains: "timeWindowSec must be between 1 and"},
		{name: "timeWindowSec exceeds max", maxRequests: 5, timeWindowSec: entity.MaxPolicySeconds + 1, blockedDuration: 5, wantErrContains: "timeWindowSec must be between 1 and"},
		{name: "negative blockedDuration", maxRequests: 5, timeWindowSec: 10, blockedDuration: -1, wantErrContains: "blockedDuration must be between 0 and"},
		{name: "blockedDuration exceeds max", maxRequests: 5, timeWindowSec: 10, blockedDuration: entity.MaxPolicySeconds + 1, wantErrContains: "blockedDuration must be between 0 and"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := entity.ValidateRateLimitPolicy(tc.maxRequests, tc.timeWindowSec, tc.blockedDuration)
			if tc.wantErrContains != "" {
				require.ErrorContains(t, err, tc.wantErrContains)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestValidateTokenPolicy(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		timeWindow      int
		maxRequests     int
		blockedDuration int
		tokenTTL        int
		wantErrContains string
	}{
		{name: "valid minimum policy with zero block", timeWindow: 1, maxRequests: 1, blockedDuration: 0, tokenTTL: 1},
		{name: "valid policy with positive block", timeWindow: 60, maxRequests: 100, blockedDuration: 300, tokenTTL: 3600},
		{name: "valid at upper TTL bound", timeWindow: 60, maxRequests: 100, blockedDuration: 300, tokenTTL: entity.MaxPolicySeconds},
		{name: "invalid window policy delegates to ValidateRateLimitPolicy", timeWindow: 10, maxRequests: 0, blockedDuration: 10, tokenTTL: 60, wantErrContains: "maxRequests must be positive"},
		{name: "zero token TTL", timeWindow: 10, maxRequests: 5, blockedDuration: 10, tokenTTL: 0, wantErrContains: "token TTL must be between 1 and"},
		{name: "negative token TTL", timeWindow: 10, maxRequests: 5, blockedDuration: 10, tokenTTL: -10, wantErrContains: "token TTL must be between 1 and"},
		{name: "token TTL exceeds max", timeWindow: 10, maxRequests: 5, blockedDuration: 10, tokenTTL: entity.MaxPolicySeconds + 1, wantErrContains: "token TTL must be between 1 and"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := entity.ValidateTokenPolicy(tc.timeWindow, tc.maxRequests, tc.blockedDuration, tc.tokenTTL)
			if tc.wantErrContains != "" {
				require.ErrorContains(t, err, tc.wantErrContains)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestTokenConfig_Validate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		cfg             *entity.TokenConfig
		wantErrContains string
	}{
		{name: "valid token config", cfg: entity.NewTokenConfig("tok-1", 10, 5, 30, 60)},
		{name: "valid prefixed token with zero block", cfg: entity.NewTokenConfig("  token:tok-2  ", 10, 5, 0, 60)},
		{name: "nil config", cfg: nil, wantErrContains: "config cannot be nil"},
		{name: "empty token", cfg: entity.NewTokenConfig("", 10, 5, 30, 60), wantErrContains: "token cannot be empty"},
		{name: "prefix-only token", cfg: entity.NewTokenConfig("  token:  ", 10, 5, 30, 60), wantErrContains: "token cannot be empty"},
		{name: "invalid policy delegates to ValidateTokenPolicy", cfg: entity.NewTokenConfig("tok-3", 10, 0, 30, 60), wantErrContains: "maxRequests must be positive"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := tc.cfg.Validate()
			if tc.wantErrContains != "" {
				require.ErrorContains(t, err, tc.wantErrContains)
				return
			}
			require.NoError(t, err)
		})
	}
}
