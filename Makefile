SHELL := /bin/sh
MAKEFLAGS += --no-print-directory
export GOCACHE := $(CURDIR)/.cache/go-build
export CGO_ENABLED := 1
export GOTOOLCHAIN := local

.PHONY: verify verify-gates verify-quick verify-quick-gates verify-change verify-change-selftest format-check lint vet test quick-go-test build browser browser-quick browser-recheck-gate frontend-test verification-deps health-history console-deps console-build console-test perf-sustained perf-plans

verify:
	go run ./tests/verify

verify-quick:
	go run ./tests/verify -quick

verify-change:
	go run ./tests/verify -change

verify-change-selftest:
	VERIFY_CHANGE_E2E=1 go test -count=1 -timeout 25m ./tests/verify -run '^TestChangeEndToEnd'

# Sustained load evidence (Issue #192). These targets are evidence runs, not
# part of the default verify/verify-quick composition. Leave EXPECT unset for
# the candidate; set EXPECT=degraded for the pre-fix baseline tree.
perf-sustained:
	go run ./tests/latency-experiment -sustained -seed=$${SEED:-10000} -label=$${LABEL:-optimized} $${EXPECT:+-expect=$$EXPECT} $${EVIDENCE:+-evidence=$$EVIDENCE}

perf-plans:
	go run ./tests/latency-experiment -plans -seed=$${SEED:-10000} -label=$${LABEL:-optimized} $${EVIDENCE:+-evidence=$$EVIDENCE}

perf-sql:
	go run ./tests/latency-experiment -sqlprofile -seed=$${SEED:-10000} -label=$${LABEL:-optimized} $${EVIDENCE:+-evidence=$$EVIDENCE}

verify-gates:
	$(MAKE) architecture-check
	go run ./tests/evidence
	go run ./tests/review-history
	$(MAKE) health-history
	$(MAKE) format-check
	$(MAKE) lint
	go mod verify
	$(MAKE) console-build
	$(MAKE) vet
	$(MAKE) frontend-test
	$(MAKE) test
	$(MAKE) build
	go run ./tests/latency-experiment
	$(MAKE) browser

.PHONY: verify-quick-except-relay quick-verifier-test
# Only the change selector pairs the second target with the entire Relay package.
verify-quick-gates verify-quick-except-relay:
	$(MAKE) format-check
	$(MAKE) lint
	go mod verify
	$(MAKE) vet
	$(MAKE) $(if $(filter verify-quick-except-relay,$@),quick-verifier-test,quick-go-test)
	$(MAKE) build
	$(MAKE) frontend-test browser-quick

health-history:
	go run ./tests/health-history

format-check:
	@test -z "$$(gofmt -l cmd internal tests)" || { gofmt -l cmd internal tests; exit 1; }

# The project-owned lint entry. The G112 review receipt did not ship its
# original ESLint entry, so this replaces it with pinned versions and a minimal
# reproducible scope; warnings fail the gate as well.
lint: console-deps
	@node --version
	@./node_modules/.bin/eslint --version
	@node -p "'typescript-eslint ' + require('./node_modules/typescript-eslint/package.json').version"
	@node -p "'eslint-plugin-react-hooks ' + require('./node_modules/eslint-plugin-react-hooks/package.json').version"
	@./node_modules/.bin/eslint --max-warnings 0 web/src/features/speech-design.tsx

# The platform binaries for esbuild and Rollup are optionalDependencies; they
# must be installed, while lifecycle scripts stay disabled. The lock file is
# the stamp's prerequisite so a dependency change forces a fresh install.
.console-deps.stamp: package-lock.json
	npm ci --ignore-scripts --no-audit --no-fund --cache .cache/npm
	@: > .console-deps.stamp

console-deps: .console-deps.stamp

console-build: console-deps
	@node web/scripts/console-build.mjs

# The artifact contract test reads the embedded build output, so a standalone
# `make console-test` must build it first.
console-test: console-build
	go run ./tests/errorcodes
	./node_modules/.bin/tsc --noEmit -p web/tsconfig.json
	./node_modules/.bin/vitest run --config web/vite.config.ts

frontend-test: console-deps console-test
	node --test tests/browser/*.test.mjs

verification-deps: console-deps

# Named smoke cases also run as part of the normal full suite.
QUICK_RELAY_TESTS := TestHealthMethodsHTTP|TestHTTPManagementAndOrdinary|TestConsoleActualHTTPQuotaBillingAndSSE|TestMeteringWindowsActualHTTP|TestRoutingRealHTTPCommittedStreamNeverReplays
.PHONY: quick-relay-test
quick-relay-test:
	go test -race -count=1 -v ./internal/relay -run '^($(QUICK_RELAY_TESTS))$$'

quick-go-test: quick-relay-test
quick-go-test quick-verifier-test:
	go test -race -count=1 ./tests/verify

RELAY_TESTS_affected = ^($(QUICK_RELAY_TESTS)|$(RELAY_CASES))$$$(if $(filter 1,$(RELAY_REPORTS)),|$(RELAY_TESTS_reports))
RELAY_TESTS_backup := ^Test(Backup|HTTPRestartAndBackup|InstallationRecovery|ConsoleClockRecovery|ExplicitUpgradeConservation|LockIsBoundToTheDatabaseFile)
RELAY_TESTS_model-import := ^TestUpstreamModel(sRead|Import)
RELAY_TESTS_reports := ^Test(Console(RequestIDQuery|Summaries|Governance|PeopleScope|ActualHTTPQuotaBillingAndSSE|MigrationConservation|ResourceDimensions)|RoutingSelectionAndEvidence|LatencyRealHTTPMeasurementAgeAndLateConfiguration|Metering(Windows|Terminal)|Embeddings(Ledger|KeyIsolation|FailureAccounting))

.PHONY: verify-relay-module local-go-dir
# Keep temporary logs and Go tool files under this checkout. Some restricted
# shells select a system directory for bare mktemp even with TMPDIR set.
local-go-dir:
	@test ! -L test-results && test ! -L test-results/dev-go || { echo "Expected a local Go scratch directory" >&2; exit 2; }
	@mkdir -p test-results/dev-go

verify-relay-module dev-go-test dev-evidence: export TMPDIR := $(CURDIR)/test-results/dev-go
verify-relay-module dev-go-test dev-evidence: export GOTMPDIR := $(CURDIR)/test-results/dev-go

# Stream -v to the gate while retaining an exact pass list. POSIX sh has
# no portable pipefail on older runners, so also check the Go exit status.
verify-relay-module: local-go-dir
	@pattern='$(RELAY_TESTS_$(MODULE))'; \
	test -n "$$pattern" || { echo "Unknown Relay test module"; exit 2; }; \
	log=$$(mktemp "$(CURDIR)/test-results/dev-go/check.XXXXXXXX") || exit 2; \
	trap 'rm -f "$$log" "$$log.exit"' EXIT; \
	{ go test -race -count=1 -v -timeout=0 ./internal/relay -parallel=4 -run "$$pattern"; \
	  echo "$$?" >"$$log.exit"; } 2>&1 | tee "$$log" || exit 1; \
	read -r result <"$$log.exit" || exit 1; \
	test "$$result" -eq 0 || exit "$$result"; \
	if [ "$(MODULE)" = affected ]; then \
		awk -v cases='$(QUICK_RELAY_TESTS)|$(RELAY_CASES)' '\
			BEGIN { n = split(cases, names, /[|]/) } \
			/^--- PASS: Test/ { passed[$$3] = 1 } \
			END { for (i = 1; i <= n; i++) if (!passed[names[i]]) { print "Relay case did not pass:", names[i]; failed = 1 }; exit failed }' "$$log"; \
	else \
		grep -q '^--- PASS: Test' "$$log" || { echo "No Relay tests passed for the selected module"; exit 1; }; \
	fi

vet: console-build
	go vet ./...

.PHONY: dev-console dev-go-test dev-browser dev-evidence
# The development workspace already has its locked JS dependencies. Refresh
# the embedded assets before Go compiles packages that use go:embed.
dev-console:
	@if test -f node_modules/vite/bin/vite.js && git diff --quiet HEAD -- package.json package-lock.json; then \
		node web/scripts/console-build.mjs; \
	else \
		$(MAKE) console-build; \
	fi

dev-browser: dev-console
	@mkdir -p bin
	go build -buildvcs=false -o bin/model-relay ./cmd/model-relay
	go run ./tests/browser -quick $(if $(BROWSER_RECHECK_WIDTH),-console-width=$(BROWSER_RECHECK_WIDTH))

dev-evidence: local-go-dir
	@go run ./tests/evidence

dev-go-test: local-go-dir
	@test -n "$(PKG)" && test -n "$(RUN)" || { echo 'Usage: make dev-go-test PKG=./path RUN=TestName' >&2; exit 2; }
	@$(MAKE) dev-console
	@log=$$(mktemp "$(CURDIR)/test-results/dev-go/check.XXXXXXXX") || exit 2; \
	trap 'rm -f "$$log"' EXIT; \
	result=0; \
	go test -v -count=1 -timeout=0 -run '$(RUN)' '$(PKG)' >"$$log" 2>&1 || result=$$?; \
	cat "$$log"; \
	test "$$result" -eq 0 || exit "$$result"; \
	grep -q '^--- PASS: Test' "$$log" || { echo "No matching Go test passed" >&2; exit 1; }

test: console-build
	go test -race -count=1 -v ./... -parallel=4

build: console-build
	@mkdir -p bin
	go build -trimpath -o bin/model-relay ./cmd/model-relay

browser: build console-deps
	go run ./tests/browser

.PHONY: browser-focus browser-focus-before
browser-focus-before:
	@node tests/browser/focus-before.mjs

browser-focus: dev-console
	go run ./tests/browser -focus

browser-quick: verification-deps
	go run ./tests/browser -quick

browser-recheck-gate: verification-deps
	go run ./tests/browser -quick -console-width="$(BROWSER_RECHECK_WIDTH)"

.PHONY: architecture-check
architecture-check:
	npm ci --ignore-scripts --no-audit --no-fund --prefix .harness/archcheck
	python3 -I .harness/archcheck/inspect_project.py
