package usecase_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Berchon/rate-limiter/internal/business/entity"
	"github.com/Berchon/rate-limiter/internal/business/service"
	"github.com/Berchon/rate-limiter/internal/business/usecase"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeRuntimeStore struct {
	mu      sync.Mutex
	alg     service.Algorithm
	tokens  map[string]*entity.TokenConfig
	lastReq struct {
		key             entity.LimiterKey
		maxRequests     int
		timeWindowSec   int
		blockedDuration int
	}
}

func newFakeRuntimeStore() *fakeRuntimeStore {
	return &fakeRuntimeStore{
		alg:    service.AlgorithmFixedWindow,
		tokens: make(map[string]*entity.TokenConfig),
	}
}

func (f *fakeRuntimeStore) SetAlgorithm(alg service.Algorithm) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.alg = alg
	return nil
}

func (f *fakeRuntimeStore) SaveTokenConfig(_ context.Context, cfg *entity.TokenConfig) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := *cfg
	f.tokens[cfg.Token] = &cp
	return nil
}

func (f *fakeRuntimeStore) GetConfigByToken(_ context.Context, token string) (*entity.TokenConfig, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cfg, ok := f.tokens[token]
	if !ok {
		return nil, nil
	}
	cp := *cfg
	return &cp, nil
}

func (f *fakeRuntimeStore) AddRequest(_ context.Context, key entity.LimiterKey, _ int64, maxRequests, timeWindowSec, blockedDuration int) (service.AddRequestResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastReq.key = key
	f.lastReq.maxRequests = maxRequests
	f.lastReq.timeWindowSec = timeWindowSec
	f.lastReq.blockedDuration = blockedDuration
	return service.AddRequestResult{Allowed: true, Remaining: maxRequests - 1, ResetSeconds: int64(timeWindowSec)}, nil
}

func (f *fakeRuntimeStore) Block(_ context.Context, _ entity.LimiterKey, _ int) error {
	return nil
}

func (f *fakeRuntimeStore) IsBlocked(_ context.Context, _ entity.LimiterKey) (service.BlockStatus, error) {
	return service.BlockStatus{}, nil
}

func (f *fakeRuntimeStore) ResetKey(_ context.Context, _ entity.LimiterKey) error {
	return nil
}

type fakeSwitcher struct {
	mu    sync.Mutex
	calls []service.Algorithm
	err   error
}

func (f *fakeSwitcher) SetAlgorithm(alg service.Algorithm) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, alg)
	return f.err
}

func validSettings() usecase.RuntimeSettings {
	return usecase.RuntimeSettings{
		RateLimiterConfig: usecase.RateLimiterConfig{
			IPMaxRequests:       2,
			IPTimeWindowSec:     10,
			IPBlockedDuration:   30,
			EnableTokenLimiting: true,
			DefaultTokenTTL:     60,
		},
		FailOpen:  false,
		Algorithm: service.AlgorithmFixedWindow,
	}
}

func TestRuntimeSettings_Validate(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*usecase.RuntimeSettings)
		wantErr string
	}{
		{name: "valid settings", mutate: func(*usecase.RuntimeSettings) {}},
		{name: "sliding window is valid", mutate: func(s *usecase.RuntimeSettings) { s.Algorithm = service.AlgorithmSlidingWindow }},
		{name: "fail open and token limiting off are valid", mutate: func(s *usecase.RuntimeSettings) {
			s.FailOpen = true
			s.EnableTokenLimiting = false
		}},
		{name: "zero time window", mutate: func(s *usecase.RuntimeSettings) { s.IPTimeWindowSec = 0 }, wantErr: "RATE_BY_IP_TIME_WINDOW"},
		{name: "time window above one year", mutate: func(s *usecase.RuntimeSettings) { s.IPTimeWindowSec = usecase.MaxRuntimeSeconds + 1 }, wantErr: "RATE_BY_IP_TIME_WINDOW"},
		{name: "time window at the cap", mutate: func(s *usecase.RuntimeSettings) { s.IPTimeWindowSec = usecase.MaxRuntimeSeconds }},
		{name: "negative max requests", mutate: func(s *usecase.RuntimeSettings) { s.IPMaxRequests = -1 }, wantErr: "RATE_BY_IP_MAX_REQUESTS"},
		{name: "max requests above cap", mutate: func(s *usecase.RuntimeSettings) { s.IPMaxRequests = usecase.MaxRuntimeRequests + 1 }, wantErr: "RATE_BY_IP_MAX_REQUESTS"},
		{name: "max requests at the cap", mutate: func(s *usecase.RuntimeSettings) { s.IPMaxRequests = usecase.MaxRuntimeRequests }},
		{name: "zero blocked duration", mutate: func(s *usecase.RuntimeSettings) { s.IPBlockedDuration = 0 }, wantErr: "RATE_BY_IP_BLOCKED_DURATION"},
		{name: "blocked duration above one year", mutate: func(s *usecase.RuntimeSettings) { s.IPBlockedDuration = usecase.MaxRuntimeSeconds + 1 }, wantErr: "RATE_BY_IP_BLOCKED_DURATION"},
		{name: "zero token ttl", mutate: func(s *usecase.RuntimeSettings) { s.DefaultTokenTTL = 0 }, wantErr: "DEFAULT_TOKEN_TTL"},
		{name: "token ttl above one year", mutate: func(s *usecase.RuntimeSettings) { s.DefaultTokenTTL = usecase.MaxRuntimeSeconds + 1 }, wantErr: "DEFAULT_TOKEN_TTL"},
		{name: "empty algorithm", mutate: func(s *usecase.RuntimeSettings) { s.Algorithm = "" }, wantErr: "RATE_LIMIT_ALGORITHM"},
		{name: "unknown algorithm", mutate: func(s *usecase.RuntimeSettings) { s.Algorithm = "token_bucket" }, wantErr: "RATE_LIMIT_ALGORITHM"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := validSettings()
			tc.mutate(&s)

			err := s.Validate()
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, usecase.ErrInvalidRuntimeSettings)
			assert.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestNewRuntimeConfig(t *testing.T) {
	t.Run("rejects invalid initial settings", func(t *testing.T) {
		s := validSettings()
		s.IPMaxRequests = 0

		rc, err := usecase.NewRuntimeConfig(s, nil, nil)
		require.ErrorIs(t, err, usecase.ErrInvalidRuntimeSettings)
		assert.Nil(t, rc)
	})

	t.Run("defaults nil logger to slog.Default when initial settings are valid", func(t *testing.T) {
		s := validSettings()

		rc, err := usecase.NewRuntimeConfig(s, nil, nil)
		require.NoError(t, err)
		require.NotNil(t, rc)
		assert.Equal(t, s, rc.Snapshot())

		next := validSettings()
		next.IPMaxRequests = 15
		require.NoError(t, rc.Update(next))
		assert.Equal(t, 15, rc.Current().IPMaxRequests)
	})

	t.Run("exposes initial settings through every accessor", func(t *testing.T) {
		s := validSettings()
		s.FailOpen = true

		rc, err := usecase.NewRuntimeConfig(s, nil, newQuietLogger())
		require.NoError(t, err)
		assert.Equal(t, s, rc.Snapshot())
		assert.Equal(t, s.RateLimiterConfig, rc.Current())
		assert.True(t, rc.FailOpen())
	})
}

func TestRuntimeConfig_Update(t *testing.T) {
	t.Run("applies valid settings without touching the store when the algorithm is unchanged", func(t *testing.T) {
		switcher := &fakeSwitcher{}
		rc, err := usecase.NewRuntimeConfig(validSettings(), switcher, newQuietLogger())
		require.NoError(t, err)

		next := validSettings()
		next.IPMaxRequests = 50
		next.FailOpen = true
		require.NoError(t, rc.Update(next))

		assert.Equal(t, next, rc.Snapshot())
		assert.Empty(t, switcher.calls)
	})

	t.Run("switches the store algorithm when it changes", func(t *testing.T) {
		switcher := &fakeSwitcher{}
		rc, err := usecase.NewRuntimeConfig(validSettings(), switcher, newQuietLogger())
		require.NoError(t, err)

		next := validSettings()
		next.Algorithm = service.AlgorithmSlidingWindow
		require.NoError(t, rc.Update(next))

		assert.Equal(t, []service.Algorithm{service.AlgorithmSlidingWindow}, switcher.calls)
		assert.Equal(t, service.AlgorithmSlidingWindow, rc.Snapshot().Algorithm)
	})

	t.Run("keeps previous settings when validation fails", func(t *testing.T) {
		switcher := &fakeSwitcher{}
		rc, err := usecase.NewRuntimeConfig(validSettings(), switcher, newQuietLogger())
		require.NoError(t, err)

		next := validSettings()
		next.Algorithm = service.AlgorithmSlidingWindow
		next.IPTimeWindowSec = 0
		require.ErrorIs(t, rc.Update(next), usecase.ErrInvalidRuntimeSettings)

		assert.Equal(t, validSettings(), rc.Snapshot())
		assert.Empty(t, switcher.calls, "store must not be touched by an invalid update")
	})

	t.Run("keeps previous settings when the store refuses the switch", func(t *testing.T) {
		switcher := &fakeSwitcher{err: errors.New("boom")}
		rc, err := usecase.NewRuntimeConfig(validSettings(), switcher, newQuietLogger())
		require.NoError(t, err)

		next := validSettings()
		next.Algorithm = service.AlgorithmSlidingWindow
		next.IPMaxRequests = 99
		require.ErrorContains(t, rc.Update(next), "switching algorithm")

		assert.Equal(t, validSettings(), rc.Snapshot())
	})

	t.Run("reports unsupported switching when there is no switcher", func(t *testing.T) {
		rc, err := usecase.NewRuntimeConfig(validSettings(), nil, newQuietLogger())
		require.NoError(t, err)

		next := validSettings()
		next.Algorithm = service.AlgorithmSlidingWindow
		require.ErrorIs(t, rc.Update(next), usecase.ErrAlgorithmSwitchUnsupported)
		assert.Equal(t, validSettings(), rc.Snapshot())

		next = validSettings()
		next.IPMaxRequests = 7
		require.NoError(t, rc.Update(next), "non-algorithm changes never need a switcher")
	})

	t.Run("is safe under concurrent updates and reads", func(t *testing.T) {
		rc, err := usecase.NewRuntimeConfig(validSettings(), &fakeSwitcher{}, newQuietLogger())
		require.NoError(t, err)

		var wg sync.WaitGroup
		for i := 1; i <= 30; i++ {
			wg.Add(2)
			go func() {
				defer wg.Done()
				next := validSettings()
				next.IPMaxRequests = i
				assert.NoError(t, rc.Update(next))
			}()
			go func() {
				defer wg.Done()
				snap := rc.Snapshot()
				assert.NoError(t, snap.Validate(), "readers must never observe a torn snapshot")
			}()
		}
		wg.Wait()
	})
}

func TestRateLimiterUseCase_WithSource_AppliesUpdatesImmediately(t *testing.T) {
	ctx := context.Background()
	now := time.Now()

	newSubject := func(t *testing.T) (*fakeRuntimeStore, *usecase.RuntimeConfig, usecase.RateLimiterUseCase) {
		t.Helper()
		store := newFakeRuntimeStore()
		rc, err := usecase.NewRuntimeConfig(validSettings(), store, newQuietLogger())
		require.NoError(t, err)
		uc := usecase.NewRateLimiterUseCaseWithSource(store, rc, newQuietLogger())
		return store, rc, uc
	}

	t.Run("IP limits follow the live settings", func(t *testing.T) {
		store, rc, uc := newSubject(t)

		dec, err := uc.AllowRequest(ctx, "192.0.2.1", "", now)
		require.NoError(t, err)
		assert.Equal(t, 2, dec.Limit)

		next := validSettings()
		next.IPMaxRequests = 9
		next.IPTimeWindowSec = 25
		next.IPBlockedDuration = 45
		require.NoError(t, rc.Update(next))

		dec, err = uc.AllowRequest(ctx, "192.0.2.2", "", now)
		require.NoError(t, err)
		assert.Equal(t, 9, dec.Limit)
		assert.Equal(t, 25, store.lastReq.timeWindowSec)
		assert.Equal(t, 45, store.lastReq.blockedDuration)
	})

	t.Run("token limiting toggle follows the live settings", func(t *testing.T) {
		_, rc, uc := newSubject(t)

		tok, err := uc.CreateToken(ctx, 10, 77, 30, 60)
		require.NoError(t, err)

		dec, err := uc.AllowRequest(ctx, "192.0.2.3", tok.Token, now)
		require.NoError(t, err)
		assert.Equal(t, 77, dec.Limit, "token policy wins while token limiting is enabled")

		next := validSettings()
		next.IPMaxRequests = 9
		next.EnableTokenLimiting = false
		require.NoError(t, rc.Update(next))

		dec, err = uc.AllowRequest(ctx, "192.0.2.3", tok.Token, now)
		require.NoError(t, err)
		assert.Equal(t, 9, dec.Limit, "token ignored once token limiting is disabled")
	})

	t.Run("default token TTL follows the live settings", func(t *testing.T) {
		_, rc, uc := newSubject(t)

		next := validSettings()
		next.DefaultTokenTTL = 123
		require.NoError(t, rc.Update(next))

		tok, err := uc.CreateToken(ctx, 10, 5, 30, 0)
		require.NoError(t, err)
		assert.Equal(t, 123, tok.TokenTTLSeconds)
	})

	t.Run("algorithm switch updates the underlying store switcher", func(t *testing.T) {
		store, rc, _ := newSubject(t)

		next := validSettings()
		next.Algorithm = service.AlgorithmSlidingWindow
		next.TrustProxy = true
		require.NoError(t, rc.Update(next))

		assert.Equal(t, service.AlgorithmSlidingWindow, store.alg)
		assert.True(t, rc.TrustProxy())
	})
}
