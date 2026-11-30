SHELL := /bin/sh
MAKEFLAGS += --no-print-directory
export GOCACHE := $(CURDIR)/.cache/go-build
export CGO_ENABLED := 1
export GOTOOLCHAIN := local

.PHONY: verify verify-gates verify-quick verify-quick-gates format-check vet test quick-go-test build browser browser-quick browser-recheck-gate frontend-test verification-deps health-history
verify:
	go run ./tests/verify

verify-quick:
	go run ./tests/verify -quick

verify-gates:
	$(MAKE) architecture-check
	go run ./tests/evidence
	go run ./tests/review-history
	$(MAKE) health-history
	$(MAKE) format-check
	go mod verify
	$(MAKE) vet
	$(MAKE) frontend-test
	$(MAKE) test
	$(MAKE) build
	go run ./tests/latency-experiment
	$(MAKE) browser

verify-quick-gates:
	$(MAKE) format-check
	go mod verify
	$(MAKE) vet
	$(MAKE) quick-go-test
	$(MAKE) build
	$(MAKE) frontend-test browser-quick

health-history:
	go run ./tests/health-history

format-check:
	@test -z "$$(gofmt -l cmd internal tests)" || { gofmt -l cmd internal tests; exit 1; }

vet:
	go vet ./...

test:
	go test -race -count=1 -v ./... -parallel=4

# Named smoke cases also run as part of the normal full suite.
QUICK_RELAY_TESTS := TestHealthMethodsHTTP|TestHTTPManagementAndOrdinary|TestConsoleActualHTTPQuotaBillingAndSSE|TestMeteringWindowsActualHTTP|TestRoutingRealHTTPCommittedStreamNeverReplays
quick-go-test:
	go test -race -count=1 -v ./internal/relay -run '^($(QUICK_RELAY_TESTS))$$'
	go test -race -count=1 ./tests/verify

verification-deps:
	npm ci --ignore-scripts --omit=optional --no-audit --no-fund --cache .cache/npm

frontend-test: verification-deps
	node --test tests/browser/*.test.mjs

build:
	@mkdir -p bin
	go build -trimpath -o bin/model-relay ./cmd/model-relay

browser: verification-deps
	go run ./tests/browser

browser-quick: verification-deps
	go run ./tests/browser -quick

browser-recheck-gate: verification-deps
	go run ./tests/browser -quick -console-width="$(BROWSER_RECHECK_WIDTH)"

.PHONY: architecture-check
architecture-check:
	npm ci --ignore-scripts --no-audit --no-fund --prefix .harness/archcheck
	python3 -I .harness/archcheck/inspect_project.py
