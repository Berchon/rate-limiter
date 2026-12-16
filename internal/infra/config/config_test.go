package config_test

import (
	"bytes"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Berchon/rate-limiter/internal/infra/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var allConfigEnvKeys = []string{
	"APP_ENV",
	"APP_VERSION",
	"PORT",
	"STORAGE_TYPE",
	"RATE_LIMIT_ALGORITHM",
	"REDIS_URL",
	"RATE_BY_IP_TIME_WINDOW",
	"RATE_BY_IP_MAX_REQUESTS",
	"RATE_BY_IP_BLOCKED_DURATION",
	"ENABLE_TOKEN_LIMITING",
	"DEFAULT_TOKEN_TTL",
	"FAIL_OPEN",
	"TRUST_PROXY",
	"HTTP_READ_HEADER_TIMEOUT",
	"HTTP_READ_TIMEOUT",
	"HTTP_WRITE_TIMEOUT",
	"HTTP_IDLE_TIMEOUT",
}

// unsetEnvForTest clears each environment variable for the duration of the test and restores
// its original presence/value in t.Cleanup so host shell variables cannot leak into config tests.
func unsetEnvForTest(t *testing.T, keys ...string) {
	t.Helper()

	for _, key := range keys {
		orig, had := os.LookupEnv(key)
		require.NoError(t, os.Unsetenv(key))
		t.Cleanup(func() {
			if had {
				_ = os.Setenv(key, orig)
				return
			}
			_ = os.Unsetenv(key)
		})
	}
}

func TestLoadConfig_DefaultsAndOverrides(t *testing.T) {
	t.Run("loads defaults when environment variables are not set", func(t *testing.T) {
		unsetEnvForTest(t, allConfigEnvKeys...)

		var buf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&buf, nil))

		cfg, err := config.LoadConfigWithLogger(logger)
		require.NoError(t, err)
		require.NotNil(t, cfg)

		assert.Equal(t, "local", cfg.AppEnv)
		assert.Equal(t, "dev", cfg.AppVersion)
		assert.Equal(t, "8080", cfg.Port)
		assert.Equal(t, config.StorageTypeRedis, cfg.StorageType)
		assert.Equal(t, config.AlgorithmFixedWindow, cfg.RateLimitAlgorithm)
		assert.Equal(t, "redis://localhost:6379/0", cfg.RedisURL)
		assert.Equal(t, 5, cfg.RateByIPTimeWindow)
		assert.Equal(t, 2, cfg.RateByIPMaxRequests)
		assert.Equal(t, 60, cfg.RateByIPBlockedDuration)
		assert.True(t, cfg.EnableTokenLimiting)
		assert.Equal(t, 40, cfg.DefaultTokenTTL)
		assert.False(t, cfg.FailOpen)
		assert.True(t, cfg.TrustProxy)
		assert.Equal(t, 5*time.Second, cfg.HTTPReadHeaderTimeout)
		assert.Equal(t, 10*time.Second, cfg.HTTPReadTimeout)
		assert.Equal(t, 15*time.Second, cfg.HTTPWriteTimeout)
		assert.Equal(t, 60*time.Second, cfg.HTTPIdleTimeout)
		assert.Contains(t, buf.String(), "configuration loaded")
		assert.Contains(t, buf.String(), "rate_limit_algorithm=fixed_window")
		assert.Contains(t, buf.String(), "fail_open=false")
		assert.Contains(t, buf.String(), "trust_proxy=true")
	})

	t.Run("overrides defaults from environment variables and masks redis credentials in logs", func(t *testing.T) {
		t.Setenv("APP_ENV", "  STAGING ")
		t.Setenv("APP_VERSION", " v1.1.0 ")
		t.Setenv("PORT", "9090")
		t.Setenv("STORAGE_TYPE", "  MEMORY ")
		t.Setenv("RATE_LIMIT_ALGORITHM", "  SLIDING_WINDOW ")
		testPass := "super-secret-value"
		t.Setenv("REDIS_URL", fmt.Sprintf("rediss://default:%s@redis.example.com:6379/0", testPass))
		t.Setenv("RATE_BY_IP_TIME_WINDOW", "10")
		t.Setenv("RATE_BY_IP_MAX_REQUESTS", "100")
		t.Setenv("RATE_BY_IP_BLOCKED_DURATION", "120")
		t.Setenv("ENABLE_TOKEN_LIMITING", "false")
		t.Setenv("DEFAULT_TOKEN_TTL", "300")
		t.Setenv("FAIL_OPEN", "true")
		t.Setenv("TRUST_PROXY", "false")
		t.Setenv("HTTP_READ_HEADER_TIMEOUT", "3s")
		t.Setenv("HTTP_READ_TIMEOUT", "8s")
		t.Setenv("HTTP_WRITE_TIMEOUT", "12s")
		t.Setenv("HTTP_IDLE_TIMEOUT", "45s")

		var buf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&buf, nil))

		cfg, err := config.LoadConfigWithLogger(logger)
		require.NoError(t, err)

		assert.Equal(t, "staging", cfg.AppEnv)
		assert.Equal(t, "v1.1.0", cfg.AppVersion)
		assert.Equal(t, "9090", cfg.Port)
		assert.Equal(t, config.StorageTypeMemory, cfg.StorageType)
		assert.Equal(t, config.AlgorithmSlidingWindow, cfg.RateLimitAlgorithm)
		assert.Equal(t, 10, cfg.RateByIPTimeWindow)
		assert.Equal(t, 100, cfg.RateByIPMaxRequests)
		assert.Equal(t, 120, cfg.RateByIPBlockedDuration)
		assert.False(t, cfg.EnableTokenLimiting)
		assert.Equal(t, 300, cfg.DefaultTokenTTL)
		assert.False(t, cfg.TrustProxy)
		assert.True(t, cfg.FailOpen)
		assert.Equal(t, 3*time.Second, cfg.HTTPReadHeaderTimeout)
		assert.Equal(t, 8*time.Second, cfg.HTTPReadTimeout)
		assert.Equal(t, 12*time.Second, cfg.HTTPWriteTimeout)
		assert.Equal(t, 45*time.Second, cfg.HTTPIdleTimeout)

		logOutput := buf.String()
		assert.NotContains(t, logOutput, testPass)
		assert.Contains(t, logOutput, "rediss://redacted@redis.example.com:6379/0")
		assert.Contains(t, logOutput, "rate_limit_algorithm=sliding_window")
		assert.Contains(t, logOutput, "fail_open=true")
	})

	t.Run("LoadConfig uses default logger", func(t *testing.T) {
		t.Setenv("STORAGE_TYPE", "memory")
		cfg, err := config.LoadConfig()
		require.NoError(t, err)
		assert.Equal(t, config.StorageTypeMemory, cfg.StorageType)
	})

	t.Run("LoadConfigWithLogger handles nil logger directly without panicking", func(t *testing.T) {
		t.Setenv("STORAGE_TYPE", "memory")
		cfg, err := config.LoadConfigWithLogger(nil)
		require.NoError(t, err)
		assert.Equal(t, config.StorageTypeMemory, cfg.StorageType)
	})

	t.Run("loads from .env file and gives precedence to OS environment variables", func(t *testing.T) {
		unsetEnvForTest(t, allConfigEnvKeys...)

		tmpDir := t.TempDir()
		t.Chdir(tmpDir)

		envContent := "PORT=7070\nSTORAGE_TYPE=memory\nRATE_LIMIT_ALGORITHM=fixed_window\nFAIL_OPEN=false\nRATE_BY_IP_MAX_REQUESTS=50\n"
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, ".env"), []byte(envContent), 0o600))

		// Simulate PaaS/Docker environment variables overriding .env values.
		t.Setenv("PORT", "10000")
		t.Setenv("RATE_LIMIT_ALGORITHM", "sliding_window")
		t.Setenv("FAIL_OPEN", "true")

		var buf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&buf, nil))

		cfg, err := config.LoadConfigWithLogger(logger)
		require.NoError(t, err)

		assert.Equal(t, "10000", cfg.Port)
		assert.Equal(t, config.StorageTypeMemory, cfg.StorageType)
		assert.Equal(t, config.AlgorithmSlidingWindow, cfg.RateLimitAlgorithm)
		assert.True(t, cfg.FailOpen)
		assert.Equal(t, 50, cfg.RateByIPMaxRequests)
		assert.NotContains(t, buf.String(), "no .env file found")
	})

	t.Run("LoadConfigWithLogger returns error on invalid config", func(t *testing.T) {
		t.Setenv("STORAGE_TYPE", "postgres")
		var buf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&buf, nil))

		cfg, err := config.LoadConfigWithLogger(logger)
		require.Error(t, err)
		assert.Nil(t, cfg)
		assert.Contains(t, err.Error(), "invalid STORAGE_TYPE")
	})

	t.Run("LoadConfigWithLogger returns error when env vars have malformed types", func(t *testing.T) {
		cases := []struct {
			name   string
			envKey string
			envVal string
		}{
			{name: "malformed int", envKey: "RATE_BY_IP_TIME_WINDOW", envVal: "5s"},
			{name: "malformed FAIL_OPEN bool", envKey: "FAIL_OPEN", envVal: "not-a-bool"},
			{name: "malformed ENABLE_TOKEN_LIMITING bool", envKey: "ENABLE_TOKEN_LIMITING", envVal: "maybe"},
			{name: "malformed duration", envKey: "HTTP_READ_TIMEOUT", envVal: "not-a-duration"},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Setenv(tc.envKey, tc.envVal)
				var buf bytes.Buffer
				logger := slog.New(slog.NewTextHandler(&buf, nil))

				cfg, err := config.LoadConfigWithLogger(logger)
				require.Error(t, err)
				assert.Nil(t, cfg)
				assert.Contains(t, err.Error(), "failed to unmarshal config")
			})
		}
	})

	t.Run("LoadConfigWithLogger preserves defaults on empty env vars and rejects whitespace-only overrides", func(t *testing.T) {
		t.Run("empty env vars fall back to defaults", func(t *testing.T) {
			unsetEnvForTest(t, allConfigEnvKeys...)

			t.Setenv("PORT", "")
			t.Setenv("REDIS_URL", "")
			t.Setenv("RATE_BY_IP_MAX_REQUESTS", "")

			cfg, err := config.LoadConfigWithLogger(slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
			require.NoError(t, err)
			assert.Equal(t, "local", cfg.AppEnv)
			assert.Equal(t, "dev", cfg.AppVersion)
			assert.Equal(t, "8080", cfg.Port)
			assert.Equal(t, "redis://localhost:6379/0", cfg.RedisURL)
			assert.Equal(t, 2, cfg.RateByIPMaxRequests)
		})

		t.Run("whitespace-only PORT override fails validation", func(t *testing.T) {
			t.Setenv("PORT", "   ")
			cfg, err := config.LoadConfigWithLogger(slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
			require.ErrorContains(t, err, "invalid PORT")
			assert.Nil(t, cfg)
		})

		t.Run("whitespace-only REDIS_URL override fails validation in redis mode", func(t *testing.T) {
			t.Setenv("STORAGE_TYPE", "redis")
			t.Setenv("REDIS_URL", "   ")
			cfg, err := config.LoadConfigWithLogger(slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
			require.ErrorContains(t, err, "invalid REDIS_URL")
			assert.Nil(t, cfg)
		})
	})
}

func TestConfig_Validate(t *testing.T) {
	validConfig := func() *config.Config {
		return &config.Config{
			Port:                    "8080",
			StorageType:             config.StorageTypeRedis,
			RateLimitAlgorithm:      config.AlgorithmFixedWindow,
			RedisURL:                "redis://localhost:6379/0",
			RateByIPTimeWindow:      5,
			RateByIPMaxRequests:     2,
			RateByIPBlockedDuration: 60,
			EnableTokenLimiting:     true,
			DefaultTokenTTL:         40,
			HTTPReadHeaderTimeout:   5 * time.Second,
			HTTPReadTimeout:         10 * time.Second,
			HTTPWriteTimeout:        15 * time.Second,
			HTTPIdleTimeout:         60 * time.Second,
		}
	}

	tests := []struct {
		name      string
		mutate    func(*config.Config)
		wantErr   string
		nilConfig bool
	}{
		{
			name:    "valid redis config",
			mutate:  func(_ *config.Config) {},
			wantErr: "",
		},
		{
			name: "valid production TLS redis config with query params",
			mutate: func(c *config.Config) {
				c.Port = "10000"
				c.RedisURL = fmt.Sprintf("rediss://default:%s@upstash.io:6379/0?dial_timeout=5s", "tls-pass")
			},
			wantErr: "",
		},
		{
			name: "valid memory config without redis url",
			mutate: func(c *config.Config) {
				c.StorageType = config.StorageTypeMemory
				c.RateLimitAlgorithm = config.AlgorithmSlidingWindow
				c.RedisURL = ""
			},
			wantErr: "",
		},
		{
			name:      "nil config",
			nilConfig: true,
			wantErr:   "config cannot be nil",
		},
		{
			name:    "propagates port validation error",
			mutate:  func(c *config.Config) { c.Port = "65536" },
			wantErr: "invalid PORT",
		},
		{
			name:    "propagates storage and algorithm validation error",
			mutate:  func(c *config.Config) { c.StorageType = "sqlite" },
			wantErr: "invalid STORAGE_TYPE",
		},
		{
			name:    "propagates rate-limit settings validation error",
			mutate:  func(c *config.Config) { c.RateByIPMaxRequests = 0 },
			wantErr: "invalid RATE_BY_IP_MAX_REQUESTS",
		},
		{
			name:    "propagates HTTP timeout validation error",
			mutate:  func(c *config.Config) { c.HTTPReadTimeout = 0 },
			wantErr: "invalid HTTP_READ_TIMEOUT",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var cfg *config.Config
			if !tc.nilConfig {
				cfg = validConfig()
				tc.mutate(cfg)
			}

			err := cfg.Validate()
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}

func TestConfig_LogValueAndString(t *testing.T) {
	secret := "ultra-secret-redis-password"
	cfg := &config.Config{
		Port:               "8080",
		StorageType:        config.StorageTypeRedis,
		RateLimitAlgorithm: config.AlgorithmFixedWindow,
		RedisURL:           fmt.Sprintf("rediss://default:%s@upstash.io:6379/0", secret),
		FailOpen:           true,
	}

	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	logger.Info("dumping config pointer and value", "ptr", cfg, "val", *cfg)

	assert.NotContains(t, buf.String(), secret)
	assert.Contains(t, buf.String(), "ptr.redis_url=rediss://redacted@upstash.io:6379/0")
	assert.Contains(t, buf.String(), "val.redis_url=rediss://redacted@upstash.io:6379/0")

	str := cfg.String()
	assert.NotContains(t, str, secret)
	assert.Contains(t, str, "rediss://redacted@upstash.io:6379/0")
}

func TestMaskRedisURL(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "empty string",
			raw:  "",
			want: "",
		},
		{
			name: "whitespace only",
			raw:  "   \t  ",
			want: "",
		},
		{
			name: "url without credentials",
			raw:  "redis://localhost:6379/0",
			want: "redis://localhost:6379/0",
		},
		{
			name: "url with user and password",
			raw:  fmt.Sprintf("rediss://default:%s@upstash.io:6379/0", "my-test-pass"),
			want: "rediss://redacted@upstash.io:6379/0",
		},
		{
			name: "url with username only",
			raw:  "redis://default@localhost:6379/0",
			want: "redis://redacted@localhost:6379/0",
		},
		{
			name: "url with password only",
			raw:  fmt.Sprintf("redis://:%s@localhost:6379/0", "my-test-pass"),
			want: "redis://redacted@localhost:6379/0",
		},
		{
			name: "url with surrounding whitespace and query params",
			raw:  fmt.Sprintf("  rediss://user:%s@host:6379/0?dial_timeout=5s  ", "my-test-pass"),
			want: "rediss://redacted@host:6379/0?dial_timeout=5s",
		},
		{
			name: "invalid url",
			raw:  "://invalid-url",
			want: "<invalid>",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, config.MaskRedisURL(tc.raw))
		})
	}
}
