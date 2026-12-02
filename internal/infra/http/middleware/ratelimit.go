// Package middleware provides HTTP middlewares for rate limiting and response formatting.
package middleware

import (
	"context"
	"log/slog"
	"net"
	stdhttp "net/http"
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
	Handle(next stdhttp.Handler) stdhttp.Handler
}

type rateLimitMiddleware struct {
	limiter  RequestLimiter
	failOpen func() bool
	logger   *slog.Logger
}

// NewRateLimitMiddleware creates a new RateLimitMiddleware with the given limiter, fixed fail-open policy, and logger.
func NewRateLimitMiddleware(limiter RequestLimiter, failOpen bool, logger *slog.Logger) RateLimitMiddleware {
	return NewRateLimitMiddlewareWithPolicy(limiter, func() bool { return failOpen }, logger)
}

// NewRateLimitMiddlewareWithPolicy creates a RateLimitMiddleware that calls failOpen on every evaluation failure,
// so the fail-open policy can change while the application is running. failOpen must be safe for concurrent use.
func NewRateLimitMiddlewareWithPolicy(limiter RequestLimiter, failOpen func() bool, logger *slog.Logger) RateLimitMiddleware {
	if logger == nil {
		logger = slog.Default()
	}
	if failOpen == nil {
		failOpen = func() bool { return false }
	}

	return &rateLimitMiddleware{
		limiter:  limiter,
		failOpen: failOpen,
		logger:   logger,
	}
}

// Handle enforces rate limiting on incoming HTTP requests and emits standard rate-limit headers.
func (m *rateLimitMiddleware) Handle(next stdhttp.Handler) stdhttp.Handler {
	return stdhttp.HandlerFunc(func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		ip := extractClientIP(r)
		token := r.Header.Get(apiKeyHeader)
		hasToken := entity.NormalizeTokenID(token) != ""

		decision, err := m.limiter.AllowRequest(r.Context(), ip, token, time.Now())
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
	w stdhttp.ResponseWriter,
	r *stdhttp.Request,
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
	WriteRateLimitExceeded(w)
}

func (m *rateLimitMiddleware) handleEvaluationFailure(
	w stdhttp.ResponseWriter,
	r *stdhttp.Request,
	next stdhttp.Handler,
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
	WriteServiceUnavailable(w)
}

func setRateLimitHeaders(w stdhttp.ResponseWriter, decision *entity.RateLimitDecision) {
	w.Header().Set("X-RateLimit-Limit", strconv.Itoa(decision.Limit))
	w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(decision.Remaining))
	w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(decision.ResetSeconds, 10))
}

// extractClientIP resolves and canonicalizes the client IP address from X-Forwarded-For or falls back to RemoteAddr.
func extractClientIP(r *stdhttp.Request) string {
	xff := r.Header.Get("X-Forwarded-For")
	if xff != "" {
		parts := strings.Split(xff, ",")
		clientIP := strings.TrimSpace(parts[0])
		if parsed := net.ParseIP(clientIP); parsed != nil {
			return parsed.String()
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
