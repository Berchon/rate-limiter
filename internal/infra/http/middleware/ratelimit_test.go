package middleware

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	stdhttp "net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/Berchon/rate-limiter/internal/business/entity"
	usecaseMock "github.com/Berchon/rate-limiter/internal/business/usecase/mock"
)

const (
	expectedExceededError    = "you have reached the maximum number of requests or actions allowed within a certain time frame"
	expectedUnavailableError = "service temporarily unavailable"
)

func executeMiddlewareRequest(mw RateLimitMiddleware, req *stdhttp.Request) (*httptest.ResponseRecorder, string, bool) {
	rr := httptest.NewRecorder()
	nextCalled := false
	mw.Handle(stdhttp.HandlerFunc(func(w stdhttp.ResponseWriter, _ *stdhttp.Request) {
		nextCalled = true
		w.WriteHeader(stdhttp.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})).ServeHTTP(rr, req)

	body, _ := io.ReadAll(rr.Body)
	return rr, string(body), nextCalled
}

func TestRateLimitMiddleware_Handle(t *testing.T) {
	type contextKey string
	const traceKey contextKey = "trace_id"

	tests := []struct {
		name               string
		remoteAddr         string
		xForwardedFor      string
		apiKey             string
		expectedIP         string
		expectedToken      string
		failOpen           bool
		decision           *entity.RateLimitDecision
		limiterErr         error
		wantStatus         int
		wantNextCalled     bool
		wantBody           string
		wantErrorMessage   string
		wantLogLevel       string
		wantLogContains    string
		wantLimitHeader    string
		wantRemainHeader   string
		wantResetHeader    string
		wantRetryAfter     string
		wantRetryAfterSeen bool
		nilLogger          bool
	}{
		{
			name:             "allows request and sets standard rate-limit headers",
			remoteAddr:       "1.2.3.4:12345",
			apiKey:           "secret-token-123",
			expectedIP:       "1.2.3.4",
			expectedToken:    "secret-token-123",
			decision:         &entity.RateLimitDecision{Allowed: true, Limit: 100, Remaining: 99, ResetSeconds: 60, Reason: "allowed"},
			wantStatus:       stdhttp.StatusOK,
			wantNextCalled:   true,
			wantBody:         "ok",
			wantLimitHeader:  "100",
			wantRemainHeader: "99",
			wantResetHeader:  "60",
		},
		{
			name:               "blocks request with 429, rate-limit headers, Retry-After, and exact JSON error without leaking API_KEY",
			remoteAddr:         "1.2.3.4:12345",
			apiKey:             "secret-token-429",
			expectedIP:         "1.2.3.4",
			expectedToken:      "secret-token-429",
			decision:           &entity.RateLimitDecision{Allowed: false, Limit: 10, Remaining: 0, ResetSeconds: 30, RetryAfterSeconds: 300, Reason: "rate limit exceeded"},
			wantStatus:         stdhttp.StatusTooManyRequests,
			wantErrorMessage:   expectedExceededError,
			wantLogLevel:       "WARN",
			wantLogContains:    "request rate limited",
			wantLimitHeader:    "10",
			wantRemainHeader:   "0",
			wantResetHeader:    "30",
			wantRetryAfter:     "300",
			wantRetryAfterSeen: true,
		},
		{
			name:             "returns 503 fail-closed when limiter returns error without leaking API_KEY",
			remoteAddr:       "1.2.3.4:12345",
			apiKey:           "secret-token-503-err",
			expectedIP:       "1.2.3.4",
			expectedToken:    "secret-token-503-err",
			limiterErr:       assert.AnError,
			wantStatus:       stdhttp.StatusServiceUnavailable,
			wantErrorMessage: expectedUnavailableError,
			wantLogLevel:     "ERROR",
			wantLogContains:  "rate limit evaluation failed",
		},
		{
			name:             "returns 503 fail-closed when limiter returns nil decision without leaking API_KEY",
			remoteAddr:       "1.2.3.4:12345",
			apiKey:           "secret-token-503-nil",
			expectedIP:       "1.2.3.4",
			expectedToken:    "secret-token-503-nil",
			decision:         nil,
			wantStatus:       stdhttp.StatusServiceUnavailable,
			wantErrorMessage: expectedUnavailableError,
			wantLogLevel:     "ERROR",
			wantLogContains:  "rate limit decision is nil",
		},
		{
			name:            "allows request when fail-open is enabled and limiter returns error",
			remoteAddr:      "1.2.3.4:12345",
			apiKey:          "secret-token-fail-open",
			expectedIP:      "1.2.3.4",
			expectedToken:   "secret-token-fail-open",
			failOpen:        true,
			limiterErr:      assert.AnError,
			wantStatus:      stdhttp.StatusOK,
			wantNextCalled:  true,
			wantBody:        "ok",
			wantLogLevel:    "WARN",
			wantLogContains: "rate limiter unavailable, allowing request (fail-open)",
		},
		{
			name:            "allows request when fail-open is enabled and limiter returns nil decision",
			remoteAddr:      "1.2.3.4:12345",
			expectedIP:      "1.2.3.4",
			failOpen:        true,
			decision:        nil,
			wantStatus:      stdhttp.StatusOK,
			wantNextCalled:  true,
			wantBody:        "ok",
			wantLogLevel:    "WARN",
			wantLogContains: "rate limiter unavailable, allowing request (fail-open)",
		},
		{
			name:             "forwards canonicalized IP from X-Forwarded-For to limiter",
			remoteAddr:       "10.0.0.1:8080",
			xForwardedFor:    "  2001:0DB8::1  , 9.10.11.12",
			expectedIP:       "2001:db8::1",
			decision:         &entity.RateLimitDecision{Allowed: true, Limit: 5, Remaining: 4, ResetSeconds: 1},
			wantStatus:       stdhttp.StatusOK,
			wantNextCalled:   true,
			wantBody:         "ok",
			wantLimitHeader:  "5",
			wantRemainHeader: "4",
			wantResetHeader:  "1",
		},
		{
			name:             "falls back to default logger when logger is nil",
			remoteAddr:       "10.0.0.1:8080",
			expectedIP:       "10.0.0.1",
			decision:         &entity.RateLimitDecision{Allowed: true, Limit: 5, Remaining: 4, ResetSeconds: 1},
			wantStatus:       stdhttp.StatusOK,
			wantNextCalled:   true,
			wantBody:         "ok",
			wantLimitHeader:  "5",
			wantRemainHeader: "4",
			wantResetHeader:  "1",
			nilLogger:        true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var logBuf bytes.Buffer
			var logger *slog.Logger
			if !tc.nilLogger {
				logger = slog.New(slog.NewJSONHandler(&logBuf, nil))
			}

			limiter := usecaseMock.NewMockRateLimiterUseCase(t)
			limiter.EXPECT().
				AllowRequest(
					mock.MatchedBy(func(ctx context.Context) bool {
						return ctx.Value(traceKey) == "req-123"
					}),
					tc.expectedIP,
					tc.expectedToken,
					mock.Anything,
				).
				Return(tc.decision, tc.limiterErr)

			mw := NewRateLimitMiddleware(limiter, tc.failOpen, logger)

			req := httptest.NewRequest(stdhttp.MethodGet, "/protected", nil)
			req = req.WithContext(context.WithValue(req.Context(), traceKey, "req-123"))
			req.RemoteAddr = tc.remoteAddr
			if tc.xForwardedFor != "" {
				req.Header.Set("X-Forwarded-For", tc.xForwardedFor)
			}
			if tc.apiKey != "" {
				req.Header.Set("API_KEY", tc.apiKey)
			}

			rr, body, nextCalled := executeMiddlewareRequest(mw, req)

			require.Equal(t, tc.wantStatus, rr.Code)
			assert.Equal(t, tc.wantNextCalled, nextCalled)

			if tc.wantBody != "" {
				assert.Equal(t, tc.wantBody, body)
			}

			if tc.wantErrorMessage != "" {
				assert.Equal(t, "application/json", rr.Header().Get("Content-Type"))
				var payload map[string]string
				require.NoError(t, json.Unmarshal([]byte(body), &payload))
				assert.Equal(t, tc.wantErrorMessage, payload["error"])
			}

			if tc.wantLogLevel != "" && !tc.nilLogger {
				assert.Contains(t, logBuf.String(), `"level":"`+tc.wantLogLevel+`"`)
			}

			if tc.wantLogContains != "" && !tc.nilLogger {
				assert.Contains(t, logBuf.String(), tc.wantLogContains)
			}

			assert.Equal(t, tc.wantLimitHeader, rr.Header().Get("X-RateLimit-Limit"))
			assert.Equal(t, tc.wantRemainHeader, rr.Header().Get("X-RateLimit-Remaining"))
			assert.Equal(t, tc.wantResetHeader, rr.Header().Get("X-RateLimit-Reset"))

			if tc.wantRetryAfterSeen {
				assert.Equal(t, tc.wantRetryAfter, rr.Header().Get("Retry-After"))
			} else {
				assert.Empty(t, rr.Header().Get("Retry-After"))
			}

			if tc.apiKey != "" && !tc.nilLogger {
				assert.NotContains(t, logBuf.String(), tc.apiKey)
			}
		})
	}
}

func TestRateLimitMiddleware_handleRateLimitExceeded(t *testing.T) {
	tests := []struct {
		name           string
		ip             string
		hasToken       bool
		decision       *entity.RateLimitDecision
		wantRetryAfter string
	}{
		{
			name:     "sets Retry-After header and logs warning when RetryAfterSeconds is positive",
			ip:       "192.0.2.10",
			hasToken: true,
			decision: &entity.RateLimitDecision{
				Allowed:           false,
				Reason:            "rate limit exceeded",
				RetryAfterSeconds: 45,
			},
			wantRetryAfter: "45",
		},
		{
			name:     "omits Retry-After header when RetryAfterSeconds is zero",
			ip:       "192.0.2.11",
			hasToken: false,
			decision: &entity.RateLimitDecision{
				Allowed:           false,
				Reason:            "blocked",
				RetryAfterSeconds: 0,
			},
			wantRetryAfter: "",
		},
		{
			name:     "omits Retry-After header when RetryAfterSeconds is negative",
			ip:       "192.0.2.12",
			hasToken: false,
			decision: &entity.RateLimitDecision{
				Allowed:           false,
				Reason:            "blocked",
				RetryAfterSeconds: -5,
			},
			wantRetryAfter: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var logBuf bytes.Buffer
			mw := &rateLimitMiddleware{
				logger: slog.New(slog.NewJSONHandler(&logBuf, nil)),
			}

			rr := httptest.NewRecorder()
			req := httptest.NewRequest(stdhttp.MethodGet, "/protected", nil)

			mw.handleRateLimitExceeded(rr, req, tc.ip, tc.hasToken, tc.decision)

			require.Equal(t, stdhttp.StatusTooManyRequests, rr.Code)
			assert.Equal(t, "application/json", rr.Header().Get("Content-Type"))
			assert.Equal(t, tc.wantRetryAfter, rr.Header().Get("Retry-After"))

			var payload map[string]string
			require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &payload))
			assert.Equal(t, expectedExceededError, payload["error"])

			var logEntry map[string]any
			require.NoError(t, json.Unmarshal(logBuf.Bytes(), &logEntry))
			assert.Equal(t, "WARN", logEntry["level"])
			assert.Equal(t, "request rate limited", logEntry["msg"])
			assert.Equal(t, tc.ip, logEntry["ip"])
			assert.Equal(t, tc.hasToken, logEntry["has_token"])
			assert.Equal(t, tc.decision.Reason, logEntry["reason"])
			assert.Equal(t, float64(tc.decision.RetryAfterSeconds), logEntry["retry_after_sec"])
		})
	}
}

func TestRateLimitMiddleware_APIKeyHeaderNormalizationAndCaseInsensitivity(t *testing.T) {
	t.Run("reads lowercase api_key header case-insensitively", func(t *testing.T) {
		limiter := usecaseMock.NewMockRateLimiterUseCase(t)
		limiter.EXPECT().
			AllowRequest(mock.Anything, "1.2.3.4", "lower-key", mock.Anything).
			Return(&entity.RateLimitDecision{Allowed: true, Limit: 5, Remaining: 4, ResetSeconds: 10}, nil).
			Once()

		mw := NewRateLimitMiddleware(limiter, false, slog.New(slog.NewTextHandler(io.Discard, nil)))
		req := httptest.NewRequest(stdhttp.MethodGet, "/protected", nil)
		req.RemoteAddr = "1.2.3.4:1234"
		req.Header.Set("api_key", "lower-key")

		rr, _, nextCalled := executeMiddlewareRequest(mw, req)
		assert.Equal(t, stdhttp.StatusOK, rr.Code)
		assert.True(t, nextCalled)
	})

	t.Run("logs has_token=false when API_KEY is whitespace-only or prefix-only", func(t *testing.T) {
		for _, rawKey := range []string{"   ", "  token:  "} {
			var logBuf bytes.Buffer
			limiter := usecaseMock.NewMockRateLimiterUseCase(t)
			limiter.EXPECT().
				AllowRequest(mock.Anything, "1.2.3.4", rawKey, mock.Anything).
				Return(&entity.RateLimitDecision{Allowed: false, Limit: 2, Remaining: 0, ResetSeconds: 5, RetryAfterSeconds: 5, Reason: "rate limit exceeded"}, nil).
				Once()

			mw := NewRateLimitMiddleware(limiter, false, slog.New(slog.NewJSONHandler(&logBuf, nil)))
			req := httptest.NewRequest(stdhttp.MethodGet, "/protected", nil)
			req.RemoteAddr = "1.2.3.4:1234"
			req.Header.Set("API_KEY", rawKey)

			rr, _, _ := executeMiddlewareRequest(mw, req)
			require.Equal(t, stdhttp.StatusTooManyRequests, rr.Code)

			var logEntry map[string]any
			require.NoError(t, json.Unmarshal(logBuf.Bytes(), &logEntry))
			assert.Equal(t, false, logEntry["has_token"], "rawKey=%q", rawKey)
		}
	})
}

func TestExtractClientIP(t *testing.T) {
	tests := []struct {
		name       string
		remoteAddr string
		xffHeaders []string
		xRealIP    string
		trustProxy bool
		want       string
	}{
		{name: "single IPv4 in X-Forwarded-For", remoteAddr: "10.0.0.1:8080", xffHeaders: []string{"5.6.7.8"}, trustProxy: true, want: "5.6.7.8"},
		{name: "first valid IPv4 in comma-separated XFF", remoteAddr: "10.0.0.1:8080", xffHeaders: []string{"  5.6.7.8  , 9.10.11.12"}, trustProxy: true, want: "5.6.7.8"},
		{name: "canonicalizes non-canonical IPv6 in XFF", remoteAddr: "10.0.0.1:8080", xffHeaders: []string{"2001:0DB8::0001, 10.0.0.2"}, trustProxy: true, want: "2001:db8::1"},
		{name: "multiple X-Forwarded-For headers use first header", remoteAddr: "10.0.0.1:8080", xffHeaders: []string{"198.51.100.1", "203.0.113.2"}, trustProxy: true, want: "198.51.100.1"},
		{name: "ignores spoofed X-Forwarded-For when trustProxy is false", remoteAddr: "10.0.0.1:8080", xffHeaders: []string{"5.6.7.8"}, trustProxy: false, want: "10.0.0.1"},
		{name: "ignores multi-hop XFF when trustProxy is false and canonicalizes IPv6 RemoteAddr", remoteAddr: "[2001:0DB8::1]:8080", xffHeaders: []string{"5.6.7.8, 9.10.11.12"}, trustProxy: false, want: "2001:db8::1"},
		{name: "invalid first hop in XFF falls back to RemoteAddr", remoteAddr: "10.0.0.1:8080", xffHeaders: []string{"not-an-ip, 9.10.11.12"}, trustProxy: true, want: "10.0.0.1"},
		{name: "IP with port in XFF falls back to RemoteAddr", remoteAddr: "10.0.0.1:8080", xffHeaders: []string{"5.6.7.8:1234"}, trustProxy: true, want: "10.0.0.1"},
		{name: "leading comma in XFF falls back to RemoteAddr", remoteAddr: "10.0.0.1:8080", xffHeaders: []string{", 5.6.7.8"}, trustProxy: true, want: "10.0.0.1"},
		{name: "whitespace-only XFF falls back to RemoteAddr", remoteAddr: "10.0.0.1:8080", xffHeaders: []string{"   "}, trustProxy: true, want: "10.0.0.1"},
		{name: "ignores X-Real-IP and uses RemoteAddr", remoteAddr: "10.0.0.1:8080", xRealIP: "198.51.100.9", trustProxy: true, want: "10.0.0.1"},
		{name: "extracts IPv6 loopback from RemoteAddr with port", remoteAddr: "[::1]:54321", trustProxy: true, want: "::1"},
		{name: "canonicalizes non-canonical IPv6 in RemoteAddr with port", remoteAddr: "[2001:0DB8::1]:54321", trustProxy: true, want: "2001:db8::1"},
		{name: "bare IPv4 RemoteAddr without port", remoteAddr: "192.0.2.1", trustProxy: true, want: "192.0.2.1"},
		{name: "bare non-canonical IPv6 RemoteAddr without port", remoteAddr: "2001:0DB8::1", trustProxy: true, want: "2001:db8::1"},
		{name: "malformed RemoteAddr returned as-is", remoteAddr: "malformed", trustProxy: true, want: "malformed"},
		{name: "empty RemoteAddr returns empty string", remoteAddr: "", trustProxy: true, want: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(stdhttp.MethodGet, "/protected", nil)
			req.RemoteAddr = tc.remoteAddr
			for _, h := range tc.xffHeaders {
				req.Header.Add("X-Forwarded-For", h)
			}
			if tc.xRealIP != "" {
				req.Header.Set("X-Real-IP", tc.xRealIP)
			}

			assert.Equal(t, tc.want, extractClientIP(req, tc.trustProxy))
		})
	}
}

func TestRateLimitMiddleware_WithTrustProxyFalse_IgnoresSpoofedXFF(t *testing.T) {
	limiter := usecaseMock.NewMockRateLimiterUseCase(t)
	limiter.EXPECT().
		AllowRequest(mock.Anything, "203.0.113.55", "", mock.AnythingOfType("time.Time")).
		Return(&entity.RateLimitDecision{Allowed: true, Limit: 5, Remaining: 4, ResetSeconds: 10}, nil).
		Once()

	mw := NewRateLimitMiddleware(limiter, false, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, WithTrustProxy(false))
	req := httptest.NewRequest(stdhttp.MethodGet, "/protected", nil)
	req.RemoteAddr = "203.0.113.55:43210"
	req.Header.Set("X-Forwarded-For", "198.51.100.99")

	rr, body, nextCalled := executeMiddlewareRequest(mw, req)
	assert.Equal(t, stdhttp.StatusOK, rr.Code)
	assert.Equal(t, "ok", body)
	assert.True(t, nextCalled)
}

func TestRateLimitMiddleware_handleEvaluationFailure(t *testing.T) {
	tests := []struct {
		name           string
		failOpen       bool
		reason         string
		err            error
		wantStatus     int
		wantNextCalled bool
		wantLevel      string
		wantMsg        string
		wantErrorField bool
		wantReasonAttr bool
	}{
		{
			name:           "fail-closed logs ERROR with error field",
			failOpen:       false,
			reason:         "rate limit evaluation failed",
			err:            errors.New("redis down"),
			wantStatus:     stdhttp.StatusServiceUnavailable,
			wantLevel:      "ERROR",
			wantMsg:        "rate limit evaluation failed",
			wantErrorField: true,
		},
		{
			name:           "fail-closed with nil error omits error field",
			failOpen:       false,
			reason:         "rate limit decision is nil",
			err:            nil,
			wantStatus:     stdhttp.StatusServiceUnavailable,
			wantLevel:      "ERROR",
			wantMsg:        "rate limit decision is nil",
			wantErrorField: false,
		},
		{
			name:           "fail-open logs WARN with reason and error and calls next",
			failOpen:       true,
			reason:         "rate limit evaluation failed",
			err:            errors.New("redis down"),
			wantStatus:     stdhttp.StatusOK,
			wantNextCalled: true,
			wantLevel:      "WARN",
			wantMsg:        "rate limiter unavailable, allowing request (fail-open)",
			wantErrorField: true,
			wantReasonAttr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var logBuf bytes.Buffer
			mw := &rateLimitMiddleware{
				failOpen: func() bool { return tc.failOpen },
				logger:   slog.New(slog.NewJSONHandler(&logBuf, nil)),
			}

			rr := httptest.NewRecorder()
			req := httptest.NewRequest(stdhttp.MethodGet, "/protected", nil)
			nextCalled := false
			next := stdhttp.HandlerFunc(func(w stdhttp.ResponseWriter, _ *stdhttp.Request) {
				nextCalled = true
				w.WriteHeader(stdhttp.StatusOK)
			})

			mw.handleEvaluationFailure(rr, req, next, "192.0.2.50", true, tc.reason, tc.err)

			assert.Equal(t, tc.wantStatus, rr.Code)
			assert.Equal(t, tc.wantNextCalled, nextCalled)

			var entry map[string]any
			require.NoError(t, json.Unmarshal(logBuf.Bytes(), &entry))
			assert.Equal(t, tc.wantLevel, entry["level"])
			assert.Equal(t, tc.wantMsg, entry["msg"])
			assert.Equal(t, "192.0.2.50", entry["ip"])
			assert.Equal(t, true, entry["has_token"])

			_, hasErr := entry["error"]
			assert.Equal(t, tc.wantErrorField, hasErr)

			if tc.wantReasonAttr {
				assert.Equal(t, tc.reason, entry["reason"])
			}
		})
	}
}

type failingWriteResponseWriter struct {
	header     stdhttp.Header
	statusCode int
}

func (w *failingWriteResponseWriter) Header() stdhttp.Header {
	if w.header == nil {
		w.header = make(stdhttp.Header)
	}
	return w.header
}

func (w *failingWriteResponseWriter) WriteHeader(code int) {
	w.statusCode = code
}

func (w *failingWriteResponseWriter) Write([]byte) (int, error) {
	return 0, errors.New("broken pipe")
}

func TestWriteJSONErrorHelpers(t *testing.T) {
	errorWriters := []struct {
		name       string
		write      func(stdhttp.ResponseWriter)
		wantStatus int
		wantError  string
	}{
		{
			name:       "writeRateLimitExceeded writes 429 JSON error",
			write:      writeRateLimitExceeded,
			wantStatus: stdhttp.StatusTooManyRequests,
			wantError:  expectedExceededError,
		},
		{
			name:       "writeServiceUnavailable writes 503 JSON error",
			write:      writeServiceUnavailable,
			wantStatus: stdhttp.StatusServiceUnavailable,
			wantError:  expectedUnavailableError,
		},
	}

	for _, tc := range errorWriters {
		t.Run(tc.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			tc.write(rr)

			require.Equal(t, tc.wantStatus, rr.Code)
			assert.Equal(t, "application/json", rr.Header().Get("Content-Type"))
			var payload map[string]string
			require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &payload))
			assert.Equal(t, tc.wantError, payload["error"])
		})
	}

	t.Run("writeJSONError handles write failure without panicking", func(t *testing.T) {
		fw := &failingWriteResponseWriter{}
		require.NotPanics(t, func() {
			writeJSONError(fw, stdhttp.StatusTooManyRequests, "test error")
		})
		assert.Equal(t, stdhttp.StatusTooManyRequests, fw.statusCode)
		assert.Equal(t, "application/json", fw.Header().Get("Content-Type"))
	})
}

func TestRateLimitMiddleware_WithClock(t *testing.T) {
	fixedNow := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("uses injected clock timestamp when calling limiter", func(t *testing.T) {
		limiterMock := usecaseMock.NewMockRateLimiterUseCase(t)
		limiterMock.EXPECT().
			AllowRequest(mock.Anything, "192.0.2.10", "", fixedNow).
			Return(&entity.RateLimitDecision{Allowed: true, Limit: 5, Remaining: 4, ResetSeconds: 60}, nil).
			Once()

		mw := NewRateLimitMiddleware(limiterMock, false, discard, WithClock(func() time.Time { return fixedNow }))
		req := httptest.NewRequest(stdhttp.MethodGet, "/protected", nil)
		req.RemoteAddr = "192.0.2.10:1234"
		rec := httptest.NewRecorder()

		mw.Handle(stdhttp.HandlerFunc(func(w stdhttp.ResponseWriter, _ *stdhttp.Request) {
			w.WriteHeader(stdhttp.StatusOK)
		})).ServeHTTP(rec, req)

		assert.Equal(t, stdhttp.StatusOK, rec.Code)
	})

	t.Run("ignores nil clock option and keeps default system clock", func(t *testing.T) {
		limiterMock := usecaseMock.NewMockRateLimiterUseCase(t)
		limiterMock.EXPECT().
			AllowRequest(mock.Anything, "192.0.2.11", "", mock.MatchedBy(func(ts time.Time) bool {
				return !ts.IsZero()
			})).
			Return(&entity.RateLimitDecision{Allowed: true, Limit: 5, Remaining: 4, ResetSeconds: 60}, nil).
			Once()

		mw := NewRateLimitMiddleware(limiterMock, false, discard, WithClock(nil))
		req := httptest.NewRequest(stdhttp.MethodGet, "/protected", nil)
		req.RemoteAddr = "192.0.2.11:1234"
		rec := httptest.NewRecorder()

		mw.Handle(stdhttp.HandlerFunc(func(w stdhttp.ResponseWriter, _ *stdhttp.Request) {
			w.WriteHeader(stdhttp.StatusOK)
		})).ServeHTTP(rec, req)

		assert.Equal(t, stdhttp.StatusOK, rec.Code)
	})
}
