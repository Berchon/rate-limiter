// Package middleware provides HTTP middlewares for rate limiting and response formatting.
package middleware

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Berchon/rate-limiter/internal/business/entity"
)

const apiKeyHeader = "API_KEY"

// RequestLimiter evaluates whether an incoming request is allowed under the active rate-limiting policy.
type RequestLimiter interface {
	AllowRequest(ctx context.Context, ip, token string, now time.Time) (*entity.RateLimitDecision, error)
}

// RateLimitMiddleware defines the contract for the HTTP rate-limiting middleware.
type RateLimitMiddleware interface {
	Handle(next http.Handler) http.Handler
}

type rateLimitMiddleware struct {
	limiter    RequestLimiter
	failOpen   func() bool
	trustProxy func() bool
	now        func() time.Time
	logger     *slog.Logger
}

// Option customizes optional behavior of a RateLimitMiddleware.
type Option func(*rateLimitMiddleware)

// WithTrustProxy controls whether X-Forwarded-For is trusted when resolving the client IP.
// When false, only RemoteAddr is used, preventing client-side IP spoofing on direct deployments.
func WithTrustProxy(trust bool) Option {
	return func(m *rateLimitMiddleware) {
		m.trustProxy = func() bool { return trust }
	}
}

// WithTrustProxyPolicy provides a dynamic trust-proxy check evaluated on every request.
// A nil function is ignored, keeping the previous trust-proxy policy.
func WithTrustProxyPolicy(trustProxy func() bool) Option {
	return func(m *rateLimitMiddleware) {
		if trustProxy != nil {
			m.trustProxy = trustProxy
		}
	}
}

// WithClock overrides the clock used to timestamp rate-limit evaluations.
// A nil function is ignored, keeping time.Now.
func WithClock(now func() time.Time) Option {
	return func(m *rateLimitMiddleware) {
		if now != nil {
			m.now = now
		}
	}
}

// NewRateLimitMiddleware creates a new RateLimitMiddleware with the given limiter, fixed fail-open policy, and logger.
func NewRateLimitMiddleware(limiter RequestLimiter, failOpen bool, logger *slog.Logger, opts ...Option) RateLimitMiddleware {
	return NewRateLimitMiddlewareWithPolicy(limiter, func() bool { return failOpen }, logger, opts...)
}

// NewRateLimitMiddlewareWithPolicy creates a RateLimitMiddleware that calls failOpen on every evaluation failure,
// so the fail-open policy can change while the application is running. failOpen must be safe for concurrent use.
func NewRateLimitMiddlewareWithPolicy(limiter RequestLimiter, failOpen func() bool, logger *slog.Logger, opts ...Option) RateLimitMiddleware {
	if logger == nil {
		logger = slog.Default()
	}
	if failOpen == nil {
		failOpen = func() bool { return false }
	}

	mw := &rateLimitMiddleware{
		limiter:    limiter,
		failOpen:   failOpen,
		trustProxy: func() bool { return true },
		now:        time.Now,
		logger:     logger,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(mw)
		}
	}
	return mw
}

// Handle enforces rate limiting on incoming HTTP requests and emits standard rate-limit headers.
func (m *rateLimitMiddleware) Handle(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := extractClientIP(r, m.trustProxy())
		token := r.Header.Get(apiKeyHeader)
		hasToken := entity.NormalizeTokenID(token) != ""

		decision, err := m.limiter.AllowRequest(r.Context(), ip, token, m.now())
		if err != nil {
			m.handleEvaluationFailure(w, r, next, ip, hasToken, "rate limit evaluation failed", err)
			return
		}

		if decision == nil {
			m.handleEvaluationFailure(w, r, next, ip, hasToken, "rate limit decision is nil", nil)
			return
		}

		setRateLimitHeaders(w, decision)

		if !decision.Allowed {
			m.handleRateLimitExceeded(w, r, ip, hasToken, decision)
			return
		}

		next.ServeHTTP(w, r)
	})
}

func (m *rateLimitMiddleware) handleRateLimitExceeded(
	w http.ResponseWriter,
	r *http.Request,
	ip string,
	hasToken bool,
	decision *entity.RateLimitDecision,
) {
	if decision.RetryAfterSeconds > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(decision.RetryAfterSeconds))
	}

	m.logger.WarnContext(r.Context(), "request rate limited",
		"ip", ip,
		"has_token", hasToken,
		"reason", decision.Reason,
		"retry_after_sec", decision.RetryAfterSeconds,
	)
	writeRateLimitExceeded(w)
}

func (m *rateLimitMiddleware) handleEvaluationFailure(
	w http.ResponseWriter,
	r *http.Request,
	next http.Handler,
	ip string,
	hasToken bool,
	reason string,
	err error,
) {
	attrs := []any{
		"ip", ip,
		"has_token", hasToken,
	}
	if err != nil {
		attrs = append(attrs, "error", err)
	}

	if m.failOpen() {
		attrs = append(attrs, "reason", reason)
		m.logger.WarnContext(r.Context(), "rate limiter unavailable, allowing request (fail-open)", attrs...)
		next.ServeHTTP(w, r)
		return
	}

	m.logger.ErrorContext(r.Context(), reason, attrs...)
	writeServiceUnavailable(w)
}

func setRateLimitHeaders(w http.ResponseWriter, decision *entity.RateLimitDecision) {
	w.Header().Set("X-RateLimit-Limit", strconv.Itoa(decision.Limit))
	w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(decision.Remaining))
	w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(decision.ResetSeconds, 10))
}

// extractClientIP resolves and canonicalizes the client IP address from X-Forwarded-For (when trustProxy is true)
// or falls back to RemoteAddr.
func extractClientIP(r *http.Request, trustProxy bool) string {
	if trustProxy {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			first, _, _ := strings.Cut(xff, ",")
			clientIP := strings.TrimSpace(first)
			if parsed := net.ParseIP(clientIP); parsed != nil {
				return parsed.String()
			}
		}
	}

	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = strings.TrimSpace(r.RemoteAddr)
	}
	if parsed := net.ParseIP(ip); parsed != nil {
		return parsed.String()
	}
	return ip
}
