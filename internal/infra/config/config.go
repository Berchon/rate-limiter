// Package config loads, validates, and exposes application configuration from environment variables.
package config

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Berchon/rate-limiter/internal/business/entity"
	"github.com/Berchon/rate-limiter/internal/business/service"
	"github.com/joho/godotenv"
	"github.com/spf13/viper"
)

const (
	// StorageTypeRedis selects Redis as the rate-limiter storage backend.
	StorageTypeRedis = "redis"
	// StorageTypeMemory selects in-memory storage as the rate-limiter backend.
	StorageTypeMemory = "memory"

	// AlgorithmFixedWindow selects the fixed-window counter rate-limiting algorithm.
	AlgorithmFixedWindow = string(service.AlgorithmFixedWindow)
	// AlgorithmSlidingWindow selects the sliding-window log rate-limiting algorithm.
	AlgorithmSlidingWindow = string(service.AlgorithmSlidingWindow)
)

// BuildVersion holds the application release version injected at build time via -ldflags.
var BuildVersion = "dev"

// Config holds the application runtime configuration.
type Config struct {
	AppEnv                  string        `mapstructure:"APP_ENV"`
	AppVersion              string        `mapstructure:"APP_VERSION"`
	Port                    string        `mapstructure:"PORT"`
	StorageType             string        `mapstructure:"STORAGE_TYPE"`
	RateLimitAlgorithm      string        `mapstructure:"RATE_LIMIT_ALGORITHM"`
	RedisURL                string        `mapstructure:"REDIS_URL"`
	RateByIPTimeWindow      int           `mapstructure:"RATE_BY_IP_TIME_WINDOW"`
	RateByIPMaxRequests     int           `mapstructure:"RATE_BY_IP_MAX_REQUESTS"`
	RateByIPBlockedDuration int           `mapstructure:"RATE_BY_IP_BLOCKED_DURATION"`
	EnableTokenLimiting     bool          `mapstructure:"ENABLE_TOKEN_LIMITING"`
	DefaultTokenTTL         int           `mapstructure:"DEFAULT_TOKEN_TTL"`
	FailOpen                bool          `mapstructure:"FAIL_OPEN"`
	TrustProxy              bool          `mapstructure:"TRUST_PROXY"`
	HTTPReadHeaderTimeout   time.Duration `mapstructure:"HTTP_READ_HEADER_TIMEOUT"`
	HTTPReadTimeout         time.Duration `mapstructure:"HTTP_READ_TIMEOUT"`
	HTTPWriteTimeout        time.Duration `mapstructure:"HTTP_WRITE_TIMEOUT"`
	HTTPIdleTimeout         time.Duration `mapstructure:"HTTP_IDLE_TIMEOUT"`
}

// LoadConfig loads configuration from .env and environment variables using the default slog logger.
func LoadConfig() (*Config, error) {
	return LoadConfigWithLogger(slog.Default())
}

// LoadConfigWithLogger loads and validates configuration using the provided structured logger.
func LoadConfigWithLogger(logger *slog.Logger) (*Config, error) {
	if logger == nil {
		logger = slog.Default()
	}

	loadDotEnv(logger)

	v := newConfigViper()

	var cfg Config
	if err := v.Unmarshal(&cfg); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}

	cfg.normalize()
	cfg.applyMetadataDefaults()

	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	logLoadedConfig(logger, &cfg)

	return &cfg, nil
}

// Validate checks that all required configuration invariants hold.
func (c *Config) Validate() error {
	if c == nil {
		return errors.New("config cannot be nil")
	}
	if err := validatePort(c.Port); err != nil {
		return err
	}
	if err := c.validateStorageAndAlgorithm(); err != nil {
		return err
	}
	if err := c.validateRateLimitSettings(); err != nil {
		return err
	}
	return c.validateHTTPTimeouts()
}

// LogValue implements slog.LogValuer to prevent leaking Redis credentials when logging Config.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(c.logAttrs()...)
}

func (c Config) logAttrs() []slog.Attr {
	return []slog.Attr{
		slog.String("app_env", c.AppEnv),
		slog.String("app_version", c.AppVersion),
		slog.String("port", c.Port),
		slog.String("storage_type", c.StorageType),
		slog.String("rate_limit_algorithm", c.RateLimitAlgorithm),
		slog.String("redis_url", MaskRedisURL(c.RedisURL)),
		slog.Int("rate_by_ip_time_window", c.RateByIPTimeWindow),
		slog.Int("rate_by_ip_max_requests", c.RateByIPMaxRequests),
		slog.Int("rate_by_ip_blocked_duration", c.RateByIPBlockedDuration),
		slog.Bool("enable_token_limiting", c.EnableTokenLimiting),
		slog.Int("default_token_ttl", c.DefaultTokenTTL),
		slog.Bool("fail_open", c.FailOpen),
		slog.Bool("trust_proxy", c.TrustProxy),
		slog.Duration("http_read_header_timeout", c.HTTPReadHeaderTimeout),
		slog.Duration("http_read_timeout", c.HTTPReadTimeout),
		slog.Duration("http_write_timeout", c.HTTPWriteTimeout),
		slog.Duration("http_idle_timeout", c.HTTPIdleTimeout),
	}
}

// String returns a safe, credential-redacted summary of the configuration.
func (c Config) String() string {
	return fmt.Sprintf(
		"Config{Port:%s StorageType:%s RateLimitAlgorithm:%s RedisURL:%s FailOpen:%t}",
		c.Port,
		c.StorageType,
		c.RateLimitAlgorithm,
		MaskRedisURL(c.RedisURL),
		c.FailOpen,
	)
}

// MaskRedisURL redacts credentials from a Redis connection URL for safe logging.
func MaskRedisURL(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}

	u, err := url.Parse(trimmed)
	if err != nil {
		return "<invalid>"
	}

	if u.User != nil {
		u.User = url.User("redacted")
	}

	return u.String()
}

func loadDotEnv(logger *slog.Logger) {
	if err := godotenv.Load(".env"); err != nil {
		logger.Info("no .env file found, reading configuration from environment variables")
	}
}

func newConfigViper() *viper.Viper {
	v := viper.New()
	v.SetDefault("APP_ENV", "local")
	v.SetDefault("APP_VERSION", BuildVersion)
	v.SetDefault("PORT", "8080")
	v.SetDefault("STORAGE_TYPE", StorageTypeRedis)
	v.SetDefault("RATE_LIMIT_ALGORITHM", AlgorithmFixedWindow)
	v.SetDefault("REDIS_URL", "redis://localhost:6379/0")
	v.SetDefault("RATE_BY_IP_TIME_WINDOW", 5)
	v.SetDefault("RATE_BY_IP_MAX_REQUESTS", 2)
	v.SetDefault("RATE_BY_IP_BLOCKED_DURATION", 60)
	v.SetDefault("ENABLE_TOKEN_LIMITING", true)
	v.SetDefault("DEFAULT_TOKEN_TTL", 40)
	v.SetDefault("FAIL_OPEN", false)
	v.SetDefault("TRUST_PROXY", true)
	v.SetDefault("HTTP_READ_HEADER_TIMEOUT", 5*time.Second)
	v.SetDefault("HTTP_READ_TIMEOUT", 10*time.Second)
	v.SetDefault("HTTP_WRITE_TIMEOUT", 15*time.Second)
	v.SetDefault("HTTP_IDLE_TIMEOUT", 60*time.Second)

	v.AutomaticEnv()
	return v
}

func (c *Config) normalize() {
	c.AppEnv = strings.ToLower(strings.TrimSpace(c.AppEnv))
	c.AppVersion = strings.TrimSpace(c.AppVersion)
	c.Port = strings.TrimSpace(c.Port)
	c.StorageType = strings.ToLower(strings.TrimSpace(c.StorageType))
	c.RateLimitAlgorithm = strings.ToLower(strings.TrimSpace(c.RateLimitAlgorithm))
	c.RedisURL = strings.TrimSpace(c.RedisURL)
}

func (c *Config) applyMetadataDefaults() {
	if c.AppEnv == "" {
		c.AppEnv = "local"
	}
	if c.AppVersion == "" {
		c.AppVersion = strings.TrimSpace(BuildVersion)
		if c.AppVersion == "" {
			c.AppVersion = "dev"
		}
	}
}

func logLoadedConfig(logger *slog.Logger, cfg *Config) {
	logger.LogAttrs(context.Background(), slog.LevelInfo, "configuration loaded", cfg.logAttrs()...)
}

func validatePort(port string) error {
	portNum, err := strconv.ParseUint(port, 10, 16)
	if err != nil || portNum == 0 {
		return fmt.Errorf("invalid PORT %q: must be an integer between 1 and 65535", port)
	}
	return nil
}

func (c *Config) validateStorageAndAlgorithm() error {
	switch c.StorageType {
	case StorageTypeRedis, StorageTypeMemory:
	default:
		return fmt.Errorf("invalid STORAGE_TYPE %q: must be %q or %q", c.StorageType, StorageTypeRedis, StorageTypeMemory)
	}

	if !service.Algorithm(c.RateLimitAlgorithm).Valid() {
		return fmt.Errorf("invalid RATE_LIMIT_ALGORITHM %q: must be %q or %q", c.RateLimitAlgorithm, AlgorithmFixedWindow, AlgorithmSlidingWindow)
	}

	if c.StorageType == StorageTypeRedis {
		return validateRedisURL(c.RedisURL)
	}
	return nil
}

func (c *Config) validateRateLimitSettings() error {
	checks := []struct {
		name  string
		value int
		max   int
	}{
		{"RATE_BY_IP_TIME_WINDOW", c.RateByIPTimeWindow, entity.MaxPolicySeconds},
		{"RATE_BY_IP_MAX_REQUESTS", c.RateByIPMaxRequests, entity.MaxPolicyRequests},
		{"RATE_BY_IP_BLOCKED_DURATION", c.RateByIPBlockedDuration, entity.MaxPolicySeconds},
		{"DEFAULT_TOKEN_TTL", c.DefaultTokenTTL, entity.MaxPolicySeconds},
	}

	for _, check := range checks {
		if check.value <= 0 || check.value > check.max {
			return fmt.Errorf("invalid %s %d: must be between 1 and %d", check.name, check.value, check.max)
		}
	}
	return nil
}

func (c *Config) validateHTTPTimeouts() error {
	checks := []struct {
		name  string
		value time.Duration
	}{
		{"HTTP_READ_HEADER_TIMEOUT", c.HTTPReadHeaderTimeout},
		{"HTTP_READ_TIMEOUT", c.HTTPReadTimeout},
		{"HTTP_WRITE_TIMEOUT", c.HTTPWriteTimeout},
		{"HTTP_IDLE_TIMEOUT", c.HTTPIdleTimeout},
	}

	for _, check := range checks {
		if check.value <= 0 {
			return fmt.Errorf("invalid %s %s: must be positive", check.name, check.value)
		}
	}
	return nil
}

func validateRedisURL(rawURL string) error {
	if rawURL == "" {
		return errors.New("invalid REDIS_URL: cannot be empty when STORAGE_TYPE is redis")
	}

	u, err := url.Parse(rawURL)
	if err != nil {
		return errors.New("invalid REDIS_URL: malformed URL syntax")
	}

	if u.Scheme != "redis" && u.Scheme != "rediss" {
		return fmt.Errorf("invalid REDIS_URL scheme %q: must be redis or rediss", u.Scheme)
	}

	if u.Hostname() == "" {
		return errors.New("invalid REDIS_URL: host cannot be empty")
	}

	return nil
}
