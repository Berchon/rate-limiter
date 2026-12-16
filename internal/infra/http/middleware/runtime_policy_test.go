package middleware

import (
	"errors"
	"io"
	"log/slog"
	stdhttp "net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/Berchon/rate-limiter/internal/business/entity"
	usecaseMock "github.com/Berchon/rate-limiter/internal/business/usecase/mock"
)

func TestRateLimitMiddleware_FailOpenPolicyIsEvaluatedPerRequest(t *testing.T) {
	limiter := usecaseMock.NewMockRateLimiterUseCase(t)
	limiter.EXPECT().
		AllowRequest(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return((*entity.RateLimitDecision)(nil), errors.New("store down"))

	var failOpen atomic.Bool
	mw := NewRateLimitMiddlewareWithPolicy(limiter, failOpen.Load, slog.New(slog.NewTextHandler(io.Discard, nil)))
	newRequest := func() *stdhttp.Request {
		req := httptest.NewRequest(stdhttp.MethodGet, "/protected", nil)
		req.RemoteAddr = "192.0.2.1:1234"
		return req
	}

	rr, _, nextCalled := executeMiddlewareRequest(mw, newRequest())
	assert.Equal(t, stdhttp.StatusServiceUnavailable, rr.Code)
	assert.False(t, nextCalled)

	failOpen.Store(true)
	rr, _, nextCalled = executeMiddlewareRequest(mw, newRequest())
	assert.Equal(t, stdhttp.StatusOK, rr.Code)
	assert.True(t, nextCalled)

	failOpen.Store(false)
	rr, _, nextCalled = executeMiddlewareRequest(mw, newRequest())
	assert.Equal(t, stdhttp.StatusServiceUnavailable, rr.Code)
	assert.False(t, nextCalled)
}

func TestNewRateLimitMiddlewareWithPolicy_NilPolicyDefaultsToFailClosed(t *testing.T) {
	limiter := usecaseMock.NewMockRateLimiterUseCase(t)
	limiter.EXPECT().
		AllowRequest(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return((*entity.RateLimitDecision)(nil), errors.New("store down"))

	mw := NewRateLimitMiddlewareWithPolicy(limiter, nil, nil)
	req := httptest.NewRequest(stdhttp.MethodGet, "/protected", nil)
	req.RemoteAddr = "192.0.2.1:1234"

	rr, _, nextCalled := executeMiddlewareRequest(mw, req)

	require.Equal(t, stdhttp.StatusServiceUnavailable, rr.Code)
	assert.False(t, nextCalled)
}

func TestRateLimitMiddleware_TrustProxyPolicyIsEvaluatedPerRequest(t *testing.T) {
	limiter := usecaseMock.NewMockRateLimiterUseCase(t)
	limiter.EXPECT().
		AllowRequest(mock.Anything, "198.51.100.7", "", mock.Anything).
		Return(&entity.RateLimitDecision{Allowed: true, Limit: 5, Remaining: 4, ResetSeconds: 60}, nil).
		Once()
	limiter.EXPECT().
		AllowRequest(mock.Anything, "192.0.2.1", "", mock.Anything).
		Return(&entity.RateLimitDecision{Allowed: true, Limit: 5, Remaining: 4, ResetSeconds: 60}, nil).
		Once()

	var trustProxy atomic.Bool
	trustProxy.Store(true)

	mw := NewRateLimitMiddlewareWithPolicy(
		limiter,
		func() bool { return false },
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		WithTrustProxyPolicy(trustProxy.Load),
		WithTrustProxyPolicy(nil),
	)
	newRequest := func() *stdhttp.Request {
		req := httptest.NewRequest(stdhttp.MethodGet, "/protected", nil)
		req.RemoteAddr = "192.0.2.1:1234"
		req.Header.Set("X-Forwarded-For", "198.51.100.7")
		return req
	}

	rr, _, nextCalled := executeMiddlewareRequest(mw, newRequest())
	assert.Equal(t, stdhttp.StatusOK, rr.Code)
	assert.True(t, nextCalled)

	trustProxy.Store(false)
	rr, _, nextCalled = executeMiddlewareRequest(mw, newRequest())
	assert.Equal(t, stdhttp.StatusOK, rr.Code)
	assert.True(t, nextCalled)
}
