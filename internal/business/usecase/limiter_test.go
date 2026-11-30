package usecase

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/Berchon/rate-limiter/internal/business/entity"
	"github.com/Berchon/rate-limiter/internal/business/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubLimiterStore struct {
	saveTokenConfigFn  func(ctx context.Context, cfg *entity.TokenConfig) error
	addRequestFn       func(ctx context.Context, key entity.LimiterKey, timestamp int64, maxRequests, timeWindowSec, blockedDuration int) (service.AddRequestResult, error)
	getConfigByTokenFn func(ctx context.Context, token string) (*entity.TokenConfig, error)
	blockFn            func(ctx context.Context, key entity.LimiterKey, durationSec int) error
	isBlockedFn        func(ctx context.Context, key entity.LimiterKey) (service.BlockStatus, error)
	resetKeyFn         func(ctx context.Context, key entity.LimiterKey) error
}

func (s *stubLimiterStore) SaveTokenConfig(ctx context.Context, cfg *entity.TokenConfig) error {
	if s.saveTokenConfigFn != nil {
		return s.saveTokenConfigFn(ctx, cfg)
	}
	return nil
}

func (s *stubLimiterStore) AddRequest(
	ctx context.Context,
	key entity.LimiterKey,
	timestamp int64,
	maxRequests, timeWindowSec, blockedDuration int,
) (service.AddRequestResult, error) {
	if s.addRequestFn != nil {
		return s.addRequestFn(ctx, key, timestamp, maxRequests, timeWindowSec, blockedDuration)
	}
	return service.AddRequestResult{Allowed: true}, nil
}

func (s *stubLimiterStore) GetConfigByToken(ctx context.Context, token string) (*entity.TokenConfig, error) {
	if s.getConfigByTokenFn != nil {
		return s.getConfigByTokenFn(ctx, token)
	}
	return nil, nil
}

func (s *stubLimiterStore) Block(ctx context.Context, key entity.LimiterKey, durationSec int) error {
	if s.blockFn != nil {
		return s.blockFn(ctx, key, durationSec)
	}
	return nil
}

func (s *stubLimiterStore) IsBlocked(ctx context.Context, key entity.LimiterKey) (service.BlockStatus, error) {
	if s.isBlockedFn != nil {
		return s.isBlockedFn(ctx, key)
	}
	return service.BlockStatus{}, nil
}

func (s *stubLimiterStore) ResetKey(ctx context.Context, key entity.LimiterKey) error {
	if s.resetKeyFn != nil {
		return s.resetKeyFn(ctx, key)
	}
	return nil
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func defaultTestConfig() RateLimiterConfig {
	return RateLimiterConfig{
		IPMaxRequests:       10,
		IPTimeWindowSec:     60,
		IPBlockedDuration:   300,
		EnableTokenLimiting: true,
		DefaultTokenTTL:     3600,
	}
}

func TestCreateToken(t *testing.T) {
	storeErr := errors.New("redis unavailable")

	tests := []struct {
		name            string
		storeNil        bool
		requestedTTL    int
		saveErr         error
		wantTTL         int
		wantErrContains string
		wantErrTarget   error
	}{
		{
			name:         "uses explicit positive token TTL",
			requestedTTL: 600,
			wantTTL:      600,
		},
		{
			name:         "falls back to default token TTL when zero",
			requestedTTL: 0,
			wantTTL:      3600,
		},
		{
			name:         "falls back to default token TTL when negative",
			requestedTTL: -10,
			wantTTL:      3600,
		},
		{
			name:            "wraps error when store fails to save token",
			requestedTTL:    600,
			saveErr:         storeErr,
			wantErrContains: "saving token config",
			wantErrTarget:   storeErr,
		},
		{
			name:            "returns ErrNilStore when store is nil",
			storeNil:        true,
			requestedTTL:    600,
			wantErrContains: "creating token",
			wantErrTarget:   ErrNilStore,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var savedCfg *entity.TokenConfig
			var capturedCtx context.Context

			var store service.LimiterStore
			if !tc.storeNil {
				store = &stubLimiterStore{
					saveTokenConfigFn: func(ctx context.Context, cfg *entity.TokenConfig) error {
						capturedCtx = ctx
						savedCfg = cfg
						return tc.saveErr
					},
				}
			}

			uc := NewRateLimiterUseCase(store, defaultTestConfig(), discardLogger())

			type ctxKey string
			ctx := context.WithValue(context.Background(), ctxKey("req"), "trace-1")

			cfg, err := uc.CreateToken(ctx, 10, 50, 120, tc.requestedTTL)
			if tc.wantErrTarget != nil {
				require.Error(t, err)
				assert.ErrorIs(t, err, tc.wantErrTarget)
				assert.ErrorContains(t, err, tc.wantErrContains)
				assert.Nil(t, cfg)
				return
			}

			require.NoError(t, err)
			require.NotNil(t, cfg)
			assert.Equal(t, ctx, capturedCtx)
			assert.Len(t, cfg.Token, tokenByteLength*2)
			assert.Equal(t, strings.ToLower(cfg.Token), cfg.Token)
			_, decodeErr := hex.DecodeString(cfg.Token)
			assert.NoError(t, decodeErr)
			assert.Equal(t, 10, cfg.TimeWindowSeconds)
			assert.Equal(t, 50, cfg.MaxRequests)
			assert.Equal(t, 120, cfg.BlockedDurationSeconds)
			assert.Equal(t, tc.wantTTL, cfg.TokenTTLSeconds)
			assert.Equal(t, cfg.CreatedAt.Add(time.Duration(tc.wantTTL)*time.Second), cfg.ExpiresAt)
			assert.Equal(t, cfg, savedCfg)
		})
	}

	t.Run("rejects invalid policy without calling store", func(t *testing.T) {
		saveCalled := false
		store := &stubLimiterStore{
			saveTokenConfigFn: func(_ context.Context, _ *entity.TokenConfig) error {
				saveCalled = true
				return nil
			},
		}

		cfgNoDefaultTTL := defaultTestConfig()
		cfgNoDefaultTTL.DefaultTokenTTL = 0
		uc := NewRateLimiterUseCase(store, cfgNoDefaultTTL, discardLogger())

		cfg, err := uc.CreateToken(context.Background(), 10, 50, 120, 0)
		require.Error(t, err)
		assert.ErrorContains(t, err, "creating token")
		assert.ErrorContains(t, err, "token TTL must be positive")
		assert.Nil(t, cfg)
		assert.False(t, saveCalled)
	})

	t.Run("generates distinct tokens across consecutive calls", func(t *testing.T) {
		uc := NewRateLimiterUseCase(&stubLimiterStore{}, defaultTestConfig(), discardLogger())

		first, err := uc.CreateToken(context.Background(), 10, 5, 0, 60)
		require.NoError(t, err)

		second, err := uc.CreateToken(context.Background(), 10, 5, 0, 60)
		require.NoError(t, err)

		assert.NotEqual(t, first.Token, second.Token)
	})
}

func TestValidateTokenPolicy(t *testing.T) {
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
		{name: "zero time window", timeWindow: 0, maxRequests: 5, blockedDuration: 10, tokenTTL: 60, wantErrContains: "time window must be positive"},
		{name: "negative time window", timeWindow: -1, maxRequests: 5, blockedDuration: 10, tokenTTL: 60, wantErrContains: "time window must be positive"},
		{name: "zero max requests", timeWindow: 10, maxRequests: 0, blockedDuration: 10, tokenTTL: 60, wantErrContains: "max requests must be positive"},
		{name: "negative max requests", timeWindow: 10, maxRequests: -2, blockedDuration: 10, tokenTTL: 60, wantErrContains: "max requests must be positive"},
		{name: "negative blocked duration", timeWindow: 10, maxRequests: 5, blockedDuration: -1, tokenTTL: 60, wantErrContains: "blocked duration cannot be negative"},
		{name: "zero token TTL", timeWindow: 10, maxRequests: 5, blockedDuration: 10, tokenTTL: 0, wantErrContains: "token TTL must be positive"},
		{name: "negative token TTL", timeWindow: 10, maxRequests: 5, blockedDuration: 10, tokenTTL: -10, wantErrContains: "token TTL must be positive"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateTokenPolicy(tc.timeWindow, tc.maxRequests, tc.blockedDuration, tc.tokenTTL)
			if tc.wantErrContains != "" {
				require.Error(t, err)
				assert.ErrorContains(t, err, tc.wantErrContains)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestAllowRequest(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 789*int(time.Millisecond), time.UTC)
	storeErr := errors.New("storage failure")

	tokenCfg := &entity.TokenConfig{
		Token:                  "secret-token-value",
		TimeWindowSeconds:      30,
		MaxRequests:            100,
		BlockedDurationSeconds: 180,
		TokenTTLSeconds:        3600,
	}

	tests := []struct {
		name            string
		cfg             RateLimiterConfig
		store           service.LimiterStore
		ip              string
		token           string
		wantDecision    *entity.RateLimitDecision
		wantErrTarget   error
		wantErrContains string
	}{
		{
			name:  "allows request under IP policy when no token is provided",
			cfg:   defaultTestConfig(),
			ip:    "192.168.1.10",
			token: "",
			store: &stubLimiterStore{
				addRequestFn: func(_ context.Context, key entity.LimiterKey, ts int64, maxReq, winSec, blockSec int) (service.AddRequestResult, error) {
					assert.Equal(t, "ip:192.168.1.10", key.String())
					assert.Equal(t, now.UnixMilli(), ts)
					assert.Equal(t, 10, maxReq)
					assert.Equal(t, 60, winSec)
					assert.Equal(t, 300, blockSec)
					return service.AddRequestResult{
						Allowed:      true,
						Remaining:    9,
						ResetSeconds: 60,
					}, nil
				},
			},
			wantDecision: &entity.RateLimitDecision{
				Allowed:           true,
				Limit:             10,
				Remaining:         9,
				ResetSeconds:      60,
				RetryAfterSeconds: 0,
				Reason:            "",
			},
		},
		{
			name: "ignores API token and applies IP policy when EnableTokenLimiting is false",
			cfg: RateLimiterConfig{
				IPMaxRequests:       5,
				IPTimeWindowSec:     10,
				IPBlockedDuration:   20,
				EnableTokenLimiting: false,
				DefaultTokenTTL:     3600,
			},
			ip:    "10.0.0.1",
			token: "secret-token-value",
			store: &stubLimiterStore{
				getConfigByTokenFn: func(_ context.Context, _ string) (*entity.TokenConfig, error) {
					t.Fatal("GetConfigByToken should not be called when token limiting is disabled")
					return nil, nil
				},
				addRequestFn: func(_ context.Context, key entity.LimiterKey, _ int64, maxReq, winSec, blockSec int) (service.AddRequestResult, error) {
					assert.Equal(t, "ip:10.0.0.1", key.String())
					assert.Equal(t, 5, maxReq)
					assert.Equal(t, 10, winSec)
					assert.Equal(t, 20, blockSec)
					return service.AddRequestResult{
						Allowed:      true,
						Remaining:    4,
						ResetSeconds: 10,
					}, nil
				},
			},
			wantDecision: &entity.RateLimitDecision{
				Allowed:           true,
				Limit:             5,
				Remaining:         4,
				ResetSeconds:      10,
				RetryAfterSeconds: 0,
				Reason:            "",
			},
		},
		{
			name:  "applies token policy when EnableTokenLimiting is true and token exists",
			cfg:   defaultTestConfig(),
			ip:    "10.0.0.2",
			token: "secret-token-value",
			store: &stubLimiterStore{
				getConfigByTokenFn: func(_ context.Context, token string) (*entity.TokenConfig, error) {
					assert.Equal(t, "secret-token-value", token)
					return tokenCfg, nil
				},
				addRequestFn: func(_ context.Context, key entity.LimiterKey, _ int64, maxReq, winSec, blockSec int) (service.AddRequestResult, error) {
					assert.Equal(t, "token:secret-token-value", key.String())
					assert.Equal(t, 100, maxReq)
					assert.Equal(t, 30, winSec)
					assert.Equal(t, 180, blockSec)
					return service.AddRequestResult{
						Allowed:      true,
						Remaining:    99,
						ResetSeconds: 30,
					}, nil
				},
			},
			wantDecision: &entity.RateLimitDecision{
				Allowed:           true,
				Limit:             100,
				Remaining:         99,
				ResetSeconds:      30,
				RetryAfterSeconds: 0,
				Reason:            "",
			},
		},
		{
			name:  "falls back to IP policy when token is not found or expired",
			cfg:   defaultTestConfig(),
			ip:    "10.0.0.3",
			token: "expired-token",
			store: &stubLimiterStore{
				getConfigByTokenFn: func(_ context.Context, _ string) (*entity.TokenConfig, error) {
					return nil, nil
				},
				addRequestFn: func(_ context.Context, key entity.LimiterKey, _ int64, maxReq, _, _ int) (service.AddRequestResult, error) {
					assert.Equal(t, "ip:10.0.0.3", key.String())
					assert.Equal(t, 10, maxReq)
					return service.AddRequestResult{
						Allowed:      true,
						Remaining:    9,
						ResetSeconds: 60,
					}, nil
				},
			},
			wantDecision: &entity.RateLimitDecision{
				Allowed:      true,
				Limit:        10,
				Remaining:    9,
				ResetSeconds: 60,
			},
		},
		{
			name:  "rejects immediately when key is already blocked",
			cfg:   defaultTestConfig(),
			ip:    "10.0.0.4",
			token: "",
			store: &stubLimiterStore{
				isBlockedFn: func(_ context.Context, key entity.LimiterKey) (service.BlockStatus, error) {
					assert.Equal(t, "ip:10.0.0.4", key.String())
					return service.BlockStatus{
						Blocked:          true,
						RemainingSeconds: 45,
					}, nil
				},
				addRequestFn: func(_ context.Context, _ entity.LimiterKey, _ int64, _, _, _ int) (service.AddRequestResult, error) {
					t.Fatal("AddRequest should not be called when key is already blocked")
					return service.AddRequestResult{}, nil
				},
			},
			wantDecision: &entity.RateLimitDecision{
				Allowed:           false,
				Limit:             10,
				Remaining:         0,
				ResetSeconds:      45,
				RetryAfterSeconds: 45,
				Reason:            reasonBlocked,
			},
		},
		{
			name:  "rejects when atomic store reports rate limit exceeded with retry-after",
			cfg:   defaultTestConfig(),
			ip:    "10.0.0.5",
			token: "",
			store: &stubLimiterStore{
				addRequestFn: func(_ context.Context, _ entity.LimiterKey, _ int64, _, _, _ int) (service.AddRequestResult, error) {
					return service.AddRequestResult{
						Allowed:           false,
						Remaining:         0,
						ResetSeconds:      300,
						RetryAfterSeconds: 300,
					}, nil
				},
				blockFn: func(_ context.Context, _ entity.LimiterKey, _ int) error {
					t.Fatal("Block should not be called again when atomic store already returned RetryAfterSeconds")
					return nil
				},
			},
			wantDecision: &entity.RateLimitDecision{
				Allowed:           false,
				Limit:             10,
				Remaining:         0,
				ResetSeconds:      300,
				RetryAfterSeconds: 300,
				Reason:            reasonLimitExceed,
			},
		},
		{
			name:  "allows request with valid unblocked token even when IP is blocked",
			cfg:   defaultTestConfig(),
			ip:    "10.0.0.6",
			token: "secret-token-value",
			store: &stubLimiterStore{
				getConfigByTokenFn: func(_ context.Context, _ string) (*entity.TokenConfig, error) {
					return tokenCfg, nil
				},
				isBlockedFn: func(_ context.Context, key entity.LimiterKey) (service.BlockStatus, error) {
					if key.Prefix == keyPrefixIP {
						return service.BlockStatus{Blocked: true, RemainingSeconds: 120}, nil
					}
					return service.BlockStatus{}, nil
				},
				addRequestFn: func(_ context.Context, key entity.LimiterKey, _ int64, maxReq, _, _ int) (service.AddRequestResult, error) {
					assert.Equal(t, "token:secret-token-value", key.String())
					assert.Equal(t, 100, maxReq)
					return service.AddRequestResult{Allowed: true, Remaining: 99, ResetSeconds: 30}, nil
				},
			},
			wantDecision: &entity.RateLimitDecision{
				Allowed:      true,
				Limit:        100,
				Remaining:    99,
				ResetSeconds: 30,
			},
		},
		{
			name:  "rejects under blocked IP when provided token is expired or unknown",
			cfg:   defaultTestConfig(),
			ip:    "10.0.0.7",
			token: "expired-token",
			store: &stubLimiterStore{
				getConfigByTokenFn: func(_ context.Context, _ string) (*entity.TokenConfig, error) {
					return nil, nil
				},
				isBlockedFn: func(_ context.Context, key entity.LimiterKey) (service.BlockStatus, error) {
					assert.Equal(t, "ip:10.0.0.7", key.String())
					return service.BlockStatus{Blocked: true, RemainingSeconds: 75}, nil
				},
				addRequestFn: func(_ context.Context, _ entity.LimiterKey, _ int64, _, _, _ int) (service.AddRequestResult, error) {
					t.Fatal("AddRequest should not be called when fallback IP is blocked")
					return service.AddRequestResult{}, nil
				},
			},
			wantDecision: &entity.RateLimitDecision{
				Allowed:           false,
				Limit:             10,
				Remaining:         0,
				ResetSeconds:      75,
				RetryAfterSeconds: 75,
				Reason:            reasonBlocked,
			},
		},
		{
			name:  "rejects under blocked token without falling back to unblocked IP",
			cfg:   defaultTestConfig(),
			ip:    "10.0.0.8",
			token: "secret-token-value",
			store: &stubLimiterStore{
				getConfigByTokenFn: func(_ context.Context, _ string) (*entity.TokenConfig, error) {
					return tokenCfg, nil
				},
				isBlockedFn: func(_ context.Context, key entity.LimiterKey) (service.BlockStatus, error) {
					assert.Equal(t, "token:secret-token-value", key.String())
					return service.BlockStatus{Blocked: true, RemainingSeconds: 50}, nil
				},
				addRequestFn: func(_ context.Context, _ entity.LimiterKey, _ int64, _, _, _ int) (service.AddRequestResult, error) {
					t.Fatal("AddRequest should not be called when token is blocked")
					return service.AddRequestResult{}, nil
				},
			},
			wantDecision: &entity.RateLimitDecision{
				Allowed:           false,
				Limit:             100,
				Remaining:         0,
				ResetSeconds:      50,
				RetryAfterSeconds: 50,
				Reason:            reasonBlocked,
			},
		},
		{
			name:  "delegates orphan blocked key without TTL to AddRequest for atomic healing",
			cfg:   defaultTestConfig(),
			ip:    "10.0.0.14",
			token: "",
			store: &stubLimiterStore{
				isBlockedFn: func(_ context.Context, _ entity.LimiterKey) (service.BlockStatus, error) {
					return service.BlockStatus{Blocked: true, RemainingSeconds: 0}, nil
				},
				addRequestFn: func(_ context.Context, key entity.LimiterKey, _ int64, _, _, blockSec int) (service.AddRequestResult, error) {
					assert.Equal(t, "ip:10.0.0.14", key.String())
					return service.AddRequestResult{
						Allowed:           false,
						Remaining:         0,
						ResetSeconds:      int64(blockSec),
						RetryAfterSeconds: blockSec,
					}, nil
				},
			},
			wantDecision: &entity.RateLimitDecision{
				Allowed:           false,
				Limit:             10,
				Remaining:         0,
				ResetSeconds:      300,
				RetryAfterSeconds: 300,
				Reason:            reasonLimitExceed,
			},
		},
		{
			name: "allows final slot when limit is 1 with Remaining zero",
			cfg: RateLimiterConfig{
				IPMaxRequests:       1,
				IPTimeWindowSec:     10,
				IPBlockedDuration:   0,
				EnableTokenLimiting: true,
			},
			ip:    "  10.0.0.15  ",
			token: "",
			store: &stubLimiterStore{
				addRequestFn: func(_ context.Context, key entity.LimiterKey, _ int64, maxReq, _, blockSec int) (service.AddRequestResult, error) {
					assert.Equal(t, "ip:10.0.0.15", key.String())
					assert.Equal(t, 1, maxReq)
					assert.Equal(t, 0, blockSec)
					return service.AddRequestResult{Allowed: true, Remaining: 0, ResetSeconds: 10}, nil
				},
			},
			wantDecision: &entity.RateLimitDecision{
				Allowed:      true,
				Limit:        1,
				Remaining:    0,
				ResetSeconds: 10,
			},
		},
		{
			name: "rejects without calling Block when blockedDuration is zero",
			cfg: RateLimiterConfig{
				IPMaxRequests:       1,
				IPTimeWindowSec:     10,
				IPBlockedDuration:   0,
				EnableTokenLimiting: true,
			},
			ip:    "10.0.0.16",
			token: "",
			store: &stubLimiterStore{
				addRequestFn: func(_ context.Context, _ entity.LimiterKey, _ int64, _, _, _ int) (service.AddRequestResult, error) {
					return service.AddRequestResult{Allowed: false, ResetSeconds: 7, RetryAfterSeconds: 0}, nil
				},
				blockFn: func(_ context.Context, _ entity.LimiterKey, _ int) error {
					t.Fatal("Block must not be called when BlockedDurationSeconds is zero")
					return nil
				},
			},
			wantDecision: &entity.RateLimitDecision{
				Allowed:           false,
				Limit:             1,
				Remaining:         0,
				ResetSeconds:      7,
				RetryAfterSeconds: 0,
				Reason:            reasonLimitExceed,
			},
		},
		{
			name:  "applies fallback Block with token key when token limit exceeded and store omits retry-after",
			cfg:   defaultTestConfig(),
			ip:    "10.0.0.17",
			token: "secret-token-value",
			store: &stubLimiterStore{
				getConfigByTokenFn: func(_ context.Context, _ string) (*entity.TokenConfig, error) {
					return tokenCfg, nil
				},
				addRequestFn: func(_ context.Context, _ entity.LimiterKey, _ int64, _, _, _ int) (service.AddRequestResult, error) {
					return service.AddRequestResult{Allowed: false, ResetSeconds: 30, RetryAfterSeconds: 0}, nil
				},
				blockFn: func(_ context.Context, key entity.LimiterKey, durationSec int) error {
					assert.Equal(t, "token:secret-token-value", key.String())
					assert.Equal(t, 180, durationSec)
					return nil
				},
			},
			wantDecision: &entity.RateLimitDecision{
				Allowed:           false,
				Limit:             100,
				Remaining:         0,
				ResetSeconds:      180,
				RetryAfterSeconds: 180,
				Reason:            reasonLimitExceed,
			},
		},
		{
			name:  "wraps error when GetConfigByToken fails",
			cfg:   defaultTestConfig(),
			ip:    "10.0.0.9",
			token: "some-token",
			store: &stubLimiterStore{
				getConfigByTokenFn: func(_ context.Context, _ string) (*entity.TokenConfig, error) {
					return nil, storeErr
				},
			},
			wantErrTarget:   storeErr,
			wantErrContains: "fetching token config",
		},
		{
			name:  "wraps error when IsBlocked fails",
			cfg:   defaultTestConfig(),
			ip:    "10.0.0.10",
			token: "",
			store: &stubLimiterStore{
				isBlockedFn: func(_ context.Context, _ entity.LimiterKey) (service.BlockStatus, error) {
					return service.BlockStatus{}, storeErr
				},
			},
			wantErrTarget:   storeErr,
			wantErrContains: "checking block status",
		},
		{
			name:  "wraps error when AddRequest fails",
			cfg:   defaultTestConfig(),
			ip:    "10.0.0.11",
			token: "",
			store: &stubLimiterStore{
				addRequestFn: func(_ context.Context, _ entity.LimiterKey, _ int64, _, _, _ int) (service.AddRequestResult, error) {
					return service.AddRequestResult{}, storeErr
				},
			},
			wantErrTarget:   storeErr,
			wantErrContains: "recording request",
		},
		{
			name:  "wraps error when fallback Block call fails",
			cfg:   defaultTestConfig(),
			ip:    "10.0.0.12",
			token: "",
			store: &stubLimiterStore{
				addRequestFn: func(_ context.Context, _ entity.LimiterKey, _ int64, _, _, _ int) (service.AddRequestResult, error) {
					return service.AddRequestResult{Allowed: false}, nil
				},
				blockFn: func(_ context.Context, _ entity.LimiterKey, _ int) error {
					return storeErr
				},
			},
			wantErrTarget:   storeErr,
			wantErrContains: "applying block",
		},
		{
			name:            "returns ErrNilStore when store is nil",
			cfg:             defaultTestConfig(),
			ip:              "10.0.0.13",
			token:           "",
			store:           nil,
			wantErrTarget:   ErrNilStore,
			wantErrContains: "evaluating rate limit",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			uc := NewRateLimiterUseCase(tc.store, tc.cfg, discardLogger())

			decision, err := uc.AllowRequest(context.Background(), tc.ip, tc.token, now)
			if tc.wantErrTarget != nil {
				require.Error(t, err)
				assert.ErrorIs(t, err, tc.wantErrTarget)
				assert.ErrorContains(t, err, tc.wantErrContains)
				assert.Nil(t, decision)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tc.wantDecision, decision)
		})
	}
}

func TestAllowRequest_ContextPropagation(t *testing.T) {
	type ctxKey string
	reqCtx := context.WithValue(context.Background(), ctxKey("trace"), "req-42")
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)

	t.Run("forwards context to GetConfigByToken, IsBlocked, AddRequest, and fallback Block", func(t *testing.T) {
		var gotGetCtx, gotIsBlockedCtx, gotAddCtx, gotBlockCtx context.Context
		store := &stubLimiterStore{
			getConfigByTokenFn: func(ctx context.Context, _ string) (*entity.TokenConfig, error) {
				gotGetCtx = ctx
				return &entity.TokenConfig{
					Token:                  "ctx-tok",
					MaxRequests:            1,
					TimeWindowSeconds:      10,
					BlockedDurationSeconds: 30,
					TokenTTLSeconds:        60,
				}, nil
			},
			isBlockedFn: func(ctx context.Context, _ entity.LimiterKey) (service.BlockStatus, error) {
				gotIsBlockedCtx = ctx
				return service.BlockStatus{}, nil
			},
			addRequestFn: func(ctx context.Context, _ entity.LimiterKey, _ int64, _, _, _ int) (service.AddRequestResult, error) {
				gotAddCtx = ctx
				return service.AddRequestResult{Allowed: false, ResetSeconds: 10, RetryAfterSeconds: 0}, nil
			},
			blockFn: func(ctx context.Context, _ entity.LimiterKey, _ int) error {
				gotBlockCtx = ctx
				return nil
			},
		}

		uc := NewRateLimiterUseCase(store, defaultTestConfig(), discardLogger())
		decision, err := uc.AllowRequest(reqCtx, "10.0.0.1", "ctx-tok", now)
		require.NoError(t, err)
		require.False(t, decision.Allowed)
		assert.Equal(t, reqCtx, gotGetCtx)
		assert.Equal(t, reqCtx, gotIsBlockedCtx)
		assert.Equal(t, reqCtx, gotAddCtx)
		assert.Equal(t, reqCtx, gotBlockCtx)
	})

	t.Run("wraps context cancellation and deadline exceeded errors", func(t *testing.T) {
		for _, ctxErr := range []error{context.Canceled, context.DeadlineExceeded} {
			store := &stubLimiterStore{
				addRequestFn: func(_ context.Context, _ entity.LimiterKey, _ int64, _, _, _ int) (service.AddRequestResult, error) {
					return service.AddRequestResult{}, ctxErr
				},
				isBlockedFn: func(_ context.Context, _ entity.LimiterKey) (service.BlockStatus, error) {
					return service.BlockStatus{}, nil
				},
			}
			uc := NewRateLimiterUseCase(store, defaultTestConfig(), discardLogger())

			_, err := uc.AllowRequest(context.Background(), "10.0.0.2", "", now)
			require.ErrorIs(t, err, ctxErr)
			assert.ErrorContains(t, err, "recording request")
		}
	})
}

func TestAllowRequest_DoesNotLogRawTokenAndHandlesNilLogger(t *testing.T) {
	t.Run("never logs raw API token across allowed, blocked, rejected, and fallback debug logs", func(t *testing.T) {
		secretToken := "super-secret-api-key-123456"
		cases := []struct {
			name  string
			store *stubLimiterStore
		}{
			{
				name: "allowed token request",
				store: &stubLimiterStore{
					getConfigByTokenFn: func(_ context.Context, _ string) (*entity.TokenConfig, error) {
						return &entity.TokenConfig{Token: secretToken, TimeWindowSeconds: 10, MaxRequests: 5, BlockedDurationSeconds: 60}, nil
					},
					addRequestFn: func(_ context.Context, _ entity.LimiterKey, _ int64, _, _, _ int) (service.AddRequestResult, error) {
						return service.AddRequestResult{Allowed: true, Remaining: 4, ResetSeconds: 10}, nil
					},
				},
			},
			{
				name: "blocked token request",
				store: &stubLimiterStore{
					getConfigByTokenFn: func(_ context.Context, _ string) (*entity.TokenConfig, error) {
						return &entity.TokenConfig{Token: secretToken, TimeWindowSeconds: 10, MaxRequests: 5, BlockedDurationSeconds: 60}, nil
					},
					isBlockedFn: func(_ context.Context, _ entity.LimiterKey) (service.BlockStatus, error) {
						return service.BlockStatus{Blocked: true, RemainingSeconds: 30}, nil
					},
				},
			},
			{
				name: "rate limit exceeded token request",
				store: &stubLimiterStore{
					getConfigByTokenFn: func(_ context.Context, _ string) (*entity.TokenConfig, error) {
						return &entity.TokenConfig{Token: secretToken, TimeWindowSeconds: 10, MaxRequests: 5, BlockedDurationSeconds: 60}, nil
					},
					addRequestFn: func(_ context.Context, _ entity.LimiterKey, _ int64, _, _, _ int) (service.AddRequestResult, error) {
						return service.AddRequestResult{Allowed: false, ResetSeconds: 60, RetryAfterSeconds: 60}, nil
					},
				},
			},
			{
				name: "expired or unknown token falling back to IP",
				store: &stubLimiterStore{
					getConfigByTokenFn: func(_ context.Context, _ string) (*entity.TokenConfig, error) {
						return nil, nil
					},
					addRequestFn: func(_ context.Context, _ entity.LimiterKey, _ int64, _, _, _ int) (service.AddRequestResult, error) {
						return service.AddRequestResult{Allowed: true, Remaining: 9, ResetSeconds: 60}, nil
					},
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var buf bytes.Buffer
				logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))

				uc := NewRateLimiterUseCase(tc.store, defaultTestConfig(), logger)
				decision, err := uc.AllowRequest(context.Background(), "127.0.0.1", secretToken, time.Now())
				require.NoError(t, err)
				require.NotNil(t, decision)
				assert.NotEmpty(t, buf.String())
				assert.NotContains(t, buf.String(), secretToken)
			})
		}
	})

	t.Run("falls back to slog.Default when logger is nil", func(t *testing.T) {
		store := &stubLimiterStore{
			addRequestFn: func(_ context.Context, _ entity.LimiterKey, _ int64, _, _, _ int) (service.AddRequestResult, error) {
				return service.AddRequestResult{Allowed: true, Remaining: 9, ResetSeconds: 60}, nil
			},
		}

		uc := NewRateLimiterUseCase(store, defaultTestConfig(), nil)
		decision, err := uc.AllowRequest(context.Background(), "127.0.0.1", "", time.Now())
		require.NoError(t, err)
		assert.True(t, decision.Allowed)
	})
}

func TestIsBlocked(t *testing.T) {
	storeErr := errors.New("connection lost")
	key := *entity.NewLimiterKey("ip", "127.0.0.1")

	tests := []struct {
		name            string
		store           service.LimiterStore
		wantBlocked     bool
		wantRemaining   int
		wantErrTarget   error
		wantErrContains string
	}{
		{
			name: "returns blocked status and remaining seconds",
			store: &stubLimiterStore{
				isBlockedFn: func(_ context.Context, gotKey entity.LimiterKey) (service.BlockStatus, error) {
					assert.Equal(t, key, gotKey)
					return service.BlockStatus{Blocked: true, RemainingSeconds: 25}, nil
				},
			},
			wantBlocked:   true,
			wantRemaining: 25,
		},
		{
			name: "returns not blocked when key has no active block",
			store: &stubLimiterStore{
				isBlockedFn: func(_ context.Context, _ entity.LimiterKey) (service.BlockStatus, error) {
					return service.BlockStatus{Blocked: false, RemainingSeconds: 0}, nil
				},
			},
			wantBlocked:   false,
			wantRemaining: 0,
		},
		{
			name: "wraps store error",
			store: &stubLimiterStore{
				isBlockedFn: func(_ context.Context, _ entity.LimiterKey) (service.BlockStatus, error) {
					return service.BlockStatus{}, storeErr
				},
			},
			wantErrTarget:   storeErr,
			wantErrContains: "checking block status",
		},
		{
			name: "wraps context cancellation error",
			store: &stubLimiterStore{
				isBlockedFn: func(_ context.Context, _ entity.LimiterKey) (service.BlockStatus, error) {
					return service.BlockStatus{}, context.Canceled
				},
			},
			wantErrTarget:   context.Canceled,
			wantErrContains: "checking block status",
		},
		{
			name: "wraps context deadline exceeded error",
			store: &stubLimiterStore{
				isBlockedFn: func(_ context.Context, _ entity.LimiterKey) (service.BlockStatus, error) {
					return service.BlockStatus{}, context.DeadlineExceeded
				},
			},
			wantErrTarget:   context.DeadlineExceeded,
			wantErrContains: "checking block status",
		},
		{
			name:            "returns ErrNilStore when store is nil",
			store:           nil,
			wantErrTarget:   ErrNilStore,
			wantErrContains: "checking block status",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var gotCtx context.Context
			store := tc.store
			if stub, ok := store.(*stubLimiterStore); ok {
				origFn := stub.isBlockedFn
				store = &stubLimiterStore{
					isBlockedFn: func(callCtx context.Context, k entity.LimiterKey) (service.BlockStatus, error) {
						gotCtx = callCtx
						return origFn(callCtx, k)
					},
				}
			}

			uc := NewRateLimiterUseCase(store, defaultTestConfig(), discardLogger())

			type ctxKey string
			ctx := context.WithValue(context.Background(), ctxKey("req"), "check-1")

			blocked, remaining, err := uc.IsBlocked(ctx, key)
			if tc.store != nil {
				assert.Equal(t, ctx, gotCtx)
			}
			if tc.wantErrTarget != nil {
				require.Error(t, err)
				assert.ErrorIs(t, err, tc.wantErrTarget)
				assert.ErrorContains(t, err, tc.wantErrContains)
				assert.False(t, blocked)
				assert.Zero(t, remaining)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tc.wantBlocked, blocked)
			assert.Equal(t, tc.wantRemaining, remaining)
		})
	}
}

func TestAllowRequest_TokenNormalization(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	tokenCfg := &entity.TokenConfig{
		Token:                  "secret-token-value",
		MaxRequests:            100,
		TimeWindowSeconds:      10,
		BlockedDurationSeconds: 60,
		TokenTTLSeconds:        3600,
	}

	t.Run("forwards normalized token to lookup and key construction", func(t *testing.T) {
		var lookedUpToken string
		var recordedKey entity.LimiterKey

		store := &stubLimiterStore{
			getConfigByTokenFn: func(_ context.Context, token string) (*entity.TokenConfig, error) {
				lookedUpToken = token
				return tokenCfg, nil
			},
			addRequestFn: func(_ context.Context, key entity.LimiterKey, _ int64, _, _, _ int) (service.AddRequestResult, error) {
				recordedKey = key
				return service.AddRequestResult{Allowed: true, Remaining: 99, ResetSeconds: 10}, nil
			},
		}

		uc := NewRateLimiterUseCase(store, defaultTestConfig(), discardLogger())
		decision, err := uc.AllowRequest(context.Background(), "192.0.2.1", "  token: secret-token-value  ", now)
		require.NoError(t, err)
		assert.True(t, decision.Allowed)
		assert.Equal(t, "secret-token-value", lookedUpToken)
		assert.Equal(t, *entity.NewLimiterKey("token", "secret-token-value"), recordedKey)
	})

	t.Run("falls back to IP without querying store when token normalizes to empty", func(t *testing.T) {
		lookupCalled := false
		var recordedKey entity.LimiterKey

		store := &stubLimiterStore{
			getConfigByTokenFn: func(_ context.Context, _ string) (*entity.TokenConfig, error) {
				lookupCalled = true
				return tokenCfg, nil
			},
			addRequestFn: func(_ context.Context, key entity.LimiterKey, _ int64, _, _, _ int) (service.AddRequestResult, error) {
				recordedKey = key
				return service.AddRequestResult{Allowed: true, Remaining: 9, ResetSeconds: 60}, nil
			},
		}

		uc := NewRateLimiterUseCase(store, defaultTestConfig(), discardLogger())
		decision, err := uc.AllowRequest(context.Background(), "192.0.2.2", "  token:  ", now)
		require.NoError(t, err)
		assert.True(t, decision.Allowed)
		assert.False(t, lookupCalled)
		assert.Equal(t, *entity.NewLimiterKey("ip", "192.0.2.2"), recordedKey)
	})
}

func TestRateLimiterUseCase_resolvePolicy(t *testing.T) {
	storeErr := errors.New("store read failure")
	tokenCfg := &entity.TokenConfig{
		Token:                  "valid-tok",
		MaxRequests:            50,
		TimeWindowSeconds:      20,
		BlockedDurationSeconds: 100,
	}

	t.Run("returns token policy when enabled and token exists", func(t *testing.T) {
		uc := &rateLimiterUseCase{
			store: &stubLimiterStore{
				getConfigByTokenFn: func(_ context.Context, tok string) (*entity.TokenConfig, error) {
					assert.Equal(t, "valid-tok", tok)
					return tokenCfg, nil
				},
			},
			cfg:    defaultTestConfig(),
			logger: discardLogger(),
		}

		policy, err := uc.resolvePolicy(context.Background(), "10.0.0.1", " token:valid-tok ")
		require.NoError(t, err)
		assert.Equal(t, *entity.NewLimiterKey(keyPrefixToken, "valid-tok"), policy.key)
		assert.Equal(t, tokenCfg, policy.cfg)
	})

	t.Run("falls back to trimmed IP policy when token is missing and does not log token", func(t *testing.T) {
		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
		uc := &rateLimiterUseCase{
			store: &stubLimiterStore{
				getConfigByTokenFn: func(_ context.Context, _ string) (*entity.TokenConfig, error) {
					return nil, nil
				},
			},
			cfg:    defaultTestConfig(),
			logger: logger,
		}

		policy, err := uc.resolvePolicy(context.Background(), "  10.0.0.2  ", "missing-secret-tok")
		require.NoError(t, err)
		assert.Equal(t, *entity.NewLimiterKey(keyPrefixIP, "10.0.0.2"), policy.key)
		assert.Equal(t, 10, policy.cfg.MaxRequests)
		assert.Contains(t, logBuf.String(), "falling back to ip policy")
		assert.NotContains(t, logBuf.String(), "missing-secret-tok")
	})

	t.Run("skips store lookup when token limiting is disabled", func(t *testing.T) {
		cfg := defaultTestConfig()
		cfg.EnableTokenLimiting = false
		uc := &rateLimiterUseCase{
			store: &stubLimiterStore{
				getConfigByTokenFn: func(_ context.Context, _ string) (*entity.TokenConfig, error) {
					t.Fatal("GetConfigByToken must not be called when disabled")
					return nil, nil
				},
			},
			cfg:    cfg,
			logger: discardLogger(),
		}

		policy, err := uc.resolvePolicy(context.Background(), "10.0.0.3", "valid-tok")
		require.NoError(t, err)
		assert.Equal(t, *entity.NewLimiterKey(keyPrefixIP, "10.0.0.3"), policy.key)
	})

	t.Run("wraps store error from GetConfigByToken", func(t *testing.T) {
		uc := &rateLimiterUseCase{
			store: &stubLimiterStore{
				getConfigByTokenFn: func(_ context.Context, _ string) (*entity.TokenConfig, error) {
					return nil, storeErr
				},
			},
			cfg:    defaultTestConfig(),
			logger: discardLogger(),
		}

		_, err := uc.resolvePolicy(context.Background(), "10.0.0.4", "valid-tok")
		require.ErrorIs(t, err, storeErr)
		assert.ErrorContains(t, err, "fetching token config")
	})
}

func TestRateLimiterUseCase_checkBlocked(t *testing.T) {
	storeErr := errors.New("redis timeout")
	secretToken := "blocked-secret-token"
	policy := resolvedPolicy{
		key: *entity.NewLimiterKey(keyPrefixToken, secretToken),
		cfg: &entity.TokenConfig{
			Token:                  secretToken,
			MaxRequests:            25,
			BlockedDurationSeconds: 60,
		},
	}

	t.Run("returns nil when key is not blocked", func(t *testing.T) {
		uc := &rateLimiterUseCase{
			store: &stubLimiterStore{
				isBlockedFn: func(_ context.Context, _ entity.LimiterKey) (service.BlockStatus, error) {
					return service.BlockStatus{Blocked: false}, nil
				},
			},
			logger: discardLogger(),
		}

		decision, err := uc.checkBlocked(context.Background(), policy)
		require.NoError(t, err)
		assert.Nil(t, decision)
	})

	t.Run("returns nil for orphan block with non-positive remaining seconds so AddRequest can heal it", func(t *testing.T) {
		uc := &rateLimiterUseCase{
			store: &stubLimiterStore{
				isBlockedFn: func(_ context.Context, _ entity.LimiterKey) (service.BlockStatus, error) {
					return service.BlockStatus{Blocked: true, RemainingSeconds: 0}, nil
				},
			},
			logger: discardLogger(),
		}

		decision, err := uc.checkBlocked(context.Background(), policy)
		require.NoError(t, err)
		assert.Nil(t, decision)
	})

	t.Run("returns blocked decision and logs without leaking raw token", func(t *testing.T) {
		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
		uc := &rateLimiterUseCase{
			store: &stubLimiterStore{
				isBlockedFn: func(_ context.Context, _ entity.LimiterKey) (service.BlockStatus, error) {
					return service.BlockStatus{Blocked: true, RemainingSeconds: 42}, nil
				},
			},
			logger: logger,
		}

		decision, err := uc.checkBlocked(context.Background(), policy)
		require.NoError(t, err)
		assert.Equal(t, &entity.RateLimitDecision{
			Allowed:           false,
			Limit:             25,
			Remaining:         0,
			ResetSeconds:      42,
			RetryAfterSeconds: 42,
			Reason:            reasonBlocked,
		}, decision)
		assert.Contains(t, logBuf.String(), "request rejected: key is blocked")
		assert.Contains(t, logBuf.String(), "key_type=token")
		assert.NotContains(t, logBuf.String(), secretToken)
	})

	t.Run("wraps store error", func(t *testing.T) {
		uc := &rateLimiterUseCase{
			store: &stubLimiterStore{
				isBlockedFn: func(_ context.Context, _ entity.LimiterKey) (service.BlockStatus, error) {
					return service.BlockStatus{}, storeErr
				},
			},
			logger: discardLogger(),
		}

		decision, err := uc.checkBlocked(context.Background(), policy)
		require.ErrorIs(t, err, storeErr)
		assert.ErrorContains(t, err, "checking block status")
		assert.Nil(t, decision)
	})
}

func TestRateLimiterUseCase_buildAllowedDecision(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	secretToken := "secret-allowed-token-999"
	uc := &rateLimiterUseCase{logger: logger}
	policy := resolvedPolicy{
		key: *entity.NewLimiterKey(keyPrefixToken, secretToken),
		cfg: &entity.TokenConfig{
			Token:       secretToken,
			MaxRequests: 25,
		},
	}

	decision := uc.buildAllowedDecision(policy, service.AddRequestResult{
		Allowed:      true,
		Remaining:    24,
		ResetSeconds: 30,
	})

	assert.Equal(t, &entity.RateLimitDecision{
		Allowed:           true,
		Limit:             25,
		Remaining:         24,
		ResetSeconds:      30,
		RetryAfterSeconds: 0,
		Reason:            "",
	}, decision)
	assert.Contains(t, logBuf.String(), "request allowed")
	assert.Contains(t, logBuf.String(), "key_type=token")
	assert.NotContains(t, logBuf.String(), secretToken)
}

func TestRateLimiterUseCase_buildRejectedDecision(t *testing.T) {
	secretToken := "secret-rejected-token-999"
	policy := resolvedPolicy{
		key: *entity.NewLimiterKey(keyPrefixToken, secretToken),
		cfg: &entity.TokenConfig{
			Token:                  secretToken,
			MaxRequests:            15,
			BlockedDurationSeconds: 90,
		},
	}

	t.Run("builds rejected decision and logs without leaking raw token", func(t *testing.T) {
		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
		uc := &rateLimiterUseCase{logger: logger}

		decision, err := uc.buildRejectedDecision(context.Background(), policy, service.AddRequestResult{
			Allowed:           false,
			ResetSeconds:      90,
			RetryAfterSeconds: 90,
		})
		require.NoError(t, err)
		assert.Equal(t, &entity.RateLimitDecision{
			Allowed:           false,
			Limit:             15,
			Remaining:         0,
			ResetSeconds:      90,
			RetryAfterSeconds: 90,
			Reason:            reasonLimitExceed,
		}, decision)
		assert.Contains(t, logBuf.String(), "request rejected: rate limit exceeded")
		assert.Contains(t, logBuf.String(), "key_type=token")
		assert.Contains(t, logBuf.String(), "retry_after_sec=90")
		assert.NotContains(t, logBuf.String(), secretToken)
	})

	t.Run("propagates error when ensureBlocked fails", func(t *testing.T) {
		blockErr := errors.New("redis write timeout")
		uc := &rateLimiterUseCase{
			store: &stubLimiterStore{
				blockFn: func(_ context.Context, _ entity.LimiterKey, _ int) error {
					return blockErr
				},
			},
			logger: discardLogger(),
		}

		decision, err := uc.buildRejectedDecision(context.Background(), policy, service.AddRequestResult{
			Allowed:           false,
			RetryAfterSeconds: 0,
		})
		require.Error(t, err)
		assert.ErrorIs(t, err, blockErr)
		assert.ErrorContains(t, err, "applying block")
		assert.Nil(t, decision)
	})
}

func TestRateLimiterUseCase_ensureBlocked(t *testing.T) {
	blockErr := errors.New("store unavailable")
	key := *entity.NewLimiterKey(keyPrefixIP, "192.0.2.60")

	tests := []struct {
		name            string
		blockedDuration int
		result          service.AddRequestResult
		blockErr        error
		wantBlockCalled bool
		wantRetryAfter  int
		wantResetSec    int64
		wantErrTarget   error
	}{
		{
			name:            "uses store retry-after and positive reset without calling Block",
			blockedDuration: 300,
			result:          service.AddRequestResult{ResetSeconds: 180, RetryAfterSeconds: 120},
			wantBlockCalled: false,
			wantRetryAfter:  120,
			wantResetSec:    180,
		},
		{
			name:            "defaults zero ResetSeconds to RetryAfterSeconds",
			blockedDuration: 300,
			result:          service.AddRequestResult{ResetSeconds: 0, RetryAfterSeconds: 120},
			wantBlockCalled: false,
			wantRetryAfter:  120,
			wantResetSec:    120,
		},
		{
			name:            "defaults negative ResetSeconds to RetryAfterSeconds",
			blockedDuration: 300,
			result:          service.AddRequestResult{ResetSeconds: -10, RetryAfterSeconds: 75},
			wantBlockCalled: false,
			wantRetryAfter:  75,
			wantResetSec:    75,
		},
		{
			name:            "calls store Block when store omits RetryAfterSeconds and BlockedDurationSeconds is positive",
			blockedDuration: 300,
			result:          service.AddRequestResult{ResetSeconds: 60, RetryAfterSeconds: 0},
			wantBlockCalled: true,
			wantRetryAfter:  300,
			wantResetSec:    300,
		},
		{
			name:            "skips store Block when BlockedDurationSeconds is zero",
			blockedDuration: 0,
			result:          service.AddRequestResult{ResetSeconds: 15, RetryAfterSeconds: 0},
			wantBlockCalled: false,
			wantRetryAfter:  0,
			wantResetSec:    15,
		},
		{
			name:            "skips store Block when BlockedDurationSeconds is negative",
			blockedDuration: -5,
			result:          service.AddRequestResult{ResetSeconds: 20, RetryAfterSeconds: 0},
			wantBlockCalled: false,
			wantRetryAfter:  0,
			wantResetSec:    20,
		},
		{
			name:            "wraps error when store Block fails",
			blockedDuration: 60,
			result:          service.AddRequestResult{ResetSeconds: 10, RetryAfterSeconds: 0},
			blockErr:        blockErr,
			wantBlockCalled: true,
			wantErrTarget:   blockErr,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			blockCalled := false
			store := &stubLimiterStore{
				blockFn: func(_ context.Context, gotKey entity.LimiterKey, durationSec int) error {
					blockCalled = true
					assert.Equal(t, key, gotKey)
					assert.Equal(t, tc.blockedDuration, durationSec)
					return tc.blockErr
				},
			}
			uc := &rateLimiterUseCase{store: store, logger: discardLogger()}
			policy := resolvedPolicy{
				key: key,
				cfg: &entity.TokenConfig{BlockedDurationSeconds: tc.blockedDuration},
			}

			retryAfter, resetSec, err := uc.ensureBlocked(context.Background(), policy, tc.result)
			assert.Equal(t, tc.wantBlockCalled, blockCalled)

			if tc.wantErrTarget != nil {
				require.Error(t, err)
				assert.ErrorIs(t, err, tc.wantErrTarget)
				assert.ErrorContains(t, err, "applying block")
				assert.Zero(t, retryAfter)
				assert.Zero(t, resetSec)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tc.wantRetryAfter, retryAfter)
			assert.Equal(t, tc.wantResetSec, resetSec)
		})
	}
}
