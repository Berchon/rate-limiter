# Go Rate Limiter

**English** | [Português (BR)](README.pt-BR.md)

[![Go Version](https://img.shields.io/badge/Go-1.26.4-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![CI](https://github.com/Berchon/rate-limiter/actions/workflows/ci.yml/badge.svg)](https://github.com/Berchon/rate-limiter/actions/workflows/ci.yml)
[![CD](https://github.com/Berchon/rate-limiter/actions/workflows/deploy.yml/badge.svg)](https://github.com/Berchon/rate-limiter/actions/workflows/deploy.yml)
[![GHCR](https://github.com/Berchon/rate-limiter/actions/workflows/ghcr.yml/badge.svg)](https://github.com/Berchon/rate-limiter/actions/workflows/ghcr.yml)
[![Redis](https://img.shields.io/badge/Redis-7--alpine-DC382D?logo=redis&logoColor=white)](https://redis.io/)
[![Docker](https://img.shields.io/badge/Docker-Multi--Stage-2496ED?logo=docker&logoColor=white)](Dockerfile)
[![Coverage](https://img.shields.io/badge/Coverage-%3E%3D%2085%25-brightgreen)](Makefile)

A production-grade, configurable HTTP Rate Limiter written in **Go**, designed around **Clean Architecture**, **atomic Redis Lua scripting**, **interchangeable storage and algorithm strategies**, **strict CI/CD quality gates**, and an **embedded interactive visual playground**.

---

## Table of Contents

- [Live Demo](#live-demo)
- [Core Features](#core-features)
- [Architecture & Sequence Diagrams](#architecture--sequence-diagrams)
- [Engineering Techniques & Design Decisions](#engineering-techniques--design-decisions)
- [Configuration & Environment Variables](#configuration--environment-variables)
- [HTTP API, Headers & Examples](#http-api-headers--examples)
- [Running the Project](#running-the-project)
- [1-Click Reproducible Dev Environment (Dev Container)](#1-click-reproducible-dev-environment-dev-container)
- [Testing Strategy (Unit, Integration, JS, Benchmarks & Smoke)](#testing-strategy-unit-integration-js-benchmarks--smoke)
- [Tooling, Automation, YAML Configs & CI/CD](#tooling-automation-yaml-configs--cicd)
- [Project Structure](#project-structure)

---

## Live Demo

Both environments are deployed automatically on **Render** (backed by **Upstash Redis** over TLS `rediss://`) after CI passes:

| Environment | Branch | URL | Purpose |
| :--- | :--- | :--- | :--- |
| **Production** | `main` | https://rate-limiter-1cjs.onrender.com/ | Stable release environment |
| **Staging** | `dev` | https://stage-rate-limiter-1cjs.onrender.com/ | Continuous integration preview |

> **Note:** Free-tier Render instances sleep after inactivity; the first request may take a few seconds to wake up.

### Quick Live Test

1. Open the **Embedded Visual Playground** directly in your browser: https://rate-limiter-1cjs.onrender.com/
2. Or test from your terminal:

```bash
# Check service health
curl -i https://rate-limiter-1cjs.onrender.com/health

# Trigger IP rate limiting on /protected (repeat until 429 Too Many Requests)
curl -i https://rate-limiter-1cjs.onrender.com/protected

# Create a custom API key token (10 requests per 10s window, 15s block, 120s TTL)
curl -s -X POST https://rate-limiter-1cjs.onrender.com/api-key \
  -H "Content-Type: application/json" \
  -d '{"time_window":10,"max_requests":10,"blocked_duration":15,"token_ttl":120}'

# Use the returned token (overrides IP rate limit)
curl -i -H "API_KEY: <your-token>" https://rate-limiter-1cjs.onrender.com/protected
```

---

## Core Features

- **Dual Limiting Criteria with Token Precedence:** Limits requests by **client IP** or by **API token** (`API_KEY` header). When a valid, active token is present and `ENABLE_TOKEN_LIMITING=true`, token rules override IP rules; unknown or expired tokens seamlessly fall back to IP limits.
- **Interchangeable Storage Backends (`STORAGE_TYPE`):**
  - `redis` (default): Distributed state via **atomic Lua scripts** (`EVALSHA` via `redis.NewScript`), supporting both `redis://` and TLS `rediss://`.
  - `memory`: Thread-safe in-memory backend using **lazy expiration** (zero sleeping goroutines).
- **Interchangeable Rate-Limiting Algorithms (`RATE_LIMIT_ALGORITHM`):**
  - `fixed_window` (default): Deterministic fixed-interval counters.
  - `sliding_window`: Sliding Window Log using Redis Sorted Sets (`ZADD`/`ZREMRANGEBYSCORE`/`ZCARD`) in Redis and sorted timestamp logs in memory.
- **Configurable Failure Policy (`FAIL_OPEN`):**
  - `false` (default, fail-closed): Returns HTTP `503 Service Unavailable` when the storage backend is unreachable.
  - `true` (fail-open): Allows traffic through with a structured `WARN` log entry.
- **Standard Rate-Limit Headers:** Always emits `X-RateLimit-Limit`, `X-RateLimit-Remaining`, and `X-RateLimit-Reset` on protected responses, plus `Retry-After` on `429 Too Many Requests`.
- **Embedded Visual Playground (`embed.FS`):** Single-page HTML/CSS/JS UI served directly from the Go binary at `/` and `/playground` (zero Node.js build step) with 1-click token presets, live `curl` preview, single/burst simulator, quota thermometer, and filterable request stream.

---

## Architecture & Sequence Diagrams

### Clean Architecture & Strategy Pattern

Dependencies strictly point inward (`cmd` -> `internal/infra` -> `internal/business/usecase` -> `internal/business/entity` & `service`), keeping domain entities and use cases isolated from HTTP, Redis, or Viper details.

```mermaid
flowchart TD
    Client["HTTP Client / Browser Playground"] --> Router["Chi Router + RateLimitMiddleware"]
    Router --> Handlers["HTTP Handlers (Health, APIKey, Protected, Playground)"]
    Handlers --> UseCase["RateLimiterUseCase (internal/business/usecase)"]
    Router --> UseCase

    UseCase --> StoreContract["LimiterStore Interface (internal/business/service)"]
    UseCase --> Entities["Entities & Decisions (internal/business/entity)"]

    RedisStore["RedisStore (internal/infra/redis)"] -.->|implements| StoreContract
    InMemoryStore["InMemoryStore (internal/infra/storage)"] -.->|implements| StoreContract

    RedisStore --> RedisAlgo["windowStrategy: FixedWindow / SlidingWindow (Lua)"]
    InMemoryStore --> MemAlgo["windowStrategy: FixedWindow / SlidingWindow (Lazy)"]

    DI["DI Container (internal/infra/di)"] --> UseCase
    DI --> RedisStore
    DI --> InMemoryStore
    Config["Config + slog Redaction (internal/infra/config)"] --> DI
    App["App Lifecycle + Graceful Shutdown (internal/infra/app)"] --> DI
```

### Request Evaluation Sequence (Token Precedence + Atomic Redis Lua)

```mermaid
sequenceDiagram
    autonumber
    participant C as Client
    participant M as RateLimitMiddleware
    participant U as RateLimiterUseCase
    participant S as LimiterStore

    C->>M: GET /protected (optional API_KEY header)
    M->>M: Extract and canonicalize client IP
    M->>U: AllowRequest(ctx, ip, token)

    alt ENABLE_TOKEN_LIMITING=true and API_KEY present
        U->>S: GetConfigByToken(ctx, normalizedToken)
        alt Token active
            S-->>U: TokenConfig (overrides IP policy)
        else Token missing or expired
            U->>U: Fallback to IP policy
        end
    else No token or token limiting disabled
        U->>U: Select IP policy
    end

    U->>S: AddRequest(ctx, key, windowSec, maxReq, blockSec)
    Note over S: Atomic Redis Lua (EVALSHA): heal orphan blocks, check active block, update window, block if limit exceeded
    S-->>U: Result (count, ttl, blocked, reset)

    alt Storage failure
        alt FAIL_OPEN=true
            U-->>M: Allowed (structured WARN log)
            M-->>C: 200 OK
        else FAIL_OPEN=false
            U-->>M: Error
            M-->>C: 503 Service Unavailable
        end
    else Blocked (429)
        U-->>M: RateLimitDecision(Allowed=false, RetryAfter)
        M-->>C: 429 Too Many Requests + X-RateLimit-* + Retry-After
    else Allowed (200)
        U-->>M: RateLimitDecision(Allowed=true, Remaining, Reset)
        M-->>C: 200 OK + X-RateLimit-*
    end
```

---

## Engineering Techniques & Design Decisions

### Go & Backend Craftsmanship
- **Atomic Redis Operations via Lua Scripts (`redis.NewScript`):** Replaces multi-round-trip sequences (`IsBlocked` -> `Incr` -> `TTL` -> `Expire`) with atomic server-side Lua scripts ([`fixed_window.lua`](internal/infra/redis/scripts/fixed_window.lua) and [`sliding_window.lua`](internal/infra/redis/scripts/sliding_window.lua)) executed via `EVALSHA`, eliminating race conditions under high concurrency and healing orphan `:blocked` keys without TTL.
- **Zero-Leak In-Memory Store:** Replaces `time.Sleep` background goroutines with **lazy expiration** timestamps protected by `sync.RWMutex`, preventing goroutine leaks during bursts or shutdown.
- **Context Propagation & Typed Decisions:** Every I/O boundary accepts `context.Context` as its first parameter; `AllowRequest` returns a typed `*entity.RateLimitDecision` instead of positional tuples.
- **IP & Token Canonicalization:** `extractClientIP` normalizes IPv6 addresses via `net.ParseIP(...).String()` so equivalent representations cannot bypass limits; `resolvePolicy` trims whitespace and strips optional `token:` prefixes before lookup.
- **Explicit `Block()` Window Cleanup:** When blocking a key explicitly, active window counters/logs are cleared to prevent immediate re-block loops when `time_window > blocked_duration`.
- **HTTP Hardening & Graceful Shutdown:**
  - `http.Server` enforces explicit `ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout`, and `IdleTimeout`.
  - `POST /api-key` bounds payloads with `http.MaxBytesReader`, `DisallowUnknownFields()`, and trailing-token rejection.
  - `app.Start()` uses a single `signal.NotifyContext`, forces `http.Server.Close()` if `Shutdown(ctx)` times out, and closes Redis resources idempotently via `sync.Once`.
- **Structured Logging (`log/slog`) & Secret Redaction:** `*slog.Logger` is injected across layers; `Config.LogValue()` and `Config.String()` redact `RedisURL` credentials so passwords are never printed in startup logs or parse errors.

---

## Configuration & Environment Variables

Copy `.env.example` to `.env` for local runs (`cp .env.example .env`). Environment variables always take precedence over `.env` values.

| Variable | Default | Allowed / Format | Description |
| :--- | :--- | :--- | :--- |
| `PORT` | `8080` | `1`–`65535` | HTTP server listening port (PaaS compatible) |
| `STORAGE_TYPE` | `redis` | `redis` \| `memory` | Persistence backend strategy |
| `RATE_LIMIT_ALGORITHM` | `fixed_window` | `fixed_window` \| `sliding_window` | Rate-limiting algorithm strategy |
| `REDIS_URL` | `redis://localhost:6379/0` | `redis://` \| `rediss://` | Redis connection string (supports TLS in production) |
| `RATE_BY_IP_TIME_WINDOW` | `5` | Positive integer (seconds) | Time window for IP-based limiting |
| `RATE_BY_IP_MAX_REQUESTS` | `2` | Positive integer | Max requests per IP within the window |
| `RATE_BY_IP_BLOCKED_DURATION` | `60` | Non-negative integer (seconds) | Block duration after an IP exceeds its limit |
| `ENABLE_TOKEN_LIMITING` | `true` | `true` \| `false` | Enables or disables `API_KEY` token overrides |
| `DEFAULT_TOKEN_TTL` | `40` | Positive integer (seconds) | Default token lifetime when `token_ttl` is `0` |
| `FAIL_OPEN` | `false` | `true` \| `false` | `false` returns `503` on store outage; `true` allows requests |
| `TRUST_PROXY` | `true` | `true` \| `false` | `true` trusts `X-Forwarded-For` behind a reverse proxy; `false` uses `RemoteAddr` only to prevent IP spoofing |

---

## HTTP API, Headers & Examples

A full REST Client collection is maintained in [`API/requests.http`](API/requests.http).

### Endpoints

| Method | Path | Rate Limited | Description |
| :--- | :--- | :---: | :--- |
| `GET` | `/` | No | Embedded Visual Playground UI |
| `GET` | `/playground` | No | Alias for the Embedded Visual Playground UI |
| `GET` | `/playground/config` | No | Non-secret runtime configuration for the Playground UI |
| `PUT` | `/playground/config` | No | Update live runtime rate-limit and proxy settings without restarting |
| `GET` | `/health` | No | Liveness/health check (`200 OK`) |
| `GET` | `/ping` | No | Lightweight ping check (`200 OK`) |
| `POST` | `/api-key` | No | Creates a custom rate-limited API token |
| `GET` | `/protected` | **Yes** | Protected endpoint guarded by `RateLimitMiddleware` |

### Response Headers

Protected responses include:
- `X-RateLimit-Limit`: Configured request limit for the active policy (Token or IP).
- `X-RateLimit-Remaining`: Remaining requests in the current window (`0` when blocked).
- `X-RateLimit-Reset`: Seconds until the current window or block expires.
- `Retry-After`: Seconds to wait before retrying (included on `429 Too Many Requests`).

### `curl` Examples

```bash
# 1. Create a token (if token_ttl is 0, DEFAULT_TOKEN_TTL is used)
curl -s -X POST http://localhost:8080/api-key \
  -H "Content-Type: application/json" \
  -d '{
    "time_window": 5,
    "max_requests": 3,
    "blocked_duration": 10,
    "token_ttl": 3600
  }'

# 2. Request /protected using IP rate limit
curl -i http://localhost:8080/protected

# 3. Request /protected using API_KEY header (overrides IP limit)
curl -i -H "API_KEY: <generated-token>" http://localhost:8080/protected
```

**Canonical `429 Too Many Requests` Body:**

```json
{
  "error": "you have reached the maximum number of requests or actions allowed within a certain time frame"
}
```

**Fail-Closed `503 Service Unavailable` Body (`FAIL_OPEN=false` on store outage):**

```json
{
  "error": "service temporarily unavailable"
}
```

---

## Running the Project

### Option 1: 1-Command Full Stack with Docker Compose (Recommended)

Starts **Redis 7** (with `redis-cli ping` healthcheck) and the **Go application** (multi-stage non-root Alpine container) together:

```bash
git clone https://github.com/Berchon/rate-limiter.git
cd rate-limiter
docker compose up --build -d
```

The API and Visual Playground will be available at `http://localhost:8080`. To stop the stack:

```bash
docker compose down
```

### Option 2: Run Locally with Go

Requires **Go 1.26.4** (or `GOTOOLCHAIN=auto`) and a running Redis instance (or `STORAGE_TYPE=memory`):

```bash
cp .env.example .env
make run
# Or with in-memory storage (no Redis required):
STORAGE_TYPE=memory go run ./cmd/webapp
```

---

## 1-Click Reproducible Dev Environment (Dev Container)

The repository includes a complete **Dev Container** setup under [`.devcontainer/`](.devcontainer/devcontainer.json) so anyone can open a fully provisioned environment in **1 click** (VS Code Dev Containers or GitHub Codespaces) without installing Go, Redis, or linters on the host machine.

### How to Open It

- **Option A — Local (VS Code):**
  1. Install **Docker** (Docker Desktop or Docker Engine + Compose) and **VS Code** with the **Dev Containers** extension (`ms-vscode-remote.remote-containers`).
  2. Clone the repository and open it in VS Code:
     ```bash
     git clone https://github.com/Berchon/rate-limiter.git
     code rate-limiter
     ```
  3. Click **"Reopen in Container"** when prompted (or open the Command Palette `Ctrl+Shift+P` and run **`Dev Containers: Reopen in Container`**).
  4. Wait for the initial container build — Redis starts automatically and `postCreateCommand` configures Git hooks and downloads Go modules.

- **Option B — Cloud (GitHub Codespaces, zero local setup):**
  1. On GitHub, click **Code -> Codespaces -> Create codespace on dev** (or `main`).
  2. Once ready, the terminal already has Go, Redis, linters, and Git hooks configured.

### Strategy & Provisioned Stack
1. **Compose Reuse:** [`.devcontainer/docker-compose.devcontainer.yml`](.devcontainer/docker-compose.devcontainer.yml) extends [`docker-compose.yml`](docker-compose.yml) to attach directly to the `redis:7-alpine` service network.
2. **Pinned Tooling ([`.devcontainer/Dockerfile`](.devcontainer/Dockerfile)):**
   - **Go `1.26.4`** (`golang:1.26.4-bookworm`)
   - **`golangci-lint` `v2.15.0`**
   - **`mockery` `v3.9.2`**
   - **`gopls` `v0.21.1`** & **`dlv` `v1.27.2`**
   - **`gh` CLI**, `redis-tools`, `jq`, `gawk`, `make`, `git`
3. **Zero-Touch Onboarding (`postCreateCommand`):** Automatically runs `make setup-hooks && go mod download`, configures VS Code extensions (`golang.go`, `humao.rest-client`, `redhat.vscode-yaml`, `ms-azuretools.vscode-docker`), forwards ports `8080` and `6379`, and enables `-race` + `golangci-lint` on save.

---

## Testing Strategy (Unit, Integration, JS, Benchmarks & Smoke)

Quality is enforced by a multi-layer testing pyramid with **hard >= 85% coverage gates** and **`-race`** enabled across all Go suites:

| Test Layer | Command | Scope & Techniques | Gate |
| :--- | :--- | :--- | :--- |
| **Go Unit Tests** | `make test-unit` | Table-driven tests, `testify/require` & `assert`, `miniredis/v2`, and `mockery v3` `.EXPECT()` mocks across `internal/...` and `cmd/...` (generated `/mock/` excluded) | `-race -covermode=atomic`, **>= 85%** |
| **Go Integration Tests** | `make test-integration` | End-to-end HTTP router + middleware + usecase + real/emulated store (`tests/integration/`), concurrent `sync.WaitGroup` bursts, IPv6, token fallback, `FAIL_OPEN`/`503`, graceful shutdown, and embedded playground assets | `-race -coverpkg=./internal/...`, **>= 85%** |
| **Playground JS Tests** | `make test-js` | Zero-dependency Node.js native test runner (`node --test`) covering `api`, `state`, `logic`, `dom`, and `thermometer` modules (`*_test.mjs`) | 100% pass (CI + `pre-commit`) |
| **Micro-Benchmarks** | `make bench` | `BenchmarkAllowRequest` (`-benchmem`) comparing `InMemoryStore` vs `RedisStore` (`miniredis` or `REDIS_BENCH_ADDR`) across `fixed_window` & `sliding_window` (sequential & parallel) | Throughput (`ns/op`) & allocs (`B/op`, `allocs/op`) |
| **Live Smoke Scripts** | `scripts/*.sh` | Bash smoke tests for sequential IP limiting, round-robin IP bursts, and mixed IP/token scenarios against a running server | HTTP status & header verification |

### Quick Commands

```bash
make test-unit          # Unit tests with -race and >= 85% gate
make test-integration   # Integration tests with -race and >= 85% gate
make test-js            # Playground JS tests (node --test)
make test               # Full Go test suite with -race
make coverage           # Generate coverage.html report
make bench              # Run BenchmarkAllowRequest micro-benchmarks
```

---

## Tooling, Automation, YAML Configs & CI/CD

### `Makefile` & Linter
- **[`Makefile`](Makefile):** Standardizes `build`, `run`, `test`, `test-unit`, `test-integration`, `test-js`, `bench`, `coverage`, `lint`, `mocks`, `setup-hooks`, `docker-up`, `docker-down`, and `clean`.
- **[`.golangci.yml`](.golangci.yml):** `golangci-lint` v2 configuration enabling `errcheck`, `govet`, `staticcheck`, `ineffassign`, `unused`, `revive`, `gosec`, `misspell`, and `gofmt` formatter.
- **[`.mockery.yaml`](.mockery.yaml):** Centralized **Mockery v3** config using `template: testify` to generate type-safe `.EXPECT()` mocks (`NewMockRateLimiterUseCase(t)`).

### Versioned Git Hooks (`.githooks/`)
Activated via `make setup-hooks` (`git config core.hooksPath .githooks`):
- **[`.githooks/pre-commit`](.githooks/pre-commit):** Blocks commits if `gofmt -l .`, `make lint`, `make test-unit`, `make test-integration`, or `make test-js` fail.
- **[`.githooks/commit-msg`](.githooks/commit-msg):** Enforces **Conventional Commits 1.0.0** in English (`feat|fix|refactor|test|docs|chore|build|ci`, `<= 72` chars, lowercase imperative subject, no trailing period).

### Docker & Containerization
- **[`Dockerfile`](Dockerfile):** Multi-stage build (`golang:1.26.4-alpine` builder compiling a static `CGO_ENABLED=0` binary with `-trimpath -ldflags="-s -w"` -> `alpine:3.21` non-root `appuser` runtime with built-in `HEALTHCHECK`).
- **[`docker-compose.yml`](docker-compose.yml):** Orchestrates `redis:7-alpine` (with healthcheck + persistent volume) and `app` (`depends_on: service_healthy`).
- **[`.dockerignore`](.dockerignore):** Keeps build context minimal by excluding `.git`, coverage files, `.env`, binaries, and local scripts.

### GitHub Actions Workflows & Branch Protection
- **[`.github/workflows/ci.yml`](.github/workflows/ci.yml):** Runs on `push` and `pull_request` to `dev` and `main`:
  - `lint`: `gofmt`, `golangci-lint`, and **mock drift check** (`make mocks && git diff --exit-code internal/business/usecase/mock`).
  - `unit-tests`: `make test-unit` + coverage table published to `$GITHUB_STEP_SUMMARY`.
  - `integration-tests`: `make test-integration` + coverage table published to `$GITHUB_STEP_SUMMARY`.
  - `playground-js-tests`: Node 22 + `make test-js`.
  - `docker-build`: Docker Buildx build verification with GHA cache.
- **[`.github/workflows/deploy.yml`](.github/workflows/deploy.yml):** Triggered via `workflow_run` **only after `CI` succeeds**:
  - `dev` branch -> triggers **Render Staging** deploy hook.
  - `main` branch -> triggers **Render Production** deploy hook.
- **[`.github/workflows/ghcr.yml`](.github/workflows/ghcr.yml):** Builds and publishes multi-arch (`linux/amd64`, `linux/arm64`) Docker images to **GitHub Container Registry (`ghcr.io`)** on SemVer release tags (`v*`).
- **GitHub Repository Rulesets:** Both `dev` and `main` are protected against direct pushes, force-pushes, and deletion, requiring Pull Requests with green CI status checks (`dev` -> `main` promotion + mandatory `main` -> `dev` back-merge).

---

## Project Structure

```text
.
├── API/requests.http                    # REST Client HTTP collection
├── cmd/webapp/main.go                   # Application entrypoint
├── internal/
│   ├── business/
│   │   ├── entity/                      # Domain entities & RateLimitDecision
│   │   ├── service/                     # LimiterStore interface contract
│   │   └── usecase/                     # RateLimiterUseCase, benchmarks & mocks
│   └── infra/
│       ├── app/                         # Lifecycle & graceful shutdown
│       ├── config/                      # Viper env loading, validation & secret redaction
│       ├── di/                          # Explicit dependency injection container
│       ├── http/                        # Server, handlers, middleware, routes & playground
│       ├── redis/                       # RedisStore + atomic Lua scripts
│       └── storage/                     # InMemoryStore with lazy expiration
├── scripts/                             # Shell smoke-test scripts
├── tests/integration/                   # End-to-end integration test suite
├── .devcontainer/                       # 1-click Dev Container environment
├── .githooks/                           # pre-commit & commit-msg hooks
├── .github/workflows/                   # ci.yml, deploy.yml, ghcr.yml
├── Dockerfile & docker-compose.yml      # Multi-stage container & local stack
├── .golangci.yml & .mockery.yaml        # Linter & mock generation configs
├── Makefile                             # Standardized dev & CI targets
└── CHANGELOG.md                         # Keep a Changelog + SemVer history
```
