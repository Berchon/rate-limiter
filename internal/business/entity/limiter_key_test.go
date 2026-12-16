package entity_test

import (
	"fmt"
	"testing"

	"github.com/Berchon/rate-limiter/internal/business/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewLimiterKeyAndString(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		prefix   string
		value    string
		expected string
	}{
		{
			name:     "IPv4 key",
			prefix:   "ip",
			value:    "192.168.0.1",
			expected: "ip:192.168.0.1",
		},
		{
			name:     "IPv6 key",
			prefix:   "ip",
			value:    "::1",
			expected: "ip:::1",
		},
		{
			name:     "token key",
			prefix:   "token",
			value:    "abc123",
			expected: "token:abc123",
		},
		{
			name:     "empty prefix and value",
			prefix:   "",
			value:    "",
			expected: ":",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			key := entity.NewLimiterKey(tc.prefix, tc.value)
			require.NotNil(t, key)
			assert.Equal(t, tc.prefix, key.Prefix)
			assert.Equal(t, tc.value, key.Value)
			assert.Equal(t, tc.expected, key.String())
			assert.Equal(t, tc.expected, fmt.Sprint(*key))
		})
	}
}

func TestTokenKey(t *testing.T) {
	t.Parallel()

	var _ fmt.Stringer = entity.LimiterKey{}

	key := entity.TokenKey("abc123")
	assert.Equal(t, entity.KeyPrefixToken, key.Prefix)
	assert.Equal(t, "abc123", key.Value)
	assert.Equal(t, "token:abc123", key.String())
	assert.Equal(t, "token:abc123", fmt.Sprint(key))
}

func TestLimiterKey_Validate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		key     entity.LimiterKey
		wantErr bool
	}{
		{name: "valid IP key", key: entity.LimiterKey{Prefix: "ip", Value: "192.168.0.1"}},
		{name: "valid token key", key: entity.LimiterKey{Prefix: "token", Value: "abc123"}},
		{name: "empty struct", key: entity.LimiterKey{}, wantErr: true},
		{name: "empty prefix", key: entity.LimiterKey{Prefix: "", Value: "192.168.0.1"}, wantErr: true},
		{name: "whitespace prefix", key: entity.LimiterKey{Prefix: "   ", Value: "192.168.0.1"}, wantErr: true},
		{name: "empty value", key: entity.LimiterKey{Prefix: "ip", Value: ""}, wantErr: true},
		{name: "whitespace value", key: entity.LimiterKey{Prefix: "ip", Value: "\t\n"}, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := tc.key.Validate()
			if tc.wantErr {
				require.ErrorContains(t, err, "limiter key prefix and value must be non-empty")
				return
			}
			require.NoError(t, err)
		})
	}
}
