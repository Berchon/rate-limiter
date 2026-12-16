# Go Rate Limiter

[English](README.md) | **Português (BR)**

[![Go Version](https://img.shields.io/badge/Go-1.26.4-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![CI](https://github.com/Berchon/rate-limiter/actions/workflows/ci.yml/badge.svg)](https://github.com/Berchon/rate-limiter/actions/workflows/ci.yml)
[![CD](https://github.com/Berchon/rate-limiter/actions/workflows/deploy.yml/badge.svg)](https://github.com/Berchon/rate-limiter/actions/workflows/deploy.yml)
[![GHCR](https://github.com/Berchon/rate-limiter/actions/workflows/ghcr.yml/badge.svg)](https://github.com/Berchon/rate-limiter/actions/workflows/ghcr.yml)
[![Redis](https://img.shields.io/badge/Redis-7--alpine-DC382D?logo=redis&logoColor=white)](https://redis.io/)
[![Docker](https://img.shields.io/badge/Docker-Multi--Stage-2496ED?logo=docker&logoColor=white)](Dockerfile)
[![Coverage](https://img.shields.io/badge/Coverage-%3E%3D%2085%25-brightgreen)](Makefile)

Rate Limiter HTTP configurável e pronto para produção desenvolvido em **Go**, estruturado com **Clean Architecture**, **scripts Lua atômicos no Redis**, **estratégias intercambiáveis de armazenamento e algoritmo**, **portões rigorosos de CI/CD** e um **playground visual interativo embutido**.

---

## Sumário

- [Live Demo](#live-demo)
- [Funcionalidades Principais](#funcionalidades-principais)
- [Diagramas de Arquitetura e Sequência](#diagramas-de-arquitetura-e-sequência)
- [Técnicas de Engenharia e Decisões de Design](#técnicas-de-engenharia-e-decisões-de-design)
- [Configuração e Variáveis de Ambiente](#configuração-e-variáveis-de-ambiente)
- [API HTTP, Headers e Exemplos](#api-http-headers-e-exemplos)
- [Como Executar o Projeto](#como-executar-o-projeto)
- [Ambiente de Desenvolvimento Reproduzível em 1 Clique (Dev Container)](#ambiente-de-desenvolvimento-reproduzível-em-1-clique-dev-container)
- [Estratégia de Testes (Unitários, Integração, JS, Benchmarks e Smoke)](#estratégia-de-testes-unitários-integração-js-benchmarks-e-smoke)
- [Ferramentas, Automação, Arquivos YAML e CI/CD](#ferramentas-automação-arquivos-yaml-e-cicd)
- [Solução de Problemas (Troubleshooting)](#solução-de-problemas-troubleshooting)
- [Estrutura do Projeto](#estrutura-do-projeto)

---

## Live Demo

Ambos os ambientes recebem deploy contínuo automático no **Render** (conectados ao **Upstash Redis** via TLS `rediss://`) após a aprovação do CI:

| Ambiente | Branch | URL | Finalidade |
| :--- | :--- | :--- | :--- |
| **Produção** | `main` | https://rate-limiter-1cjs.onrender.com/ | Ambiente estável de releases |
| **Staging** | `dev` | https://stage-rate-limiter-1cjs.onrender.com/ | Prévia contínua de integração |

> **Observação:** Instâncias gratuitas do Render hibernam após inatividade; a primeira requisição pode levar alguns segundos para acordar o serviço.

### Teste Rápido no Ar

1. Acesse o **Playground Visual Embutido** diretamente no navegador: https://rate-limiter-1cjs.onrender.com/
2. Ou teste via terminal:

```bash
# Verificar saúde da aplicação
curl -i https://rate-limiter-1cjs.onrender.com/health

# Disparar limitação por IP em /protected (repita até receber 429 Too Many Requests)
curl -i https://rate-limiter-1cjs.onrender.com/protected

# Criar um token API_KEY customizado (10 reqs por janela de 10s, 15s de bloqueio, 120s de TTL)
curl -s -X POST https://rate-limiter-1cjs.onrender.com/api-key \
  -H "Content-Type: application/json" \
  -d '{"time_window":10,"max_requests":10,"blocked_duration":15,"token_ttl":120}'

# Usar o token retornado (sobrepõe as regras de IP)
curl -i -H "API_KEY: <seu-token>" https://rate-limiter-1cjs.onrender.com/protected
```

---

## Funcionalidades Principais

- **Critério Duplo com Precedência de Token:** Limita requisições por **IP do cliente** ou por **token de acesso** (header `API_KEY`). Quando um token válido e ativo é enviado e `ENABLE_TOKEN_LIMITING=true`, as regras do token se sobrepõem às de IP; tokens desconhecidos ou expirados fazem fallback transparente para o limite por IP.
- **Backends de Persistência Intercambiáveis (`STORAGE_TYPE`):**
  - `redis` (padrão): Estado distribuído via **scripts Lua atômicos** (`EVALSHA` com `redis.NewScript`), com suporte a `redis://` e TLS `rediss://`.
  - `memory`: Backend em memória *thread-safe* usando **expiração preguiçosa (*lazy expiration*)** (zero goroutines dormindo).
- **Algoritmos de Rate Limiting Intercambiáveis (`RATE_LIMIT_ALGORITHM`):**
  - `fixed_window` (padrão): Contadores determinísticos por janela fixa.
  - `sliding_window`: *Sliding Window Log* usando Redis Sorted Sets (`ZADD`/`ZREMRANGEBYSCORE`/`ZCARD`) no Redis e logs ordenados de timestamps em memória.
- **Política de Falha Configurável (`FAIL_OPEN`):**
  - `false` (padrão, *fail-closed*): Retorna HTTP `503 Service Unavailable` quando o backend de armazenamento fica indisponível.
  - `true` (*fail-open*): Permite a passagem do tráfego registrando um log estruturado de nível `WARN`.
- **Confiança em Headers de Proxy (`TRUST_PROXY`):** Extração configurável do IP do cliente (`true` confia em `X-Forwarded-For` atrás de proxies reversos; `false` usa apenas `RemoteAddr` para evitar spoofing de IP).
- **Configuração Dinâmica em Runtime (`PUT /playground/config`):** Atualizações *thread-safe* (`sync.RWMutex` / `atomic.Bool`) para 8 parâmetros dinâmicos (`RATE_BY_IP_*`, `ENABLE_TOKEN_LIMITING`, `DEFAULT_TOKEN_TTL`, `FAIL_OPEN`, `RATE_LIMIT_ALGORITHM` e `TRUST_PROXY`) sem reiniciar (`STORAGE_TYPE` permanece somente leitura).
- **Headers Padrão de Rate Limit:** Emite sempre `X-RateLimit-Limit`, `X-RateLimit-Remaining` e `X-RateLimit-Reset` nas rotas protegidas, além de `Retry-After` em respostas `429 Too Many Requests`.
- **Playground Visual Embutido (`embed.FS`):** Interface web em página única (HTML/CSS/JS) servida diretamente pelo binário Go em `/` e `/playground` (zero etapa de build Node.js) com painel colapsável de Configuração em Runtime (abas com navegação livre, chips clicáveis na barra superior e botão `Apply (N changes)`), tooltips `?` acessíveis, campo **Simulate Client IP (`X-Forwarded-For`)** com preview `curl` ao vivo e termômetro de cota por IP, presets de token em 1 clique, simulador unitário/rajada e stream filtrável de requisições.

---

## Diagramas de Arquitetura e Sequência

### Clean Architecture & Strategy Pattern

As dependências apontam estritamente para dentro (`cmd` -> `internal/infra` -> `internal/business/usecase` -> `internal/business/entity` e `service`), mantendo entidades de domínio e casos de uso isolados de detalhes de HTTP, Redis ou Viper.

```mermaid
flowchart TD
    Client["Cliente HTTP / Playground Web"] --> Router["Roteador Chi + RateLimitMiddleware"]
    Router --> Handlers["Handlers HTTP (Health, APIKey, Protected, Playground)"]
    Handlers --> UseCase["RateLimiterUseCase (internal/business/usecase)"]
    Router --> UseCase

    UseCase --> StoreContract["Interface LimiterStore (internal/business/service)"]
    UseCase --> Entities["Entidades e Decisões (internal/business/entity)"]

    RedisStore["RedisStore (internal/infra/redis)"] -.->|implementa| StoreContract
    InMemoryStore["InMemoryStore (internal/infra/storage)"] -.->|implementa| StoreContract

    RedisStore --> RedisAlgo["windowStrategy: FixedWindow / SlidingWindow (Lua)"]
    InMemoryStore --> MemAlgo["windowStrategy: FixedWindow / SlidingWindow (Lazy)"]

    DI["Container de DI (internal/infra/di)"] --> UseCase
    DI --> RedisStore
    DI --> InMemoryStore
    Config["Config + Redação slog (internal/infra/config)"] --> DI
    App["Ciclo de Vida e Graceful Shutdown (internal/infra/app)"] --> DI
```

### Sequência de Avaliação de Requisição (Precedência de Token + Lua Atômico no Redis)

```mermaid
sequenceDiagram
    autonumber
    participant C as Cliente
    participant M as RateLimitMiddleware
    participant U as RateLimiterUseCase
    participant S as LimiterStore

    C->>M: GET /protected (header opcional API_KEY)
    M->>M: Extrai e canonicaliza IP do cliente
    M->>U: AllowRequest(ctx, ip, token)

    alt ENABLE_TOKEN_LIMITING=true e API_KEY informado
        U->>S: GetConfigByToken(ctx, normalizedToken)
        alt Token ativo
            S-->>U: TokenConfig (sobrepõe política de IP)
        else Token ausente ou expirado
            U->>U: Fallback para política de IP
        end
    else Sem token ou token limiting desabilitado
        U->>U: Seleciona política de IP
    end

    U->>S: AddRequest(ctx, key, windowSec, maxReq, blockSec)
    Note over S: Script Lua Atômico (EVALSHA): cura bloqueios órfãos, checa bloqueio ativo, atualiza janela e bloqueia se exceder limite
    S-->>U: Resultado (count, ttl, blocked, reset)

    alt Falha de armazenamento
        alt FAIL_OPEN=true
            U-->>M: Permitido (log WARN estruturado)
            M-->>C: 200 OK
        else FAIL_OPEN=false
            U-->>M: Erro
            M-->>C: 503 Service Unavailable
        end
    else Bloqueado (429)
        U-->>M: RateLimitDecision(Allowed=false, RetryAfter)
        M-->>C: 429 Too Many Requests + X-RateLimit-* + Retry-After
    else Permitido (200)
        U-->>M: RateLimitDecision(Allowed=true, Remaining, Reset)
        M-->>C: 200 OK + X-RateLimit-*
    end
```

---

## Técnicas de Engenharia e Decisões de Design

### Arquitetura e Go Idiomático
- **Operações Atômicas no Redis via Lua Scripts (`redis.NewScript`):** Substitui múltiplas chamadas sequenciais (`IsBlocked` -> `Incr` -> `TTL` -> `Expire`) por scripts Lua executados atomicamente no servidor Redis via `EVALSHA` ([`fixed_window.lua`](internal/infra/redis/scripts/fixed_window.lua) e [`sliding_window.lua`](internal/infra/redis/scripts/sliding_window.lua)), eliminando *race conditions* sob alta concorrência e curando automaticamente chaves `:blocked` órfãs sem TTL.
- **In-Memory Store sem Goroutine Leak:** Substitui goroutines com `time.Sleep` por timestamps de **expiração preguiçosa (*lazy expiration*)** protegidos por `sync.RWMutex`, evitando vazamento de goroutines em rajadas ou no encerramento.
- **Propagação de Contexto e Decisões Tipadas:** Todas as fronteiras de I/O recebem `context.Context` como primeiro argumento; `AllowRequest` retorna `*entity.RateLimitDecision` tipada em vez de múltiplos retornos posicionais.
- **Canonicalização de IP e Token:** `extractClientIP` normaliza endereços IPv6 via `net.ParseIP(...).String()` para impedir bypass por representações equivalentes; `resolvePolicy` remove espaços e o prefixo opcional `token:` antes da consulta.
- **Limpeza de Janela no `Block()` Explícito:** Ao bloquear uma chave explicitamente, os contadores/logs da janela ativa são limpos em ambos os backends para evitar loops imediatos de rebloqueio quando `time_window > blocked_duration`.
- **Endurecimento HTTP e Graceful Shutdown:**
  - `http.Server` define `ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout` e `IdleTimeout` explícitos.
  - Os assets do Playground embutido aplicam headers rigorosos de segurança (`X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer` e `Content-Security-Policy`); respostas JSON aplicam `X-Content-Type-Options: nosniff`.
  - `POST /api-key` protege a decodificação com `http.MaxBytesReader`, `DisallowUnknownFields()` e rejeição de tokens JSON extras.
  - `app.Start()` utiliza um único `signal.NotifyContext`, força `http.Server.Close()` se `Shutdown(ctx)` expirar e fecha conexões Redis de forma idempotente via `sync.Once`.
- **Logs Estruturados (`log/slog`) e Ocultação de Segredos:** `*slog.Logger` é injetado em todas as camadas; `Config.LogValue()` e `Config.String()` mascaram credenciais da `RedisURL` para evitar vazamento de senhas em logs ou erros de parsing.

---

## Configuração e Variáveis de Ambiente

Copie `.env.example` para `.env` em execuções locais (`cp .env.example .env`). Variáveis de ambiente do sistema sempre têm precedência sobre o `.env`.

| Variável | Padrão | Valores / Formato | Descrição |
| :--- | :--- | :--- | :--- |
| `APP_ENV` | `local` | String (ex.: `local`, `staging`, `production`) | Rótulo de ambiente exibido na UI do Playground |
| `APP_VERSION` | `dev` | String (injetada via `-ldflags` ou env) | Versão da release exibida na UI do Playground |
| `PORT` | `8080` | `1`–`65535` | Porta do servidor HTTP (compatível com PaaS) |
| `STORAGE_TYPE` | `redis` | `redis` \| `memory` | Estratégia de backend de persistência |
| `RATE_LIMIT_ALGORITHM` | `fixed_window` | `fixed_window` \| `sliding_window` | Estratégia do algoritmo de rate limiting |
| `REDIS_URL` | `redis://localhost:6379/0` | `redis://` \| `rediss://` | URL de conexão do Redis (suporta TLS em produção) |
| `RATE_BY_IP_TIME_WINDOW` | `5` | Inteiro positivo (segundos) | Janela de tempo para limitação por IP |
| `RATE_BY_IP_MAX_REQUESTS` | `2` | Inteiro positivo | Máximo de requisições por IP na janela |
| `RATE_BY_IP_BLOCKED_DURATION` | `60` | Inteiro não-negativo (segundos) | Duração do bloqueio após exceder o limite por IP |
| `ENABLE_TOKEN_LIMITING` | `true` | `true` \| `false` | Habilita ou desabilita sobreposição por token `API_KEY` |
| `DEFAULT_TOKEN_TTL` | `40` | Inteiro positivo (segundos) | TTL padrão do token quando `token_ttl` é `0` |
| `FAIL_OPEN` | `false` | `true` \| `false` | `false` retorna `503` em falha de storage; `true` libera tráfego |
| `TRUST_PROXY` | `true` | `true` \| `false` | `true` confia em `X-Forwarded-For` atrás de proxy reverso; `false` usa apenas `RemoteAddr` contra spoofing de IP |
| `HTTP_READ_HEADER_TIMEOUT` | `5s` | Duração Go positiva | Timeout de leitura de headers do servidor HTTP |
| `HTTP_READ_TIMEOUT` | `10s` | Duração Go positiva | Timeout de leitura completa da requisição no servidor HTTP |
| `HTTP_WRITE_TIMEOUT` | `15s` | Duração Go positiva | Timeout de escrita da resposta no servidor HTTP |
| `HTTP_IDLE_TIMEOUT` | `60s` | Duração Go positiva | Timeout de conexões ociosas (*keep-alive*) no servidor HTTP |

> **Runtime vs. Startup:** `RATE_BY_IP_*`, `ENABLE_TOKEN_LIMITING`, `DEFAULT_TOKEN_TTL`, `FAIL_OPEN`, `RATE_LIMIT_ALGORITHM` e `TRUST_PROXY` podem ser alterados ao vivo via `PUT /playground/config` ou pela UI do Playground; `PORT`, `STORAGE_TYPE`, `REDIS_URL` e `HTTP_*_TIMEOUT` são lidos na inicialização.

---

## API HTTP, Headers e Exemplos

A coleção completa de requisições REST Client está em [`API/requests.http`](API/requests.http). Para utilizá-la:
1. Abra [`API/requests.http`](API/requests.http) no VS Code com a extensão **REST Client** (`humao.rest-client`, já pré-instalada no Dev Container).
2. Ajuste `@baseUrl` (padrão `http://localhost:8080`, ou aponte para a URL da Live Demo) e `@apiKey` (após executar a requisição `POST /api-key`).
3. Clique em **`Send Request`** acima de qualquer bloco `###` para disparar a requisição.

### Endpoints

| Método | Rota | Rate Limited | Descrição |
| :--- | :--- | :---: | :--- |
| `GET` | `/` | Não | Playground Visual Embutido (UI) |
| `GET` | `/playground` | Não | Alias para o Playground Visual Embutido |
| `GET` | `/playground/config` | Não | Parâmetros não-sensíveis de runtime para o Playground |
| `PUT` | `/playground/config` | Não | Atualiza em runtime as configurações de rate limit e proxy sem reiniciar |
| `GET` | `/health` | Não | Verificação de saúde (`200 OK`) |
| `GET` | `/ping` | Não | Verificação leve de disponibilidade (`200 OK`) |
| `POST` | `/api-key` | Não | Cria um token de API com política customizada |
| `GET` | `/protected` | **Sim** | Endpoint protegido pelo `RateLimitMiddleware` |

### Headers de Resposta

Respostas avaliadas pelo middleware incluem:
- `X-RateLimit-Limit`: Limite configurado para a política ativa (Token ou IP).
- `X-RateLimit-Remaining`: Requisições restantes na janela atual (`0` quando bloqueado).
- `X-RateLimit-Reset`: Segundos até a expiração da janela ou do bloqueio atual.
- `Retry-After`: Segundos de espera antes de tentar novamente (enviado em `429 Too Many Requests`).

### Exemplos `curl`

```bash
# 1. Criar um token (se token_ttl for 0, usa DEFAULT_TOKEN_TTL)
curl -s -X POST http://localhost:8080/api-key \
  -H "Content-Type: application/json" \
  -d '{
    "time_window": 5,
    "max_requests": 3,
    "blocked_duration": 10,
    "token_ttl": 3600
  }'

# 2. Acessar /protected usando limitação por IP
curl -i http://localhost:8080/protected

# 3. Acessar /protected usando header API_KEY (sobrepõe o limite de IP)
curl -i -H "API_KEY: <token-gerado>" http://localhost:8080/protected

# 4. Consultar ou atualizar a configuração em runtime (sem reiniciar)
curl -s http://localhost:8080/playground/config
curl -s -X PUT http://localhost:8080/playground/config \
  -H "Content-Type: application/json" \
  -d '{
    "rate_limit_algorithm": "sliding_window",
    "fail_open": false,
    "trust_proxy": true,
    "rate_by_ip_time_window": 5,
    "rate_by_ip_max_requests": 4,
    "rate_by_ip_blocked_duration": 30,
    "enable_token_limiting": true,
    "default_token_ttl": 40
  }'
```

**Payload Canônico `429 Too Many Requests`:**

```json
{
  "error": "you have reached the maximum number of requests or actions allowed within a certain time frame"
}
```

**Payload Fail-Closed `503 Service Unavailable` (`FAIL_OPEN=false` em queda do storage):**

```json
{
  "error": "service temporarily unavailable"
}
```

---

## Como Executar o Projeto

### Opção 1: Stack Completa em 1 Comando com Docker Compose (Recomendado)

Sobe o **Redis 7** (com healthcheck `redis-cli ping`) e a **aplicação Go** (container Alpine multi-stage não-root) juntos:

```bash
git clone https://github.com/Berchon/rate-limiter.git
cd rate-limiter
docker compose up --build -d
```

A API e o Playground Visual estarão acessíveis em `http://localhost:8080`. Para derrubar os containers:

```bash
docker compose down
```

### Opção 2: Executar Localmente com Go

Requer **Go 1.26.4** (ou `GOTOOLCHAIN=auto`) e um Redis em execução (ou `STORAGE_TYPE=memory`):

```bash
git clone https://github.com/Berchon/rate-limiter.git
cd rate-limiter
cp .env.example .env
make setup-hooks                 # Opcional: ativa os hooks locais de pre-commit e commit-msg

# Sobe apenas o Redis via Docker (caso use o padrão STORAGE_TYPE=redis)
docker compose up -d redis
make run

# Ou usando backend em memória (sem necessidade de Redis):
STORAGE_TYPE=memory go run ./cmd/webapp
```

---

## Ambiente de Desenvolvimento Reproduzível em 1 Clique (Dev Container)

O repositório conta com uma configuração completa de **Dev Container** em [`.devcontainer/`](.devcontainer/devcontainer.json), permitindo abrir o ambiente pronto em **1 clique** (VS Code Dev Containers ou GitHub Codespaces) sem instalar Go, Redis ou linters na máquina host.

### Como Abrir o Ambiente

- **Opção A — Local (VS Code):**
  1. Instale o **Docker** (Docker Desktop ou Docker Engine + Compose) e o **VS Code** com a extensão **Dev Containers** (`ms-vscode-remote.remote-containers`).
  2. Clone o repositório e abra no VS Code:
     ```bash
     git clone https://github.com/Berchon/rate-limiter.git
     code rate-limiter
     ```
  3. Clique em **"Reopen in Container"** quando o aviso aparecer (ou abra a Paleta de Comandos `Ctrl+Shift+P` e execute **`Dev Containers: Reopen in Container`**).
  4. Aguarde o build inicial — o Redis sobe automaticamente e o `postCreateCommand` configura os Git hooks e baixa os módulos Go.

- **Opção B — Nuvem (GitHub Codespaces, zero instalação local):**
  1. No GitHub, clique em **Code -> Codespaces -> Create codespace on dev** (ou `main`).
  2. Ao carregar, o terminal já estará com Go, Redis, linters e Git hooks configurados.

### Estratégia e Ferramentas Empacotadas
1. **Reuso do Compose:** [`.devcontainer/docker-compose.devcontainer.yml`](.devcontainer/docker-compose.devcontainer.yml) estende o [`docker-compose.yml`](docker-compose.yml) para conectar diretamente à rede do serviço `redis:7-alpine`.
2. **Versões Fixadas ([`.devcontainer/Dockerfile`](.devcontainer/Dockerfile)):**
   - **Go `1.26.4`** (`golang:1.26.4-bookworm`)
   - **Node.js `22` LTS** (`node:22-bookworm-slim`)
   - **`golangci-lint` `v2.15.0`**
   - **`mockery` `v3.9.2`**
   - **`gopls` `v0.21.1`** e **`dlv` `v1.27.2`**
   - **`gh` CLI**, `redis-tools`, `jq`, `gawk`, `make`, `git`
3. **Onboarding Automático (`postCreateCommand`):** Executa `make setup-hooks && go mod download`, instala extensões VS Code (`golang.go`, `humao.rest-client`, `redhat.vscode-yaml`, `ms-azuretools.vscode-docker`), redireciona as portas `8080` e `6379` e habilita `-race` + `golangci-lint` ao salvar.

---

## Estratégia de Testes (Unitários, Integração, JS, Benchmarks e Smoke)

A qualidade é garantida por uma pirâmide de testes em múltiplas camadas com **gates rígidos >= 85% de cobertura** e **`-race`** em todas as suítes Go:

| Camada de Teste | Comando | Escopo e Técnicas | Gate |
| :--- | :--- | :--- | :--- |
| **Testes Unitários Go** | `make test-unit` | *Table-driven tests*, `testify/require` & `assert`, `miniredis/v2` e mocks `mockery v3` `.EXPECT()` em `internal/...` e `cmd/...` (`/mock/` excluído) | `-race -covermode=atomic`, **>= 85%** |
| **Testes de Integração Go** | `make test-integration` | Fluxo ponta a ponta roteador HTTP + middleware + usecase + store real/emulado (`tests/integration/`), rajadas concorrentes com `sync.WaitGroup`, IPv6, fallback de token, `FAIL_OPEN`/`503`, graceful shutdown e assets do playground | `-race -coverpkg=./internal/...`, **>= 85%** |
| **Testes JS do Playground** | `make test-js` | Executor nativo Node.js sem dependências (`node --test`) cobrindo os módulos `api`, `state`, `logic`, `dom`, `runtime_config`, `tooltips` e `thermometer` (`*_test.mjs`) | 100% aprovado (CI + `pre-commit`) |
| **Micro-Benchmarks** | `make bench` | `BenchmarkAllowRequest` (`-benchmem`) comparando `InMemoryStore` vs `RedisStore` (`miniredis` ou `REDIS_BENCH_ADDR`) em `fixed_window` e `sliding_window` (sequencial e paralelo) | Vazão (`ns/op`) e alocações (`B/op`, `allocs/op`) |
| **Scripts de Smoke Test** | `scripts/*.sh` | Scripts Bash para testes sequenciais de IP, rajadas round-robin e cenários mistos de IP/token contra servidor em execução | Validação de status HTTP e headers |

### Comandos Rápidos

```bash
make test-unit          # Testes unitários com -race e gate >= 85%
make test-integration   # Testes de integração com -race e gate >= 85%
make test-js            # Testes JS do Playground (node --test)
make test               # Suíte Go completa com -race
make coverage           # Gera relatório coverage.html
make bench              # Executa micro-benchmarks BenchmarkAllowRequest
```

---

## Ferramentas, Automação, Arquivos YAML e CI/CD

### `Makefile` & Linter
- **[`Makefile`](Makefile):** Padroniza os alvos `build`, `run`, `test`, `test-unit`, `test-integration`, `test-js`, `bench`, `coverage`, `lint`, `mocks`, `setup-hooks`, `docker-up`, `docker-down` e `clean`.
- **[`.golangci.yml`](.golangci.yml):** Configuração do `golangci-lint` v2 habilitando `errcheck`, `govet`, `staticcheck`, `ineffassign`, `unused`, `revive`, `gosec`, `misspell` e formatador `gofmt`.
- **[`.mockery.yaml`](.mockery.yaml):** Configuração centralizada do **Mockery v3** com `template: testify` para gerar mocks tipados com `.EXPECT()` (`NewMockRateLimiterUseCase(t)`).

### Git Hooks Versionados (`.githooks/`)
Ativados localmente via `make setup-hooks` (`git config core.hooksPath .githooks`):
- **[`.githooks/pre-commit`](.githooks/pre-commit):** Bloqueia commits se `gofmt -l .`, `make lint`, `make test-unit`, `make test-integration` ou `make test-js` falharem.
- **[`.githooks/commit-msg`](.githooks/commit-msg):** Exige **Conventional Commits 1.0.0** em inglês (`feat|fix|refactor|test|docs|chore|build|ci`, `<= 72` caracteres, verbo no imperativo em minúsculas, sem ponto final).

### Docker & Containerização
- **[`Dockerfile`](Dockerfile):** Build multi-stage (`golang:1.26.4-alpine` compilando binário estático `CGO_ENABLED=0` com `-trimpath -ldflags="-s -w"` -> `alpine:3.21` rodando com usuário não-root `appuser` e `HEALTHCHECK` embutido).
- **[`docker-compose.yml`](docker-compose.yml):** Orquestra `redis:7-alpine` (com healthcheck e volume persistente) e `app` (`depends_on: service_healthy`).
- **[`.dockerignore`](.dockerignore):** Mantém o contexto de build enxuto ignorando `.git`, relatórios de cobertura, `.env`, binários e scripts locais.

### Workflows GitHub Actions, Branches e Fluxo de CD
- **[`.github/workflows/ci.yml`](.github/workflows/ci.yml):** Executado em `push` e `pull_request` para `dev` e `main`:
  - `lint`: `gofmt`, `golangci-lint` e **checagem de drift de mocks** (`make mocks && git diff --exit-code internal/business/usecase/mock`).
  - `unit-tests`: `make test-unit` + tabela de cobertura publicada no `$GITHUB_STEP_SUMMARY`.
  - `integration-tests`: `make test-integration` + tabela de cobertura publicada no `$GITHUB_STEP_SUMMARY`.
  - `playground-js-tests`: Node 22 + `make test-js`.
  - `docker-build`: Verificação de build Docker Buildx com cache GHA.
- **[`.github/workflows/deploy.yml`](.github/workflows/deploy.yml):** Disparado via `workflow_run` **somente após o `CI` concluir com `success`** em eventos de `push`:
  - Merge na `dev` -> aciona o deploy hook de **Staging no Render** (ambiente `staging`).
  - Merge na `main` -> aciona o deploy hook de **Produção no Render** (ambiente `production`).
- **[`.github/workflows/ghcr.yml`](.github/workflows/ghcr.yml):** Compila e publica imagens Docker multi-arquitetura (`linux/amd64`, `linux/arm64`) no **GitHub Container Registry (`ghcr.io`)** em tags SemVer (`v*`).
- **Modelo de Branches e Repository Rulesets (`dev` e `main`):**
  - Tanto `dev` quanto `main` são protegidas por Rulesets no GitHub contra push direto, *force-push* e deleção, exigindo Pull Requests com os 5 checks do CI verdes (a `main` exige também que a branch esteja atualizada antes do merge).
  - **Ciclo de Entrega:** `feature/*` (a partir da `dev`) -> `PR -> dev` -> CI -> **Deploy automático em Staging** -> promoção de release `PR dev -> main` (com atualização do `CHANGELOG.md`) -> CI -> **Deploy automático em Produção** + tag `vX.Y.Z` (GHCR + GitHub Release).
  - **Back-Merge Obrigatório (`PR main -> dev`):** Imediatamente após todo merge na `main`, um Pull Request `main -> dev` é aberto e mergeado para trazer o commit de merge da `main` de volta à `dev`, mantendo ambas sincronizadas e evitando bloqueios na próxima release.

---

## Solução de Problemas (Troubleshooting)

- **Cold Start no Plano Gratuito do Render:** Serviços gratuitos do Render hibernam após inatividade; a primeira requisição para `/health` ou `/` pode levar alguns segundos até o container acordar.
- **Falhas de Conexão Redis TLS (`rediss://`):** Provedores gerenciados (como Upstash) exigem TLS. Certifique-se de que `REDIS_URL` utilize o esquema `rediss://` (não `redis://`) com credenciais válidas.
- **`503 Service Unavailable` em `/protected`:** Quando `FAIL_OPEN=false` (padrão) e o Redis está inacessível ou mal configurado, o middleware falha fechado (*fail-closed*) com `503`. Verifique os logs de `/health` ou utilize temporariamente `STORAGE_TYPE=memory` / `FAIL_OPEN=true` em testes locais.
- **Limite de IP Compartilhado Inesperado Atrás de Proxy:** Mantenha `TRUST_PROXY=true` atrás de proxies reversos (Render/NGINX) para respeitar `X-Forwarded-For`; defina `TRUST_PROXY=false` quando exposto diretamente a clientes não confiáveis para evitar *spoofing* de IP.

---

## Estrutura do Projeto

```text
.
├── API/requests.http                    # Coleção HTTP para REST Client
├── cmd/webapp/main.go                   # Ponto de entrada da aplicação
├── internal/
│   ├── business/
│   │   ├── entity/                      # Entidades de domínio e RateLimitDecision
│   │   ├── service/                     # Contrato de interface LimiterStore
│   │   └── usecase/                     # RateLimiterUseCase, benchmarks e mocks
│   └── infra/
│       ├── app/                         # Ciclo de vida e graceful shutdown
│       ├── config/                      # Carregamento Viper, validação e redação de segredos
│       ├── di/                          # Container explícito de injeção de dependências
│       ├── http/                        # Servidor, handlers, middleware, rotas e playground embed.FS
│       ├── redis/                       # RedisStore + scripts Lua atômicos
│       └── storage/                     # InMemoryStore com expiração preguiçosa
├── scripts/                             # Scripts shell de smoke test
├── tests/integration/                   # Suíte de testes de integração ponta a ponta
├── .devcontainer/                       # Ambiente Dev Container em 1 clique
├── .githooks/                           # Hooks pre-commit e commit-msg
├── .github/workflows/                   # ci.yml, deploy.yml, ghcr.yml
├── Dockerfile & docker-compose.yml      # Container multi-stage e stack local
├── .golangci.yml & .mockery.yaml        # Configs de linter e geração de mocks
├── Makefile                             # Alvos padronizados de dev e CI
└── CHANGELOG.md                         # Histórico Keep a Changelog + SemVer
```
