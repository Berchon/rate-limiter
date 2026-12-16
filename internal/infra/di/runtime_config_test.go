package di

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Berchon/rate-limiter/internal/infra/config"
	"github.com/alicebob/miniredis/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildDependencies_RuntimeConfig(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("fails when initial rate-limit settings are invalid", func(t *testing.T) {
		cfg := baseConfig(config.StorageTypeMemory)
		cfg.RateByIPMaxRequests = 0

		deps, err := BuildDependencies(cfg, logger)

		require.ErrorContains(t, err, "building runtime config")
		assert.ErrorContains(t, err, "RATE_BY_IP_MAX_REQUESTS")
		assert.Nil(t, deps)
	})

	t.Run("releases the redis client when runtime settings are invalid", func(t *testing.T) {
		mr := miniredis.RunT(t)
		cfg := baseConfig(config.StorageTypeRedis)
		cfg.RedisURL = "redis://" + mr.Addr() + "/0"
		cfg.DefaultTokenTTL = 0

		deps, err := BuildDependencies(cfg, logger)

		require.ErrorContains(t, err, "building runtime config")
		assert.Nil(t, deps)
		require.Eventually(t, func() bool { return mr.CurrentConnectionCount() == 0 }, 2*time.Second, 10*time.Millisecond,
			"the redis client opened for the failed build must be closed")
	})

	t.Run("playground PUT updates the middleware fail-open policy and the reported config", func(t *testing.T) {
		mr := miniredis.RunT(t)
		cfg := baseConfig(config.StorageTypeRedis)
		cfg.RedisURL = "redis://" + mr.Addr() + "/0"

		deps, err := BuildDependencies(cfg, logger)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, deps.Close()) })

		mr.Close()
		protectedStatus := func() int {
			req := httptest.NewRequest(http.MethodGet, "/protected", nil)
			req.RemoteAddr = "192.0.2.10:12345"
			rec := httptest.NewRecorder()
			deps.RateLimitMiddleware.Handle(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
			})).ServeHTTP(rec, req)
			return rec.Code
		}
		require.Equal(t, http.StatusServiceUnavailable, protectedStatus())

		body := `{"rate_limit_algorithm":"sliding_window","fail_open":true,"trust_proxy":false,"rate_by_ip_time_window":9,
			"rate_by_ip_max_requests":4,"rate_by_ip_blocked_duration":7,"enable_token_limiting":false,"default_token_ttl":11}`
		putReq := httptest.NewRequest(http.MethodPut, "/playground/config", strings.NewReader(body))
		putRec := httptest.NewRecorder()
		deps.PlaygroundHandler.Handle(putRec, putReq)
		require.Equal(t, http.StatusOK, putRec.Code, putRec.Body.String())

		var got map[string]any
		require.NoError(t, json.Unmarshal(putRec.Body.Bytes(), &got))
		assert.Equal(t, "sliding_window", got["rate_limit_algorithm"])
		assert.Equal(t, float64(4), got["rate_by_ip_max_requests"])
		assert.Equal(t, http.StatusOK, protectedStatus(), "fail-open now lets traffic through during the outage")
	})
}
