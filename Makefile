APP_NAME := rate-limiter
BIN_DIR := bin
BIN_PATH := $(BIN_DIR)/$(APP_NAME)
MAIN_PKG := ./cmd/webapp

UNIT_COV_FILE := coverage-unit.out
INTEGRATION_COV_FILE := coverage-integration.out
TOTAL_COV_FILE := coverage.out
COV_HTML_FILE := coverage.html

# Global coverage gates (generated mocks are excluded from the measurement)
UNIT_MIN_COV ?= 85
INTEGRATION_MIN_COV ?= 85
COV_EXCLUDE := /mock/

GOLANGCI_LINT ?= golangci-lint
NODE ?= node
MOCKERY_VERSION ?= v3.9.2
MOCKERY ?= go run github.com/vektra/mockery/v3@$(MOCKERY_VERSION)

.PHONY: build run test test-unit test-integration test-js bench coverage lint mocks setup-hooks docker-up docker-down clean

build:
	@mkdir -p $(BIN_DIR)
	go build -trimpath -o $(BIN_PATH) $(MAIN_PKG)

run:
	go run $(MAIN_PKG)

test:
	go test -race ./...

bench:
	@echo "Columns: <Benchmark Name>-<GOMAXPROCS (logical CPUs)> | Iterations executed | Avg time per op | Heap bytes allocated per op | Heap allocations per op"
	@echo ""
	go test -run=^$$ -bench=BenchmarkAllowRequest -benchmem ./internal/business/usecase/...

test-unit:
	go test -race -covermode=atomic -coverprofile=$(UNIT_COV_FILE) ./internal/... ./cmd/...
	@grep -v '$(COV_EXCLUDE)' $(UNIT_COV_FILE) > $(UNIT_COV_FILE).tmp && mv $(UNIT_COV_FILE).tmp $(UNIT_COV_FILE)
	@cov=$$(go tool cover -func=$(UNIT_COV_FILE) | awk '/^total:/ {gsub(/%/, "", $$3); print $$3}'); \
	echo "Unit coverage: $${cov:-0}% (minimum: $(UNIT_MIN_COV)%)"; \
	awk -v cov="$${cov:-0}" -v min="$(UNIT_MIN_COV)" 'BEGIN { if (cov + 0 < min + 0) { printf "FAIL: unit coverage %.2f%% is below minimum %.2f%%\n", cov, min; exit 1 } }'

test-integration:
	go test -race -covermode=atomic -coverpkg=./internal/... -coverprofile=$(INTEGRATION_COV_FILE) ./tests/integration/...
	@grep -v '$(COV_EXCLUDE)' $(INTEGRATION_COV_FILE) > $(INTEGRATION_COV_FILE).tmp && mv $(INTEGRATION_COV_FILE).tmp $(INTEGRATION_COV_FILE)
	@cov=$$(go tool cover -func=$(INTEGRATION_COV_FILE) | awk '/^total:/ {gsub(/%/, "", $$3); print $$3}'); \
	echo "Integration coverage: $${cov:-0}% (minimum: $(INTEGRATION_MIN_COV)%)"; \
	awk -v cov="$${cov:-0}" -v min="$(INTEGRATION_MIN_COV)" 'BEGIN { if (cov + 0 < min + 0) { printf "FAIL: integration coverage %.2f%% is below minimum %.2f%%\n", cov, min; exit 1 } }'

test-js:
	@command -v $(NODE) >/dev/null 2>&1 || { echo "Error: node not found in PATH"; exit 1; }
	$(NODE) --test ./internal/infra/http/playground/*_test.mjs

coverage:
	go test -race -covermode=atomic -coverpkg=./internal/... -coverprofile=$(TOTAL_COV_FILE) ./...
	@grep -v '$(COV_EXCLUDE)' $(TOTAL_COV_FILE) > $(TOTAL_COV_FILE).tmp && mv $(TOTAL_COV_FILE).tmp $(TOTAL_COV_FILE)
	go tool cover -html=$(TOTAL_COV_FILE) -o $(COV_HTML_FILE)
	@go tool cover -func=$(TOTAL_COV_FILE) | tail -n 1

lint:
	@command -v $(GOLANGCI_LINT) >/dev/null 2>&1 || { echo "Error: golangci-lint not found in PATH"; exit 1; }
	$(GOLANGCI_LINT) run ./...

mocks:
	$(MOCKERY)

setup-hooks:
	git config core.hooksPath .githooks
	@if [ -d .githooks ]; then chmod +x .githooks/* 2>/dev/null || true; fi
	@echo "Git hooks configured to use .githooks"

docker-up:
	docker compose up --build -d

docker-down:
	docker compose down

clean:
	rm -rf $(BIN_DIR) $(UNIT_COV_FILE) $(INTEGRATION_COV_FILE) $(TOTAL_COV_FILE) $(COV_HTML_FILE) coverage*.tmp
