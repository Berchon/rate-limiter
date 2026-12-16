package integration

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Berchon/rate-limiter/internal/business/usecase"
	"github.com/Berchon/rate-limiter/internal/infra/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const runtimeConfigPath = "/playground/config"

// runtimeBody returns a complete, valid PUT /playground/config payload with optional overrides.
func runtimeBody(overrides map[string]any) map[string]any {
	body := map[string]any{
		"rate_limit_algorithm":        config.AlgorithmFixedWindow,
		"fail_open":                   false,
		"trust_proxy":                 true,
		"rate_by_ip_time_window":      ipTimeWindowSec,
		"rate_by_ip_max_requests":     ipMaxRequests,
		"rate_by_ip_blocked_duration": ipBlockedDuration,
		"enable_token_limiting":       true,
		"default_token_ttl":           defaultTokenTTL,
	}
	for k, v := range overrides {
		body[k] = v
	}
	return body
}

func (e *testEnv) putRuntimeConfig(t *testing.T, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	return e.do(t, http.MethodPut, runtimeConfigPath, "198.51.100.200", "", body)
}

func (e *testEnv) runtimeConfig(t *testing.T) map[string]any {
	t.Helper()

	rec := e.do(t, http.MethodGet, runtimeConfigPath, "198.51.100.200", "", nil)
	require.Equal(t, http.StatusOK, rec.Code)

	var payload map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
	return payload
}

func TestRuntimeConfigUpdates(t *testing.T) {
	for _, mc := range strategyMatrix() {
		t.Run(mc.name, func(t *testing.T) {
			t.Run("new IP limits apply to the very next request", func(t *testing.T) {
				env := setupEnv(t, defaultEnvOptions(mc.storageType, mc.algorithm))

				before := env.get(t, "192.0.2.10", "")
				require.Equal(t, http.StatusOK, before.Code)
				assert.Equal(t, strconv.Itoa(ipMaxRequests), before.Header().Get("X-RateLimit-Limit"))

				rec := env.putRuntimeConfig(t, runtimeBody(map[string]any{
					"rate_limit_algorithm":        mc.algorithm,
					"rate_by_ip_time_window":      12,
					"rate_by_ip_max_requests":     2,
					"rate_by_ip_blocked_duration": 17,
				}))
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

				exhaust(t, env, "192.0.2.11", "", 2)
				blocked := env.get(t, "192.0.2.11", "")
				assertRateLimited(t, blocked)
				assert.Equal(t, "17", blocked.Header().Get("Retry-After"), "updated blocked duration must reflect in Retry-After")

				after := env.get(t, "192.0.2.12", "")
				require.Equal(t, http.StatusOK, after.Code)
				assert.Equal(t, "2", after.Header().Get("X-RateLimit-Limit"))
				resetVal, err := strconv.Atoi(after.Header().Get("X-RateLimit-Reset"))
				require.NoError(t, err)
				assert.GreaterOrEqual(t, resetVal, 10, "updated time window must reflect in X-RateLimit-Reset")
				assert.LessOrEqual(t, resetVal, 12)
			})

			t.Run("PUT response and GET reflect the applied snapshot", func(t *testing.T) {
				env := setupEnv(t, defaultEnvOptions(mc.storageType, mc.algorithm))

				rec := env.putRuntimeConfig(t, runtimeBody(map[string]any{
					"rate_limit_algorithm":        config.AlgorithmSlidingWindow,
					"fail_open":                   true,
					"trust_proxy":                 false,
					"rate_by_ip_time_window":      30,
					"rate_by_ip_max_requests":     9,
					"rate_by_ip_blocked_duration": 11,
					"enable_token_limiting":       false,
					"default_token_ttl":           77,
				}))
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

				var putPayload map[string]any
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &putPayload))
				got := env.runtimeConfig(t)
				assert.Equal(t, putPayload, got)
				assert.Equal(t, mc.storageType, got["storage_type"], "storage backend is read-only")
				assert.Equal(t, config.AlgorithmSlidingWindow, got["rate_limit_algorithm"])
				assert.Equal(t, true, got["fail_open"])
				assert.Equal(t, false, got["trust_proxy"])
				assert.Equal(t, float64(30), got["rate_by_ip_time_window"])
				assert.Equal(t, float64(9), got["rate_by_ip_max_requests"])
				assert.Equal(t, float64(11), got["rate_by_ip_blocked_duration"])
				assert.Equal(t, false, got["enable_token_limiting"])
				assert.Equal(t, float64(77), got["default_token_ttl"])
			})

			t.Run("disabling token limiting makes API_KEY ignored immediately", func(t *testing.T) {
				env := setupEnv(t, defaultEnvOptions(mc.storageType, mc.algorithm))
				token := env.createToken(t, 10, 50, 5, 60)

				withToken := env.get(t, "192.0.2.20", token)
				require.Equal(t, http.StatusOK, withToken.Code)
				assert.Equal(t, "50", withToken.Header().Get("X-RateLimit-Limit"))

				rec := env.putRuntimeConfig(t, runtimeBody(map[string]any{
					"rate_limit_algorithm":  mc.algorithm,
					"enable_token_limiting": false,
				}))
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

				ignored := env.get(t, "192.0.2.21", token)
				require.Equal(t, http.StatusOK, ignored.Code)
				assert.Equal(t, strconv.Itoa(ipMaxRequests), ignored.Header().Get("X-RateLimit-Limit"))
			})

			t.Run("default token TTL applies to tokens created afterwards", func(t *testing.T) {
				env := setupEnv(t, defaultEnvOptions(mc.storageType, mc.algorithm))

				rec := env.putRuntimeConfig(t, runtimeBody(map[string]any{
					"rate_limit_algorithm": mc.algorithm,
					"default_token_ttl":    1,
				}))
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

				token := env.createToken(t, 10, 50, 5, 0)
				require.Equal(t, http.StatusOK, env.get(t, "192.0.2.30", token).Code)

				env.advance(expiryMargin(1))

				expired := env.get(t, "192.0.2.31", token)
				require.Equal(t, http.StatusOK, expired.Code)
				assert.Equal(t, strconv.Itoa(ipMaxRequests), expired.Header().Get("X-RateLimit-Limit"), "expired token falls back to IP policy")
			})

			t.Run("invalid payloads are rejected and leave enforcement untouched", func(t *testing.T) {
				env := setupEnv(t, defaultEnvOptions(mc.storageType, mc.algorithm))
				original := env.runtimeConfig(t)

				invalid := []map[string]any{
					runtimeBody(map[string]any{"rate_by_ip_max_requests": 0}),
					runtimeBody(map[string]any{"rate_by_ip_time_window": -5}),
					runtimeBody(map[string]any{"rate_by_ip_blocked_duration": 0}),
					runtimeBody(map[string]any{"default_token_ttl": 0}),
					runtimeBody(map[string]any{"rate_limit_algorithm": "token_bucket"}),
					runtimeBody(map[string]any{"storage_type": config.StorageTypeMemory}),
				}
				for _, body := range invalid {
					rec := env.putRuntimeConfig(t, body)
					assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
				}

				assert.Equal(t, original, env.runtimeConfig(t))
				exhaust(t, env, "192.0.2.40", "", ipMaxRequests)
				assertRateLimited(t, env.get(t, "192.0.2.40", ""))
			})

			t.Run("is race-free while traffic and updates run concurrently", func(t *testing.T) {
				env := setupEnv(t, defaultEnvOptions(mc.storageType, mc.algorithm))
				algorithms := allAlgorithms()

				const iterations = 20
				putCodes := make(chan int, iterations)
				getCodes := make(chan int, iterations)

				var wg sync.WaitGroup
				for i := range iterations {
					payload, err := json.Marshal(runtimeBody(map[string]any{
						"rate_limit_algorithm":    algorithms[i%len(algorithms)],
						"rate_by_ip_max_requests": 5 + i,
					}))
					require.NoError(t, err)

					wg.Add(2)
					go func() {
						defer wg.Done()
						req := httptest.NewRequest(http.MethodPut, runtimeConfigPath, bytes.NewReader(payload))
						req.RemoteAddr = "198.51.100.200:12345"
						req.Header.Set("Content-Type", "application/json")
						rec := httptest.NewRecorder()
						env.router.ServeHTTP(rec, req)
						putCodes <- rec.Code
					}()
					go func() {
						defer wg.Done()
						req := httptest.NewRequest(http.MethodGet, "/protected", nil)
						req.RemoteAddr = "192.0.2.50:12345"
						rec := httptest.NewRecorder()
						env.router.ServeHTTP(rec, req)
						getCodes <- rec.Code
					}()
				}
				wg.Wait()
				close(putCodes)
				close(getCodes)

				for code := range putCodes {
					assert.Equal(t, http.StatusOK, code)
				}
				for code := range getCodes {
					assert.Contains(t, []int{http.StatusOK, http.StatusTooManyRequests}, code)
				}
			})
		})
	}
}

func TestRuntimeAlgorithmSwitchChangesWindowSemantics(t *testing.T) {
	for _, storageType := range allStorages() {
		t.Run(storageType, func(t *testing.T) {
			opts := defaultEnvOptions(storageType, config.AlgorithmFixedWindow)
			env := setupEnv(t, opts)

			rec := env.putRuntimeConfig(t, runtimeBody(map[string]any{
				"rate_limit_algorithm":        config.AlgorithmSlidingWindow,
				"rate_by_ip_time_window":      2,
				"rate_by_ip_max_requests":     2,
				"rate_by_ip_blocked_duration": 1,
			}))
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

			// Same sequence as TestAlgorithmDifferentialBehavior: a rolling window frees one slot at a time.
			ip := "192.0.2.60"
			rr := env.get(t, ip, "")
			require.Equal(t, http.StatusOK, rr.Code)
			assert.Equal(t, "1", rr.Header().Get("X-RateLimit-Remaining"))

			env.advance(1100 * time.Millisecond)
			rr = env.get(t, ip, "")
			require.Equal(t, http.StatusOK, rr.Code)
			assert.Equal(t, "0", rr.Header().Get("X-RateLimit-Remaining"))

			env.advance(1100 * time.Millisecond)
			rr = env.get(t, ip, "")
			require.Equal(t, http.StatusOK, rr.Code, "oldest entry slid out of the rolling window")
			assert.Equal(t, "0", rr.Header().Get("X-RateLimit-Remaining"))

			assertRateLimited(t, env.get(t, ip, ""))
		})
	}
}

func TestRuntimeFailOpenToggleDuringRedisOutage(t *testing.T) {
	env := setupEnv(t, defaultEnvOptions(config.StorageTypeRedis, config.AlgorithmFixedWindow))
	env.mr.Close()

	assertServiceUnavailable(t, env.get(t, "192.0.2.70", ""))

	rec := env.putRuntimeConfig(t, runtimeBody(map[string]any{"fail_open": true}))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, http.StatusOK, env.get(t, "192.0.2.70", "").Code, "fail-open lets traffic through during the outage")

	rec = env.putRuntimeConfig(t, runtimeBody(map[string]any{"fail_open": false}))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assertServiceUnavailable(t, env.get(t, "192.0.2.70", ""))
}

func TestRuntimeTrustProxyToggle(t *testing.T) {
	opts := defaultEnvOptions(config.StorageTypeMemory, config.AlgorithmFixedWindow)
	opts.ipMaxRequests = 1
	env := setupEnv(t, opts)

	// With TRUST_PROXY=true (default), distinct X-Forwarded-For IPs get independent buckets.
	require.Equal(t, http.StatusOK, getProtectedFrom(t, env, "10.0.0.50:1234", "198.51.100.1").Code)
	assertRateLimited(t, getProtectedFrom(t, env, "10.0.0.50:1234", "198.51.100.1"))
	require.Equal(t, http.StatusOK, getProtectedFrom(t, env, "10.0.0.50:1234", "198.51.100.2").Code)

	// Disabling trust_proxy at runtime immediately restricts bucketing to RemoteAddr.
	rec := env.putRuntimeConfig(t, runtimeBody(map[string]any{
		"trust_proxy":             false,
		"rate_by_ip_max_requests": 1,
	}))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	require.Equal(t, http.StatusOK, getProtectedFrom(t, env, "10.0.0.51:1234", "198.51.100.10").Code)
	assertRateLimited(t, getProtectedFrom(t, env, "10.0.0.51:1234", "198.51.100.11"))
}

func TestRuntimeConfigHTTPValidationContracts(t *testing.T) {
	env := setupEnv(t, defaultEnvOptions(config.StorageTypeMemory, config.AlgorithmFixedWindow))
	original := env.runtimeConfig(t)

	doRawPut := func(rawBody string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, runtimeConfigPath, strings.NewReader(rawBody))
		req.RemoteAddr = "198.51.100.201:12345"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		env.router.ServeHTTP(rec, req)
		return rec
	}

	t.Run("rejects empty object with all missing required fields", func(t *testing.T) {
		rec := doRawPut(`{}`)
		require.Equal(t, http.StatusBadRequest, rec.Code)
		assert.Contains(t, rec.Body.String(), "missing required fields:")
	})

	t.Run("rejects malformed JSON and trailing data", func(t *testing.T) {
		assert.Equal(t, http.StatusBadRequest, doRawPut(`{"fail_open":`).Code)
		assert.Equal(t, http.StatusBadRequest, doRawPut(`{"rate_limit_algorithm":"fixed_window","fail_open":false,"rate_by_ip_time_window":5,"rate_by_ip_max_requests":2,"rate_by_ip_blocked_duration":10,"enable_token_limiting":true,"default_token_ttl":40}{}`).Code)
	})

	t.Run("rejects oversized request body with 413 Request Entity Too Large", func(t *testing.T) {
		oversized := `{"rate_limit_algorithm":"` + strings.Repeat("x", 20*1024) + `"}`
		rec := doRawPut(oversized)
		require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
		assert.Contains(t, rec.Body.String(), "request body too large")
	})

	t.Run("rejects values above maximum runtime bounds", func(t *testing.T) {
		rec := env.putRuntimeConfig(t, runtimeBody(map[string]any{"rate_by_ip_time_window": usecase.MaxRuntimeSeconds + 1}))
		assert.Equal(t, http.StatusBadRequest, rec.Code)

		rec = env.putRuntimeConfig(t, runtimeBody(map[string]any{"rate_by_ip_max_requests": usecase.MaxRuntimeRequests + 1}))
		assert.Equal(t, http.StatusBadRequest, rec.Code)
	})

	assert.Equal(t, original, env.runtimeConfig(t), "rejected requests must not mutate runtime configuration")
}
