package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Berchon/rate-limiter/internal/business/service"
	"github.com/Berchon/rate-limiter/internal/business/usecase"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeRuntimeSettings struct {
	mu        sync.Mutex
	settings  usecase.RuntimeSettings
	updateErr error
	updates   []usecase.RuntimeSettings
}

func (f *fakeRuntimeSettings) Snapshot() usecase.RuntimeSettings {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.settings
}

func (f *fakeRuntimeSettings) Update(next usecase.RuntimeSettings) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updates = append(f.updates, next)
	if f.updateErr != nil {
		return f.updateErr
	}
	f.settings = next
	return nil
}

func initialRuntimeSettings() usecase.RuntimeSettings {
	return usecase.RuntimeSettings{
		RateLimiterConfig: usecase.RateLimiterConfig{
			IPMaxRequests:       2,
			IPTimeWindowSec:     5,
			IPBlockedDuration:   60,
			EnableTokenLimiting: true,
			DefaultTokenTTL:     40,
		},
		TrustProxy: true,
		Algorithm:  service.AlgorithmFixedWindow,
	}
}

const validUpdateBody = `{
	"rate_limit_algorithm": "sliding_window",
	"fail_open": true,
	"trust_proxy": false,
	"rate_by_ip_time_window": 20,
	"rate_by_ip_max_requests": 8,
	"rate_by_ip_blocked_duration": 45,
	"enable_token_limiting": false,
	"default_token_ttl": 300
}`

func newRuntimePlayground(t *testing.T, rt RuntimeSettingsService) PlaygroundHandler {
	t.Helper()
	return NewPlaygroundHandler(
		PlaygroundConfig{StorageType: "memory"},
		newDiscardLogger(),
		WithRuntimeSettings(rt),
	)
}

func doConfigRequest(h PlaygroundHandler, method, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/playground/config", strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.Handle(rec, req)
	return rec
}

func decodeConfig(t *testing.T, rec *httptest.ResponseRecorder) PlaygroundConfig {
	t.Helper()
	var cfg PlaygroundConfig
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &cfg))
	return cfg
}

func decodeErrorMessage(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var resp errorResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	return resp.Error
}

func TestPlaygroundHandler_RuntimeConfig_Get(t *testing.T) {
	t.Run("reports live settings merged with the static storage type", func(t *testing.T) {
		rt := &fakeRuntimeSettings{settings: initialRuntimeSettings()}
		h := newRuntimePlayground(t, rt)

		rec := doConfigRequest(h, http.MethodGet, "")

		require.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, noStoreCacheControl, rec.Header().Get("Cache-Control"))
		assert.Equal(t, PlaygroundConfig{
			StorageType:             "memory",
			RateLimitAlgorithm:      "fixed_window",
			FailOpen:                false,
			TrustProxy:              true,
			RateByIPTimeWindow:      5,
			RateByIPMaxRequests:     2,
			RateByIPBlockedDuration: 60,
			EnableTokenLimiting:     true,
			DefaultTokenTTL:         40,
		}, decodeConfig(t, rec))
	})

	t.Run("ignores nil options when wiring runtime settings", func(t *testing.T) {
		rt := &fakeRuntimeSettings{settings: initialRuntimeSettings()}
		h := NewPlaygroundHandler(PlaygroundConfig{StorageType: "memory"}, nil, nil, WithRuntimeSettings(rt))

		rec := doConfigRequest(h, http.MethodGet, "")

		require.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, 2, decodeConfig(t, rec).RateByIPMaxRequests)
	})

	t.Run("serves the static config when no runtime service is wired", func(t *testing.T) {
		h := NewPlaygroundHandler(PlaygroundConfig{StorageType: "redis", RateByIPMaxRequests: 3}, nil)

		rec := doConfigRequest(h, http.MethodGet, "")

		require.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, 3, decodeConfig(t, rec).RateByIPMaxRequests)
	})
}

func TestPlaygroundHandler_RuntimeConfig_Put(t *testing.T) {
	t.Run("applies a full valid snapshot and echoes the new config", func(t *testing.T) {
		rt := &fakeRuntimeSettings{settings: initialRuntimeSettings()}
		h := newRuntimePlayground(t, rt)

		rec := doConfigRequest(h, http.MethodPut, validUpdateBody)

		require.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, noStoreCacheControl, rec.Header().Get("Cache-Control"))
		assert.Equal(t, PlaygroundConfig{
			StorageType:             "memory",
			RateLimitAlgorithm:      "sliding_window",
			FailOpen:                true,
			TrustProxy:              false,
			RateByIPTimeWindow:      20,
			RateByIPMaxRequests:     8,
			RateByIPBlockedDuration: 45,
			EnableTokenLimiting:     false,
			DefaultTokenTTL:         300,
		}, decodeConfig(t, rec))
		require.Len(t, rt.updates, 1)
		assert.Equal(t, service.AlgorithmSlidingWindow, rt.updates[0].Algorithm)
		assert.False(t, rt.updates[0].TrustProxy)
	})

	t.Run("normalizes algorithm casing and whitespace", func(t *testing.T) {
		rt := &fakeRuntimeSettings{settings: initialRuntimeSettings()}
		h := newRuntimePlayground(t, rt)

		body := strings.Replace(validUpdateBody, `"sliding_window"`, `"  Sliding_Window "`, 1)
		rec := doConfigRequest(h, http.MethodPut, body)

		require.Equal(t, http.StatusOK, rec.Code)
		require.Len(t, rt.updates, 1)
		assert.Equal(t, service.AlgorithmSlidingWindow, rt.updates[0].Algorithm)
	})

	rejected := []struct {
		name       string
		body       string
		wantStatus int
		wantMsg    string
	}{
		{name: "empty body", body: ``, wantStatus: http.StatusBadRequest, wantMsg: "invalid request body"},
		{name: "malformed json", body: `{`, wantStatus: http.StatusBadRequest, wantMsg: "invalid request body"},
		{name: "unknown field", body: strings.Replace(validUpdateBody, `"fail_open"`, `"storage_type": "redis", "fail_open"`, 1), wantStatus: http.StatusBadRequest, wantMsg: "invalid request body"},
		{name: "wrong type", body: strings.Replace(validUpdateBody, `"fail_open": true`, `"fail_open": "yes"`, 1), wantStatus: http.StatusBadRequest, wantMsg: "invalid request body"},
		{name: "trailing data", body: validUpdateBody + `{}`, wantStatus: http.StatusBadRequest, wantMsg: "invalid request body"},
		{name: "missing every field", body: `{}`, wantStatus: http.StatusBadRequest, wantMsg: "missing required fields: rate_limit_algorithm, fail_open, trust_proxy, rate_by_ip_time_window, rate_by_ip_max_requests, rate_by_ip_blocked_duration, enable_token_limiting, default_token_ttl"},
		{name: "one missing field", body: strings.Replace(validUpdateBody, `"fail_open": true,`, ``, 1), wantStatus: http.StatusBadRequest, wantMsg: "missing required fields: fail_open"},
		{name: "explicit null counts as missing", body: strings.Replace(validUpdateBody, `"default_token_ttl": 300`, `"default_token_ttl": null`, 1), wantStatus: http.StatusBadRequest, wantMsg: "missing required fields: default_token_ttl"},
		{name: "body above the size limit", body: `{"rate_limit_algorithm":"` + strings.Repeat("a", maxRuntimeConfigBodyBytes) + `"}`, wantStatus: http.StatusRequestEntityTooLarge, wantMsg: "request body too large"},
	}
	for _, tc := range rejected {
		t.Run("rejects "+tc.name, func(t *testing.T) {
			rt := &fakeRuntimeSettings{settings: initialRuntimeSettings()}
			h := newRuntimePlayground(t, rt)

			rec := doConfigRequest(h, http.MethodPut, tc.body)

			require.Equal(t, tc.wantStatus, rec.Code)
			assert.Equal(t, tc.wantMsg, decodeErrorMessage(t, rec))
			assert.Empty(t, rt.updates, "nothing may reach the runtime service")
		})
	}

	updateErrors := []struct {
		name       string
		err        error
		wantStatus int
		wantMsg    string
	}{
		{name: "domain validation error", err: errors.Join(usecase.ErrInvalidRuntimeSettings, errors.New("RATE_BY_IP_MAX_REQUESTS must be positive, got 0")), wantStatus: http.StatusBadRequest, wantMsg: "invalid runtime settings\nRATE_BY_IP_MAX_REQUESTS must be positive, got 0"},
		{name: "unsupported algorithm switch", err: usecase.ErrAlgorithmSwitchUnsupported, wantStatus: http.StatusConflict, wantMsg: "the active storage backend cannot switch algorithm at runtime"},
		{name: "unexpected failure hides internals", err: errors.New("redis exploded: secret-host:6379"), wantStatus: http.StatusInternalServerError, wantMsg: "failed to update runtime configuration"},
	}
	for _, tc := range updateErrors {
		t.Run("maps update error: "+tc.name, func(t *testing.T) {
			rt := &fakeRuntimeSettings{settings: initialRuntimeSettings(), updateErr: tc.err}
			h := newRuntimePlayground(t, rt)

			rec := doConfigRequest(h, http.MethodPut, validUpdateBody)

			require.Equal(t, tc.wantStatus, rec.Code)
			assert.Equal(t, tc.wantMsg, decodeErrorMessage(t, rec))
			assert.Equal(t, initialRuntimeSettings(), rt.Snapshot(), "failed update must not change settings")
		})
	}

	t.Run("returns 501 when runtime configuration is not wired", func(t *testing.T) {
		h := NewPlaygroundHandler(PlaygroundConfig{}, nil)

		rec := doConfigRequest(h, http.MethodPut, validUpdateBody)

		require.Equal(t, http.StatusNotImplemented, rec.Code)
		assert.Equal(t, "runtime configuration is not available", decodeErrorMessage(t, rec))
	})

	t.Run("logs unexpected failures without leaking them to the client", func(t *testing.T) {
		var logBuf bytes.Buffer
		rt := &fakeRuntimeSettings{settings: initialRuntimeSettings(), updateErr: errors.New("disk on fire")}
		h := NewPlaygroundHandler(PlaygroundConfig{}, slog.New(slog.NewTextHandler(&logBuf, nil)), WithRuntimeSettings(rt))

		rec := doConfigRequest(h, http.MethodPut, validUpdateBody)

		require.Equal(t, http.StatusInternalServerError, rec.Code)
		assert.NotContains(t, rec.Body.String(), "disk on fire")
		assert.Contains(t, logBuf.String(), "failed to update runtime settings")
		assert.Contains(t, logBuf.String(), "disk on fire")
	})
}

func TestPlaygroundHandler_RuntimeConfig_MethodNotAllowed(t *testing.T) {
	rt := &fakeRuntimeSettings{settings: initialRuntimeSettings()}
	h := newRuntimePlayground(t, rt)

	for _, method := range []string{http.MethodPost, http.MethodPatch, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			rec := doConfigRequest(h, method, validUpdateBody)

			require.Equal(t, http.StatusMethodNotAllowed, rec.Code)
			assert.Equal(t, "GET, HEAD, PUT", rec.Header().Get("Allow"))
			assert.Equal(t, "method not allowed", decodeErrorMessage(t, rec))
			assert.Empty(t, rt.updates)
		})
	}
}
