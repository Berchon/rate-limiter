package integration

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/Berchon/rate-limiter/internal/infra/config"
	"github.com/Berchon/rate-limiter/internal/infra/http/handler"
	"github.com/alicebob/miniredis/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPlaygroundEndpoints(t *testing.T) {
	t.Run("serves embedded playground HTML, config, and static assets without rate limiting", func(t *testing.T) {
		env := setupEnv(t, defaultEnvOptions(config.StorageTypeMemory, config.AlgorithmFixedWindow))

		tests := []struct {
			name               string
			path               string
			expectedStatus     int
			expectedTypeSubstr string
			expectedBodySubstr string
		}{
			{
				name:               "root serves playground index",
				path:               "/",
				expectedStatus:     http.StatusOK,
				expectedTypeSubstr: "text/html",
				expectedBodySubstr: "Rate Limiter Playground",
			},
			{
				name:               "playground route serves index",
				path:               "/playground",
				expectedStatus:     http.StatusOK,
				expectedTypeSubstr: "text/html",
				expectedBodySubstr: "Rate Limiter Playground",
			},
			{
				name:               "playground config returns JSON",
				path:               "/playground/config",
				expectedStatus:     http.StatusOK,
				expectedTypeSubstr: "application/json",
				expectedBodySubstr: `"storage_type":"memory"`,
			},
			{
				name:               "theme.css served",
				path:               "/assets/css/theme.css",
				expectedStatus:     http.StatusOK,
				expectedTypeSubstr: "text/css",
				expectedBodySubstr: ".container",
			},
			{
				name:               "layout.css served",
				path:               "/assets/css/layout.css",
				expectedStatus:     http.StatusOK,
				expectedTypeSubstr: "text/css",
			},
			{
				name:               "components.css served",
				path:               "/assets/css/components.css",
				expectedStatus:     http.StatusOK,
				expectedTypeSubstr: "text/css",
			},
			{
				name:               "runtime-config.css served",
				path:               "/assets/css/runtime-config.css",
				expectedStatus:     http.StatusOK,
				expectedTypeSubstr: "text/css",
				expectedBodySubstr: ".stepper",
			},
			{
				name:               "telemetry.css served",
				path:               "/assets/css/telemetry.css",
				expectedStatus:     http.StatusOK,
				expectedTypeSubstr: "text/css",
			},
			{
				name:               "api.js served",
				path:               "/assets/js/api.js",
				expectedStatus:     http.StatusOK,
				expectedTypeSubstr: "javascript",
			},
			{
				name:               "state.js served",
				path:               "/assets/js/state.js",
				expectedStatus:     http.StatusOK,
				expectedTypeSubstr: "javascript",
			},
			{
				name:               "main.js served",
				path:               "/assets/js/main.js",
				expectedStatus:     http.StatusOK,
				expectedTypeSubstr: "javascript",
				expectedBodySubstr: "sendProtectedRequest",
			},
			{
				name:               "logic.js served",
				path:               "/assets/js/logic.js",
				expectedStatus:     http.StatusOK,
				expectedTypeSubstr: "javascript",
				expectedBodySubstr: "buildCurlCommand",
			},
			{
				name:               "thermometer.js served",
				path:               "/assets/js/thermometer.js",
				expectedStatus:     http.StatusOK,
				expectedTypeSubstr: "javascript",
				expectedBodySubstr: "createThermometerController",
			},
			{
				name:               "dom.js served",
				path:               "/assets/js/dom.js",
				expectedStatus:     http.StatusOK,
				expectedTypeSubstr: "javascript",
				expectedBodySubstr: "buildStreamRow",
			},
			{
				name:               "runtime-config.js served",
				path:               "/assets/js/runtime-config.js",
				expectedStatus:     http.StatusOK,
				expectedTypeSubstr: "javascript",
				expectedBodySubstr: "createRuntimeConfigController",
			},
			{
				name:               "tooltips.js served",
				path:               "/assets/js/tooltips.js",
				expectedStatus:     http.StatusOK,
				expectedTypeSubstr: "javascript",
				expectedBodySubstr: "initTooltips",
			},
			{
				name:           "missing asset returns 404",
				path:           "/assets/nonexistent.js",
				expectedStatus: http.StatusNotFound,
			},
			{
				name:           "path traversal attempt returns 404",
				path:           "/assets/../embed.go",
				expectedStatus: http.StatusNotFound,
			},
			{
				name:           "URL-encoded path traversal returns 404",
				path:           "/assets/%2e%2e/embed.go",
				expectedStatus: http.StatusNotFound,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				rec := env.do(t, http.MethodGet, tc.path, "198.51.100.99", "", nil)

				assert.Equal(t, tc.expectedStatus, rec.Code)
				assert.Empty(t, rec.Header().Get("X-RateLimit-Limit"))
				if tc.expectedStatus == http.StatusOK {
					assert.Equal(t, "no-store, no-cache, must-revalidate", rec.Header().Get("Cache-Control"))
					assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
					if tc.path != "/playground/config" {
						assert.Equal(t, "DENY", rec.Header().Get("X-Frame-Options"))
						assert.Equal(t, "no-referrer", rec.Header().Get("Referrer-Policy"))
						assert.NotEmpty(t, rec.Header().Get("Content-Security-Policy"))
					}
				}
				if tc.expectedTypeSubstr != "" {
					assert.Contains(t, rec.Header().Get("Content-Type"), tc.expectedTypeSubstr)
				}
				if tc.expectedBodySubstr != "" {
					assert.Contains(t, rec.Body.String(), tc.expectedBodySubstr)
				}
			})
		}
	})

	t.Run("rejects disallowed HTTP methods on playground routes", func(t *testing.T) {
		env := setupEnv(t, defaultEnvOptions(config.StorageTypeMemory, config.AlgorithmFixedWindow))

		for _, tc := range []struct {
			method string
			path   string
		}{
			{method: http.MethodPost, path: "/"},
			{method: http.MethodDelete, path: "/playground"},
			{method: http.MethodPost, path: "/playground/config"},
			{method: http.MethodPut, path: "/assets/css/theme.css"},
		} {
			rec := env.do(t, tc.method, tc.path, "198.51.100.98", "", nil)
			assert.Equal(t, http.StatusMethodNotAllowed, rec.Code, "%s %s", tc.method, tc.path)
		}
	})

	t.Run("reflects runtime flags and algorithms in /playground/config", func(t *testing.T) {
		cases := []struct {
			name                string
			storage             string
			algorithm           string
			failOpen            bool
			enableTokenLimiting bool
		}{
			{
				name:                "memory fixed_window fail-closed tokens enabled",
				storage:             config.StorageTypeMemory,
				algorithm:           config.AlgorithmFixedWindow,
				failOpen:            false,
				enableTokenLimiting: true,
			},
			{
				name:                "redis sliding_window fail-open tokens disabled",
				storage:             config.StorageTypeRedis,
				algorithm:           config.AlgorithmSlidingWindow,
				failOpen:            true,
				enableTokenLimiting: false,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				opts := defaultEnvOptions(tc.storage, tc.algorithm)
				opts.failOpen = tc.failOpen
				opts.enableTokenLimiting = tc.enableTokenLimiting
				opts.ipMaxRequests = 7
				opts.ipTimeWindowSec = 12
				opts.ipBlockedDuration = 25
				env := setupEnv(t, opts)

				rec := env.do(t, http.MethodGet, "/playground/config", "198.51.100.97", "", nil)
				require.Equal(t, http.StatusOK, rec.Code)

				var payload map[string]any
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
				assert.Equal(t, tc.storage, payload["storage_type"])
				assert.Equal(t, tc.algorithm, payload["rate_limit_algorithm"])
				assert.Equal(t, tc.failOpen, payload["fail_open"])
				assert.Equal(t, tc.enableTokenLimiting, payload["enable_token_limiting"])
				assert.Equal(t, float64(7), payload["rate_by_ip_max_requests"])
				assert.Equal(t, float64(12), payload["rate_by_ip_time_window"])
				assert.Equal(t, float64(25), payload["rate_by_ip_blocked_duration"])
				assert.Equal(t, float64(defaultTokenTTL), payload["default_token_ttl"])
			})
		}
	})

	t.Run("never leaks Redis credentials in /playground/config", func(t *testing.T) {
		mr := miniredis.RunT(t)
		mr.RequireUserAuth("admin", "s3cr3t-redis-pass")

		opts := defaultEnvOptions(config.StorageTypeRedis, config.AlgorithmSlidingWindow)
		cfg := loadConfigWithOptions(t, "redis://admin:s3cr3t-redis-pass@"+mr.Addr()+"/0", opts)
		env := buildEnv(t, cfg, mr, mr.FastForward)

		rec := env.do(t, http.MethodGet, "/playground/config", "198.51.100.100", "", nil)
		require.Equal(t, http.StatusOK, rec.Code)

		raw := rec.Body.String()
		assert.NotContains(t, raw, "s3cr3t-redis-pass")
		assert.NotContains(t, raw, mr.Addr())
		assert.NotContains(t, raw, "redis_url")

		var payload map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
		assert.Equal(t, "redis", payload["storage_type"])
		assert.Equal(t, "sliding_window", payload["rate_limit_algorithm"])
		_, hasRedisURL := payload["redis_url"]
		assert.False(t, hasRedisURL)
	})

	t.Run("isolates playground routes from /protected quota before and during IP block", func(t *testing.T) {
		opts := defaultEnvOptions(config.StorageTypeMemory, config.AlgorithmFixedWindow)
		opts.ipMaxRequests = 2
		env := setupEnv(t, opts)
		clientIP := "198.51.100.101"
		playgroundPaths := []string{
			"/",
			"/playground",
			"/playground/config",
			"/assets/css/theme.css",
			"/assets/css/layout.css",
			"/assets/css/components.css",
			"/assets/css/telemetry.css",
			"/assets/js/logic.js",
			"/assets/js/main.js",
		}

		for _, p := range playgroundPaths {
			rec := env.do(t, http.MethodGet, p, clientIP, "", nil)
			require.Equal(t, http.StatusOK, rec.Code)
		}

		firstProtected := env.do(t, http.MethodGet, "/protected", clientIP, "", nil)
		require.Equal(t, http.StatusOK, firstProtected.Code)
		assert.Equal(t, strconv.Itoa(opts.ipMaxRequests-1), firstProtected.Header().Get("X-RateLimit-Remaining"))

		secondProtected := env.do(t, http.MethodGet, "/protected", clientIP, "", nil)
		require.Equal(t, http.StatusOK, secondProtected.Code)

		blockedProtected := env.do(t, http.MethodGet, "/protected", clientIP, "", nil)
		require.Equal(t, http.StatusTooManyRequests, blockedProtected.Code)

		for _, p := range playgroundPaths {
			rec := env.do(t, http.MethodGet, p, clientIP, "", nil)
			assert.Equal(t, http.StatusOK, rec.Code, "playground path %s should remain accessible while IP is blocked", p)
		}
	})

	t.Run("supports full playground workflow: create token, override blocked IP, block token, and recover after block expires", func(t *testing.T) {
		opts := defaultEnvOptions(config.StorageTypeRedis, config.AlgorithmFixedWindow)
		opts.ipMaxRequests = 1
		opts.ipBlockedDuration = 30
		env := setupEnv(t, opts)
		clientIP := "198.51.100.102"

		require.Equal(t, http.StatusOK, env.do(t, http.MethodGet, "/protected", clientIP, "", nil).Code)
		require.Equal(t, http.StatusTooManyRequests, env.do(t, http.MethodGet, "/protected", clientIP, "", nil).Code)

		createRec := env.do(t, http.MethodPost, "/api-key", clientIP, "", handler.CreateAPIKeyRequest{
			TimeWindow:      5,
			MaxRequests:     2,
			BlockedDuration: 4,
			TokenTTL:        60,
		})
		require.Equal(t, http.StatusCreated, createRec.Code)

		var tokenResp handler.CreateAPIKeyResponse
		require.NoError(t, json.Unmarshal(createRec.Body.Bytes(), &tokenResp))
		require.NotEmpty(t, tokenResp.Token)

		req1 := env.do(t, http.MethodGet, "/protected", clientIP, tokenResp.Token, nil)
		require.Equal(t, http.StatusOK, req1.Code)
		assert.Equal(t, "2", req1.Header().Get("X-RateLimit-Limit"))
		assert.Equal(t, "1", req1.Header().Get("X-RateLimit-Remaining"))

		req2 := env.do(t, http.MethodGet, "/protected", clientIP, tokenResp.Token, nil)
		require.Equal(t, http.StatusOK, req2.Code)
		assert.Equal(t, "0", req2.Header().Get("X-RateLimit-Remaining"))

		req3 := env.do(t, http.MethodGet, "/protected", clientIP, tokenResp.Token, nil)
		require.Equal(t, http.StatusTooManyRequests, req3.Code)
		assert.NotEmpty(t, req3.Header().Get("Retry-After"))

		env.advance(expiryMargin(4))

		recovered := env.do(t, http.MethodGet, "/protected", clientIP, tokenResp.Token, nil)
		assert.Equal(t, http.StatusOK, recovered.Code)
		assert.Equal(t, "2", recovered.Header().Get("X-RateLimit-Limit"))

		stillBlockedIP := env.do(t, http.MethodGet, "/protected", clientIP, "", nil)
		assert.Equal(t, http.StatusTooManyRequests, stillBlockedIP.Code)
	})
}
