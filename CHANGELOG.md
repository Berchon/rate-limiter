# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [1.1.0] - 2026-12-16

### Added
- Dynamic environment (`APP_ENV`, default `local`) and release version (`APP_VERSION` / build-time `-ldflags -X ...BuildVersion`) metadata exposed in `GET /playground/config` and rendered as a subtle badge in the Playground top bar (`T19`).
- Concurrency-safe runtime rate-limit configuration (`usecase.RuntimeConfig`, `usecase.ConfigSource`, `service.AlgorithmSwitcher`, `middleware.NewRateLimitMiddlewareWithPolicy`, and `SetAlgorithm` on both `redis.Store` and `storage.InMemoryStore`) allowing all 7 dynamic parameters (`RATE_BY_IP_TIME_WINDOW`, `RATE_BY_IP_MAX_REQUESTS`, `RATE_BY_IP_BLOCKED_DURATION`, `ENABLE_TOKEN_LIMITING`, `DEFAULT_TOKEN_TTL`, `FAIL_OPEN`, and `RATE_LIMIT_ALGORITHM`) to be updated at runtime without restarting while keeping `STORAGE_TYPE` read-only (`OPT-12`).
- `PUT /playground/config` endpoint on `PlaygroundHandler` with strict JSON validation, full-snapshot updates, and `GET /playground/config` live snapshot reporting (`OPT-12`).
- Guided 4-step Runtime Configuration editor in the embedded Playground UI (`runtime-config.js`, `runtime-config.css`) with live diff review, step validation, and reset support, plus accessible `?` help tooltips (`tooltips.js`) across all configuration parameters and UI controls (`OPT-12`).
- Unit, integration, and Node.js (`runtime_config_test.mjs`, `tooltips_test.mjs`, `api_test.mjs`) test coverage for runtime configuration updates, concurrent switching, validation edge cases, and playground tooltips (`OPT-12`).
- Configurable `TRUST_PROXY` environment variable (`true` by default for reverse-proxy compatibility; `false` restricts client IP resolution to `RemoteAddr` to prevent `X-Forwarded-For` spoofing) wired through `config`, `di`, `middleware.WithTrustProxy`, `.env.example`, and `docker-compose.yml` (`AUD-03`).
- HTTP security hardening headers (`X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, and `Content-Security-Policy`) on embedded Playground assets and `X-Content-Type-Options: nosniff` on JSON handler responses (`AUD-03`).
- Runtime `TRUST_PROXY` toggling (`RuntimeSettings.TrustProxy`, `middleware.WithTrustProxyPolicy`, `GET/PUT /playground/config`) and an optional `Simulate Client IP (X-Forwarded-For)` input in the Playground Traffic Simulator with live cURL preview and per-IP thermometer tracking (`T16`).
- Refined Playground UX (`T16`): replaced the sequential 4-step wizard lock with free-navigation tabs and an always-available `Apply (N changes)` button, made the Runtime Configuration panel collapsible with clickable top-strip chips, and promoted the Traffic Simulator above the fold.

### Changed
- Audited and synchronized bilingual documentation (`README.md` and `README.pt-BR.md`) for `v1.1.0` (`T17`): added missing `HTTP_*_TIMEOUT` environment variables, documented runtime configuration (`PUT /playground/config`) and `T16` Playground UX refinements, updated Dev Container (`Node.js 22`) and `make test-js` module coverage (`runtime_config`, `tooltips`), and added a Troubleshooting section.
- Decoupled `internal/infra/http/routes` and `internal/infra/http/server.go` from `internal/infra/di` by introducing `routes.Handlers` (projected via `Dependencies.HTTPHandlers()`) and injecting `*slog.Logger` into `handleProtected` (`AUD-01`).
- Applied consumer-side interface segregation in HTTP boundaries (`middleware.RequestLimiter` and `handler.TokenCreator`) and relocated HTTP API-key payload DTOs (`CreateAPIKeyRequest`, `CreateAPIKeyResponse`) from `internal/business/dto` to `internal/infra/http/handler` (`AUD-01`).
- Centralized domain validation invariants and algorithm parsing (`entity.LimiterKey.Validate`, `entity.ValidateRateLimitPolicy`, `entity.ValidateTokenPolicy`, `entity.TokenConfig.Validate`, `service.ParseAlgorithm`), removed artificial `TokenConfig` construction for IP policies in `usecase`, and aligned upfront `ctx.Err()` parity between `RedisStore` and `InMemoryStore` (`AUD-01`).
- Improved readability, naming consistency, and DRY across Go, Lua, and Playground JS (`AUD-02`): deduplicated `Config` structured log attributes via `logAttrs()`, unified HTTP JSON error/decode error responses in `handler`, changed `entity.LimiterKey.String()` to a value receiver and centralized canonical key prefixes (`entity.KeyPrefixIP`, `entity.KeyPrefixToken`, `entity.TokenKey`), tightened package-internal visibility in `handler`/`middleware` and removed redundant `stdhttp` alias, deduplicated reset-seconds clamping in `storage`, aligned `msToSeconds` naming in Redis Lua scripts, and consolidated optional numeric parsing, JSON request helpers, token sanitization, and `X-RateLimit-*` header extraction across Playground JS modules.
- Reduced hot-path heap allocations in `AllowRequest` and standardized context-aware `slog` logging (`AUD-03`): guarded `DebugContext` calls with `logger.Enabled(ctx, slog.LevelDebug)`, switched `CreateToken` to `InfoContext`, replaced `fmt.Sprintf` with direct concatenation in `entity.LimiterKey.String()`, and replaced `strings.Split` with zero-allocation `strings.Cut` in `extractClientIP`.
- Improved test determinism, isolation, and maintainability across unit and integration suites (`AUD-04`): exported `WithClock` functional options on `storage`, `middleware`, and `di` to eliminate all `time.Sleep` calls from `tests/integration/`, fixed testing contract bugs (`t.FailNow`/`b.Fatalf` in worker goroutines and outer `t` capture in subtests), isolated host environment variables in `config` tests, removed shutdown scheduling races and potential goroutine leaks in `app`/`http`/integration lifecycle tests, and tightened `require` preconditions and shared test helpers without lowering coverage.
- Hardened tooling, CI/CD, Docker, and DevEx (`AUD-05`): added `timeout-minutes` to all GitHub Actions jobs, pinned `golangci-lint` to `v2.15.0` in CI, tightened `deploy.yml` permissions and CI mock drift detection, enabled `golangci-lint` on `tests/integration/`, fixed `.githooks/commit-msg` `pipefail`/`SIGPIPE` handling, installed Node.js 22 and removed invalid `golangci-lint` v1 `--fast=false` flag in `.devcontainer/`, wired `REDIS_URL` in `docker-compose.devcontainer.yml`, added `read_only`/`no-new-privileges` and `HTTP_*_TIMEOUT` env parity to `docker-compose.yml` and `.env.example`, fixed recursive `.dockerignore` patterns, excluded mocks in `make coverage`, and updated smoke scripts with `curl` timeouts, 62s default unblock wait, and `sliding_window` Redis inspection.

### Fixed
- Prevented unbounded in-memory map growth under high-cardinality traffic in `storage.InMemoryStore` by adding goroutine-free amortized periodic sweeps (`sweepExpiredLocked` + `windowStrategy.pruneExpired`) across counters, sliding-window logs, blocks, and token configs (`AUD-03`).
- Prevented `time.Duration` overflow and oversized request bodies by enforcing upper bounds (`entity.MaxPolicySeconds`, `entity.MaxPolicyRequests`) across `entity`, `config`, and `POST /api-key`, and aligning `maxAPIKeyRequestBodyBytes` to 16 KiB (`AUD-03`).

## [1.0.0] - 2026-11-30

### Added
- Bilingual portfolio-grade documentation in `README.md` (English) and `README.pt-BR.md` (Brazilian Portuguese) with language switcher links, Render production/staging Live Demo URLs, Clean Architecture and Redis Lua sequence Mermaid diagrams, full environment variable and HTTP header references, Dev Container 1-click setup guide, testing pyramid breakdown, and CI/CD & tooling documentation (`T15`).
- Business-rule, boundary, and integration test coverage across `tests/integration/`, `internal/infra/http/playground` (`api_test.mjs`, `state_test.mjs`, and expanded `logic_test.mjs`, `dom_test.mjs`, `thermometer_test.mjs`, `embed_test.go`), plus `make test-js` integrated into `Makefile`, `.github/workflows/ci.yml`, and `.githooks/pre-commit` (`OPT-11c`).
- Business-rule, boundary, and helper-level unit test coverage across `internal/infra/config`, `internal/infra/di`, `internal/infra/app`, `internal/infra/http`, `internal/infra/http/middleware`, `internal/infra/http/handler`, and `internal/infra/http/routes` (`OPT-11b`), including direct tests for `extractClientIP`, `handleEvaluationFailure`, `WriteRateLimitExceeded`/`WriteServiceUnavailable`, `decodeCreateAPIKeyRequest`, `validateCreateAPIKeyRequest`, `resolveTokenExpiration`, `resolveAlgorithm`, `buildInMemoryStore`, `buildRedisStore`, `verifyRedisConnection`, shutdown timeout behavior, `404`/`405` contracts, and all 12 allowlisted playground assets with `Cache-Control` verification.
- Business-rule, boundary, concurrency, and helper-level unit test coverage across `internal/business/entity`, `internal/business/usecase`, `internal/infra/storage`, and `internal/infra/redis` (`OPT-11a`), including `limiter_store_test.go` for real-store concurrency and Redis orphan-block recovery, plus direct tests for `validateTokenPolicy`, `resolvePolicy`, `checkBlocked`, `insertSortedTimestamp`, `pruneExpiredTimestamps`, `slidingResetSeconds`, and `generateNonce`.
- Modular unit tests for helpers refactored in `OPT-08` across `internal/infra/config` (`config_internal_test.go`), `internal/business/usecase` (`buildDecision`, `buildAllowedDecision`, `buildRejectedDecision`, `ensureBlocked`), `internal/infra/http` (`durationOrDefault`, `resolveServerSettings`, `handleRateLimitExceeded`, `handleProtected`), and embedded playground scripts (`thermometer_test.mjs`, `dom_test.mjs`), plus integration endpoint assertions for `/assets/js/thermometer.js` and `/assets/js/dom.js`.

### Changed
- Removed tautological `internal/business/entity/rate_limit_decision_test.go`, deduplicated overlapping orchestration tests in `internal/business/usecase/limiter_test.go`, and relocated shared `AddRequest` validation tests to `internal/infra/redis/redis_store_test.go` (`OPT-11a`).
- Completed full English-language audit across Go source, tests, Lua scripts, embedded playground assets, shell scripts, API collections, hooks, and CI/container configurations (`OPT-09`), confirming only `README.md` (deferred to `T15`) contains Portuguese text.
- Audited and standardized Go comments across all packages (`OPT-10`), adding the missing `Package integration` comment in `tests/integration/helpers_test.go`, removing redundant struct/inline comments in `internal/business/entity/token_config.go`, `internal/infra/config/config.go`, `.golangci.yml`, and unit/integration test files while preserving non-obvious invariant and rationale comments.
- Refactored overly long and multi-responsibility functions across configuration loading and validation (`internal/infra/config`), rate-limit decision construction (`internal/business/usecase`), HTTP server/middleware/routes (`internal/infra/http`), and embedded playground scripts (`internal/infra/http/playground/assets/js`) into smaller single-responsibility helpers without altering external contracts or behavior.

### Fixed
- Fixed Playground JS edge-case bugs (`OPT-11c`): prevented false permanent token expiration when `X-RateLimit-Limit` is missing or `ipMaxConfigured` is `0`, handled non-JSON HTTP error bodies safely in `api.js`, eliminated `setInterval` leak on synchronous expiry in `thermometer.js` (with injectable clock and `stop()`), preserved original Copy button labels across rapid double-clicks in `dom.js`, captured request policy state before `await` and truncated burst counts in `main.js`/`logic.js`, and updated obsolete Redis key lookups (`ip:<ip>:count`, `token:<token>:count`, `token:<token>:blocked`) in `scripts/*.sh`.
- Eliminated potential graceful shutdown deadlock on timeout by forcing `http.Server.Close()` when `Shutdown(ctx)` fails in `internal/infra/http/server.go` and bounding server-exit waits in `internal/infra/app/app.go` (`OPT-11b`).
- Canonicalized IPv6 addresses in `extractClientIP` (`parsed.String()`) to prevent equivalent IPv6 representations from bypassing rate limits, and normalized `API_KEY` before computing `has_token` in middleware logs (`OPT-11b`).
- Prevented Redis credential leakage in `validateRedisURL` parse errors, implemented credential-redacting `Config.LogValue()` and `Config.String()`, and rejected signed ports (`+8080`) and empty Redis hostnames (`redis://:6379/0`) in `internal/infra/config` (`OPT-11b`).
- Hardened `POST /api-key` decoding with `http.MaxBytesReader` (`413 Request Entity Too Large`), `DisallowUnknownFields()`, trailing-token rejection, and nil `TokenConfig` guarding; made `Dependencies.Close()` idempotent via `sync.Once` and guarded `RegisterRoutes` against nil dependencies (`OPT-11b`).
- Delegated orphan `:blocked` keys without TTL (`RemainingSeconds <= 0`) from `RateLimiterUseCase.checkBlocked` to `store.AddRequest` so Redis Lua scripts atomically heal or delete stale blocks instead of locking keys permanently (`OPT-11a`).
- Validated positive `TimeWindowSeconds`, positive `MaxRequests`, non-negative `BlockedDurationSeconds`, and positive `TokenTTLSeconds` in `RateLimiterUseCase.CreateToken` and both store implementations, while persisting canonical normalized token IDs (`OPT-11a`).
- Cleared active rate-limit window state (`:count`/`:log` and in-memory strategy state) inside explicit `Block()` calls in both Redis and in-memory stores to prevent re-block loops when `timeWindowSec > blockedDuration`, and aligned `redis.Store.GetConfigByToken` context checks and `parseAddRequestResult` range validation (`OPT-11a`).
- Clamped `fixedWindowStrategy.record` reset seconds and preserved sorted timestamp ordering in `slidingWindowStrategy.record` on backwards clock jumps, guarding against `maxRequests <= 0` (`OPT-11a`).

## [0.5.0] - 2026-11-29

### Added
- Multi-environment Continuous Deployment workflow (`.github/workflows/deploy.yml`) with automated Render staging deployments on `dev` pushes (`deploy-staging` via `RENDER_STAGING_DEPLOY_HOOK_URL`) alongside production deployments on `main` pushes (`deploy-production` via `RENDER_DEPLOY_HOOK_URL`), per-branch concurrency isolation, and GitHub Environments (`staging` and `production`).
- Automated multi-arch (`linux/amd64`, `linux/arm64`) Docker image publishing workflow (`.github/workflows/ghcr.yml`) to GitHub Container Registry (`ghcr.io`) on SemVer release tags (`v*`) with OCI metadata and `latest` tagging via `docker/metadata-action`.
- Reproducible Dev Container environment (`.devcontainer/devcontainer.json`, `.devcontainer/Dockerfile`, and `.devcontainer/docker-compose.devcontainer.yml`) reusing the `redis:7-alpine` service from `docker-compose.yml` with pinned Go `1.26.4`, `golangci-lint` `v2.15.0`, `mockery` `v3.9.2`, `gh`, `redis-tools`, and automatic Git hook setup.
- `BenchmarkAllowRequest` micro-benchmark suite in `internal/business/usecase/limiter_benchmark_test.go` comparing throughput (`ns/op`) and allocations (`B/op`, `allocs/op`) across `InMemoryStore` and `RedisStore` (`miniredis` by default, or `REDIS_BENCH_ADDR` when set) for both `fixed_window` and `sliding_window` algorithms in sequential and parallel modes.
- `make bench` target in `Makefile` to run `BenchmarkAllowRequest` with `-benchmem`.
- Integration test coverage in `tests/integration/ratelimit_token_test.go` verifying IP quota exhaustion after token TTL expiry and fallback to IP limits when a blocked token's TTL expires.

### Fixed
- Playground request stream badge now displays `IP (fallback)` instead of `TOKEN` when an `API_KEY` header falls back to IP limits (expired TTL, disabled token limiting, or server-detected fallback).

## [0.4.0] - 2026-11-28

### Added
- Embedded interactive visual playground (`embed.FS` in `internal/infra/http/playground` served by `PlaygroundHandler` on `GET /`, `GET /playground`, `GET /playground/config`, and `GET /assets/*`) displaying non-secret runtime settings, 1-click API key presets, live `curl` preview, single/burst simulator, synchronized quota/TTL thermometer, and filterable request stream.
- Configurable `RATE_LIMIT_ALGORITHM` environment variable (`fixed_window` by default, supporting `sliding_window`) documented in `.env.example` and `docker-compose.yml`, wired through `internal/infra/di` into both Redis and in-memory backends.
- Sliding Window Log rate-limiting strategy behind a dedicated `windowStrategy` interface in both `internal/infra/redis` (atomic Redis Sorted Set Lua script `scripts/sliding_window.lua` with unique request members, `PEXPIRE`, and orphan-key healing) and `internal/infra/storage` (lazy-pruned in-memory timestamp log with zero goroutines), covered by unit and integration tests.
- Configurable `FAIL_OPEN` environment variable (`false` by default) to allow requests through with a structured warning log when the rate-limiter storage backend is unavailable, documented in `.env.example` and covered by unit and integration tests.
- `WriteServiceUnavailable` HTTP response helper emitting `503 Service Unavailable` with JSON error body (`{"error": "service temporarily unavailable"}`).

### Changed
- Renamed `internal/infra/redis/scripts/add_request.lua` to `fixed_window.lua` and separated `strategy.go`, `fixed_window.go`, and `sliding_window.go` (with matching test files) across `internal/infra/redis` and `internal/infra/storage`.
- Updated `RateLimitMiddleware` fail-closed error handling (`FAIL_OPEN=false`) to return HTTP `503 Service Unavailable` instead of `429 Too Many Requests` when rate-limit evaluation fails due to storage unavailability.

### Fixed
- Normalized `API_KEY` tokens (trimming whitespace and optional `token:` prefix) in `RateLimiterUseCase.resolvePolicy` before lookup and `LimiterKey` construction, preventing header variations from creating separate rate-limit buckets for the same token.

## [0.3.0] - 2026-11-27

### Added
- End-to-end integration test suite (`86.5%` coverage of `./internal/...`) covering both `redis` (`miniredis`) and `memory` strategies, HTTP rate-limit headers, token precedence/fallback, lifecycle/graceful shutdown, unreachable Redis startup resilience, store contract, and concurrent bursts (`tests/integration/`).
- Unit test suites (`>= 85%` package coverage) for `internal/infra/http/handler`, `internal/infra/http/routes`, `internal/infra/http`, `internal/infra/di`, and `internal/infra/app`.
- Standard rate-limit HTTP headers (`X-RateLimit-Limit`, `X-RateLimit-Remaining`, `X-RateLimit-Reset`) on protected responses and `Retry-After` on HTTP `429` responses in `RateLimitMiddleware`.
- Centralized Mockery v3 configuration (`.mockery.yaml` with `testify` template), `make mocks` target pinned to `v3.9.2`, and CI mock-drift check in `.github/workflows/ci.yml`.
- Atomic Redis rate-limiting Lua script embedded via `//go:embed` (`internal/infra/redis/scripts/add_request.lua`, executed via `EVALSHA` / `redis.NewScript`) with automatic orphan-key TTL healing, sub-second `PTTL` precision, and `miniredis` unit test suite (`>= 85%` package coverage) in `internal/infra/redis`.
- Structured configuration logging via `log/slog` (`LoadConfigWithLogger`), `STORAGE_TYPE` (`redis` | `memory`) option, HTTP server timeout settings, invariant validation (`Config.Validate`), and Redis credential masking (`MaskRedisURL`) in `internal/infra/config`.
- `RateLimitDecision` domain entity and unit tests in `internal/business/entity` (`>= 85%` package coverage).
- Typed store result structs (`AddRequestResult`, `BlockStatus`) and `context.Context` propagation in `service.LimiterStore` contract.

### Changed
- Enforced global `85%` minimum coverage gates (`UNIT_MIN_COV ?= 85` and `INTEGRATION_MIN_COV ?= 85`, excluding generated `/mock/` files) in `Makefile` and added `make test-integration` to `.githooks/pre-commit`.
- Hardened HTTP server timeouts (`ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout`, `IdleTimeout`), wired `STORAGE_TYPE` (`redis` vs. `memory`) strategy selection and `Dependencies.Close()` resource cleanup in `internal/infra/di`, simplified `app.Start()` to a single `signal.NotifyContext` with `log/slog` structured logging and graceful shutdown, allowed optional `token_ttl: 0` in `POST /api-key` (falling back to `DEFAULT_TOKEN_TTL`), and removed `internal/infra/http/handler/` and `internal/infra/http/routes/` from `.golangci.yml` temporary exclusions.
- Refactored `RateLimitMiddleware` (`internal/infra/http/middleware`) to propagate `r.Context()`, inject `*slog.Logger` without logging raw `API_KEY` tokens, translate comments/tests to English, expand table-driven unit tests (`97.6%` package coverage), and remove `internal/infra/http/middleware/` from `.golangci.yml` temporary exclusions.
- Migrated `MockRateLimiterUseCase` generation from Mockery v2 `//go:generate` directives to Mockery v3 (`NewMockRateLimiterUseCase(t)` + `.EXPECT()`), and updated `internal/infra/http/middleware/ratelimit_test.go` accordingly.
- Refactored `RateLimiterUseCase` (`internal/business/usecase`) to propagate `context.Context`, inject `*slog.Logger` and `RateLimiterConfig` (`EnableTokenLimiting`, `DefaultTokenTTL`), return `*entity.RateLimitDecision`, update `MockRateLimiterUseCase`, add table-driven unit tests (`>= 85%` package coverage), and remove `internal/business/` from `.golangci.yml` temporary exclusions.
- Renamed `redis.RedisStore`/`redis.NewRedisStore` to idiomatic `redis.Store`/`redis.NewStore`, removed `internal/infra/redis/` from `.golangci.yml` temporary exclusions, and standardized key prefixes and error wrapping.
- Translated domain entities (`LimiterKey`, `TokenConfig`), DTOs (`CreateAPIKeyRequest`, `CreateAPIKeyResponse`), and `service.LimiterStore` comments to English.
- Minimally adapted `RedisStore`, `InMemoryStore`, and `RateLimiterUseCase` signatures to satisfy the updated `service.LimiterStore` contract.

### Removed
- Dead code: `RequestEvent` (`internal/business/entity/request_event.go`), `LimiterStoreConfig`, and `NewLimiterStore` (`internal/business/service/store.go`).

### Fixed
- Replaced sleeping background goroutines in `InMemoryStore.SaveTokenConfig` with lazy expiration, fixed canonical `token:<id>` key lookup and `ResetKey` mismatch, added `context.Context` cancellation checks and `RedisStore`-parity rate-limit calculations, and removed `internal/infra/storage/` from `.golangci.yml` temporary exclusions (`>= 85%` package coverage).

## [0.2.0] - 2026-11-25

### Added
- Automated Continuous Deployment workflow (`.github/workflows/deploy.yml`) that triggers a Render production deployment via Deploy Hook only after the `CI` workflow succeeds on `main`.
- Support for `REDIS_URL` connection strings (including TLS `rediss://` for managed Redis providers such as Upstash).
- GitHub Repository Rulesets (`protect-main` and `protect-dev`) enforcing Pull Requests, blocking direct pushes, force-pushes, and branch deletions, and requiring all 4 CI status checks (`Lint & Format`, `Unit Tests`, `Integration Tests`, `Docker Build`) to pass before merging.
- GitHub Actions CI workflow (`.github/workflows/ci.yml`) running parallel jobs for `gofmt` + `golangci-lint`, unit tests with `-race` and coverage summary, integration tests with `-race` and coverage summary, and multi-stage Docker build validation.
- Versioned Git hooks in `.githooks/` (`pre-commit` enforcing `gofmt`, `make lint`, and `make test-unit`; `commit-msg` enforcing Conventional Commits 1.0.0 in English).
- Standardized `Makefile` providing targets for build, run, test with race detection, configurable coverage gates (`test-unit`, `test-integration`), coverage reporting, linting, hooks setup, and Docker Compose orchestration.
- Multi-stage `Dockerfile` (`golang:1.26.4-alpine` builder and non-root `alpine:3.21` runtime with healthcheck).
- `.dockerignore` to keep Docker build contexts minimal and free of local artifacts.
- `STORAGE_TYPE` configuration variable (`redis` | `memory`) in `.env.example`.
- `CHANGELOG.md` following Keep a Changelog and Semantic Versioning conventions.

### Changed
- Standardized application port configuration from `APP_PORT` to `PORT` (default `8080`) and aligned default rate-limiter settings across `config.go`, `.env.example`, `Dockerfile`, and `docker-compose.yml` without logging sensitive credentials.
- Linters configuration in `.golangci.yml` enabling `errcheck`, `govet`, `staticcheck`, `ineffassign`, `unused`, `revive`, `gosec`, `misspell`, and `gofmt`.
- Updated `docker-compose.yml` to orchestrate both `redis` (with healthcheck) and the `app` service.
- Updated Go version in `go.mod` from `1.24.4` to `1.26.4`.
- Renamed `.env example` to `.env.example` with English documentation and defaults.
- Renamed `API/health.http` to `API/requests.http`, fixed JSON payload syntax, and replaced hardcoded token with a placeholder.
- Consolidated root shell scripts into executable English scripts under `scripts/` (`test_ip_sequential.sh`, `test_ip_round_robin.sh`, `test_mixed_rate_limit.sh`).
- Expanded `.gitignore` to exclude binaries, coverage reports, and IDE/OS files.

## [0.1.0] - 2025-10-21

### Added
- Initial HTTP rate limiter implementation supporting IP and `API_KEY` token rate limiting with Redis and in-memory storage backends.
