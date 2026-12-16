package config

import (
	"fmt"
	"testing"
	"time"

	"github.com/Berchon/rate-limiter/internal/business/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfig_normalize(t *testing.T) {
	tests := []struct {
		name string
		in   Config
		want Config
	}{
		{
			name: "trims spaces and lowercases storage type and algorithm",
			in: Config{
				Port:               "  9090 \t",
				StorageType:        "  MeMoRy  ",
				RateLimitAlgorithm: "  SLIDING_WINDOW\n",
				RedisURL:           "  rediss://redis.example.com:6379/0  ",
			},
			want: Config{
				Port:               "9090",
				StorageType:        StorageTypeMemory,
				RateLimitAlgorithm: AlgorithmSlidingWindow,
				RedisURL:           "rediss://redis.example.com:6379/0",
			},
		},
		{
			name: "preserves empty fields as empty strings",
			in:   Config{},
			want: Config{},
		},
		{
			name: "normalizes mixed-case redis and fixed window",
			in: Config{
				Port:               "8080",
				StorageType:        "ReDiS",
				RateLimitAlgorithm: "FiXeD_WiNdOw",
				RedisURL:           "redis://localhost:6379/0",
			},
			want: Config{
				Port:               "8080",
				StorageType:        StorageTypeRedis,
				RateLimitAlgorithm: AlgorithmFixedWindow,
				RedisURL:           "redis://localhost:6379/0",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := tc.in
			cfg.normalize()
			assert.Equal(t, tc.want, cfg)
		})
	}
}

func TestValidatePort(t *testing.T) {
	tests := []struct {
		name    string
		port    string
		wantErr string
	}{
		{name: "lower boundary port 1", port: "1"},
		{name: "standard port 8080", port: "8080"},
		{name: "upper boundary port 65535", port: "65535"},
		{name: "empty port", port: "", wantErr: "invalid PORT"},
		{name: "zero port", port: "0", wantErr: "invalid PORT"},
		{name: "negative port", port: "-1", wantErr: "invalid PORT"},
		{name: "signed positive port", port: "+8080", wantErr: "invalid PORT"},
		{name: "above upper boundary port 65536", port: "65536", wantErr: "invalid PORT"},
		{name: "non-numeric port", port: "abc", wantErr: "invalid PORT"},
		{name: "untrimmed port with whitespace", port: " 8080 ", wantErr: "invalid PORT"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validatePort(tc.port)
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}

func TestConfig_validateStorageAndAlgorithm(t *testing.T) {
	tests := []struct {
		name    string
		cfg     Config
		wantErr string
	}{
		{
			name: "valid redis with fixed window",
			cfg: Config{
				StorageType:        StorageTypeRedis,
				RateLimitAlgorithm: AlgorithmFixedWindow,
				RedisURL:           "redis://localhost:6379/0",
			},
		},
		{
			name: "valid redis TLS with sliding window",
			cfg: Config{
				StorageType:        StorageTypeRedis,
				RateLimitAlgorithm: AlgorithmSlidingWindow,
				RedisURL:           fmt.Sprintf("rediss://default:%s@upstash.io:6379/0?dial_timeout=5s", "tls-pass"),
			},
		},
		{
			name: "valid memory ignores empty or malformed redis url",
			cfg: Config{
				StorageType:        StorageTypeMemory,
				RateLimitAlgorithm: AlgorithmSlidingWindow,
				RedisURL:           "://ignored-in-memory-mode",
			},
		},
		{
			name: "invalid storage type",
			cfg: Config{
				StorageType:        "sqlite",
				RateLimitAlgorithm: AlgorithmFixedWindow,
			},
			wantErr: "invalid STORAGE_TYPE",
		},
		{
			name: "empty storage type",
			cfg: Config{
				StorageType:        "",
				RateLimitAlgorithm: AlgorithmFixedWindow,
			},
			wantErr: "invalid STORAGE_TYPE",
		},
		{
			name: "empty algorithm",
			cfg: Config{
				StorageType:        StorageTypeMemory,
				RateLimitAlgorithm: "",
			},
			wantErr: "invalid RATE_LIMIT_ALGORITHM",
		},
		{
			name: "invalid algorithm",
			cfg: Config{
				StorageType:        StorageTypeMemory,
				RateLimitAlgorithm: "token_bucket",
			},
			wantErr: "invalid RATE_LIMIT_ALGORITHM",
		},
		{
			name: "redis storage rejects invalid redis url",
			cfg: Config{
				StorageType:        StorageTypeRedis,
				RateLimitAlgorithm: AlgorithmFixedWindow,
				RedisURL:           "",
			},
			wantErr: "invalid REDIS_URL",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.cfg.validateStorageAndAlgorithm()
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}

func TestValidateRedisURL(t *testing.T) {
	tests := []struct {
		name           string
		rawURL         string
		wantErr        string
		forbiddenInErr string
	}{
		{name: "valid redis scheme", rawURL: "redis://localhost:6379/0"},
		{name: "valid rediss scheme with credentials", rawURL: fmt.Sprintf("rediss://user:%s@example.com:6379/1", "secret")},
		{name: "empty url", rawURL: "", wantErr: "cannot be empty"},
		{name: "malformed syntax", rawURL: "://bad-url", wantErr: "malformed URL syntax"},
		{name: "malformed url with credentials does not leak password", rawURL: fmt.Sprintf("redis://user:%s@localhost:6379/0", "pa%ss"), wantErr: "malformed URL syntax", forbiddenInErr: "pa%ss"},
		{name: "unsupported scheme", rawURL: "http://localhost:6379/0", wantErr: "invalid REDIS_URL scheme"},
		{name: "missing host", rawURL: "redis:///0", wantErr: "host cannot be empty"},
		{name: "empty hostname with port only", rawURL: "redis://:6379/0", wantErr: "host cannot be empty"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateRedisURL(tc.rawURL)
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
			if tc.forbiddenInErr != "" {
				assert.NotContains(t, err.Error(), tc.forbiddenInErr)
			}
		})
	}
}

func TestConfig_validateRateLimitSettings(t *testing.T) {
	validSettings := func() Config {
		return Config{
			RateByIPTimeWindow:      1,
			RateByIPMaxRequests:     1,
			RateByIPBlockedDuration: 1,
			DefaultTokenTTL:         1,
		}
	}

	tests := []struct {
		name    string
		mutate  func(*Config)
		wantErr string
	}{
		{name: "minimal positive boundary values", mutate: func(*Config) {}},
		{name: "upper boundary values", mutate: func(c *Config) {
			c.RateByIPTimeWindow = entity.MaxPolicySeconds
			c.RateByIPMaxRequests = entity.MaxPolicyRequests
			c.RateByIPBlockedDuration = entity.MaxPolicySeconds
			c.DefaultTokenTTL = entity.MaxPolicySeconds
		}},
		{name: "zero time window", mutate: func(c *Config) { c.RateByIPTimeWindow = 0 }, wantErr: "invalid RATE_BY_IP_TIME_WINDOW 0: must be between 1 and 31536000"},
		{name: "negative time window", mutate: func(c *Config) { c.RateByIPTimeWindow = -5 }, wantErr: "invalid RATE_BY_IP_TIME_WINDOW -5: must be between 1 and 31536000"},
		{name: "time window exceeds max", mutate: func(c *Config) { c.RateByIPTimeWindow = entity.MaxPolicySeconds + 1 }, wantErr: "invalid RATE_BY_IP_TIME_WINDOW 31536001: must be between 1 and 31536000"},
		{name: "zero max requests", mutate: func(c *Config) { c.RateByIPMaxRequests = 0 }, wantErr: "invalid RATE_BY_IP_MAX_REQUESTS 0: must be between 1 and 1000000"},
		{name: "negative max requests", mutate: func(c *Config) { c.RateByIPMaxRequests = -1 }, wantErr: "invalid RATE_BY_IP_MAX_REQUESTS -1: must be between 1 and 1000000"},
		{name: "max requests exceeds max", mutate: func(c *Config) { c.RateByIPMaxRequests = entity.MaxPolicyRequests + 1 }, wantErr: "invalid RATE_BY_IP_MAX_REQUESTS 1000001: must be between 1 and 1000000"},
		{name: "zero blocked duration", mutate: func(c *Config) { c.RateByIPBlockedDuration = 0 }, wantErr: "invalid RATE_BY_IP_BLOCKED_DURATION 0: must be between 1 and 31536000"},
		{name: "negative blocked duration", mutate: func(c *Config) { c.RateByIPBlockedDuration = -10 }, wantErr: "invalid RATE_BY_IP_BLOCKED_DURATION -10: must be between 1 and 31536000"},
		{name: "blocked duration exceeds max", mutate: func(c *Config) { c.RateByIPBlockedDuration = entity.MaxPolicySeconds + 1 }, wantErr: "invalid RATE_BY_IP_BLOCKED_DURATION 31536001: must be between 1 and 31536000"},
		{name: "zero default token ttl", mutate: func(c *Config) { c.DefaultTokenTTL = 0 }, wantErr: "invalid DEFAULT_TOKEN_TTL 0: must be between 1 and 31536000"},
		{name: "negative default token ttl", mutate: func(c *Config) { c.DefaultTokenTTL = -30 }, wantErr: "invalid DEFAULT_TOKEN_TTL -30: must be between 1 and 31536000"},
		{name: "default token ttl exceeds max", mutate: func(c *Config) { c.DefaultTokenTTL = entity.MaxPolicySeconds + 1 }, wantErr: "invalid DEFAULT_TOKEN_TTL 31536001: must be between 1 and 31536000"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := validSettings()
			tc.mutate(&cfg)

			err := cfg.validateRateLimitSettings()
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Equal(t, tc.wantErr, err.Error())
		})
	}
}

func TestConfig_validateHTTPTimeouts(t *testing.T) {
	validTimeouts := func() Config {
		return Config{
			HTTPReadHeaderTimeout: time.Millisecond,
			HTTPReadTimeout:       time.Millisecond,
			HTTPWriteTimeout:      time.Millisecond,
			HTTPIdleTimeout:       time.Millisecond,
		}
	}

	tests := []struct {
		name    string
		mutate  func(*Config)
		wantErr string
	}{
		{name: "minimal positive boundary values", mutate: func(*Config) {}},
		{name: "zero read header timeout", mutate: func(c *Config) { c.HTTPReadHeaderTimeout = 0 }, wantErr: "invalid HTTP_READ_HEADER_TIMEOUT 0s: must be positive"},
		{name: "negative read header timeout", mutate: func(c *Config) { c.HTTPReadHeaderTimeout = -time.Second }, wantErr: "invalid HTTP_READ_HEADER_TIMEOUT -1s: must be positive"},
		{name: "zero read timeout", mutate: func(c *Config) { c.HTTPReadTimeout = 0 }, wantErr: "invalid HTTP_READ_TIMEOUT 0s: must be positive"},
		{name: "negative read timeout", mutate: func(c *Config) { c.HTTPReadTimeout = -2 * time.Second }, wantErr: "invalid HTTP_READ_TIMEOUT -2s: must be positive"},
		{name: "zero write timeout", mutate: func(c *Config) { c.HTTPWriteTimeout = 0 }, wantErr: "invalid HTTP_WRITE_TIMEOUT 0s: must be positive"},
		{name: "negative write timeout", mutate: func(c *Config) { c.HTTPWriteTimeout = -3 * time.Second }, wantErr: "invalid HTTP_WRITE_TIMEOUT -3s: must be positive"},
		{name: "zero idle timeout", mutate: func(c *Config) { c.HTTPIdleTimeout = 0 }, wantErr: "invalid HTTP_IDLE_TIMEOUT 0s: must be positive"},
		{name: "negative idle timeout", mutate: func(c *Config) { c.HTTPIdleTimeout = -4 * time.Second }, wantErr: "invalid HTTP_IDLE_TIMEOUT -4s: must be positive"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := validTimeouts()
			tc.mutate(&cfg)

			err := cfg.validateHTTPTimeouts()
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Equal(t, tc.wantErr, err.Error())
		})
	}
}
