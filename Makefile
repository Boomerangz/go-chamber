BIN := bin/go-chamber
CLI_BIN := bin/chamber
GO_TEST := go test -race
GO_COVER_PACKAGES := ./internal/...
BROWSER_COVER_PROFILE := $(abspath bin/coverage/browser.out)
FAKE_CLAUDE := bin/fakes/claude
FAKE_CODEX := bin/fakes/codex
FAKE_OPENCODE := bin/fakes/opencode
FAKE_AGY := bin/fakes/agy

.PHONY: all dev build build-cli web test test-web test-protocol-tools go-cover cover-gate mutate mutate-go mutate-web lint e2e browser-cover check clean restart

all: check

web/node_modules: web/package.json
	cd web && npm install && touch node_modules

web: web/node_modules
	cd web && npm run build

build: web
	go build -tags embedweb -o $(BIN) ./cmd/go-chamber

build-cli:
	go build -o $(CLI_BIN) ./cmd/chamber

$(FAKE_CLAUDE): testutil/fakeclaude/main.go
	@mkdir -p $(dir $@)
	go build -o $@ ./testutil/fakeclaude

$(FAKE_CODEX): testutil/fakecodex/main.go
	@mkdir -p $(dir $@)
	go build -o $@ ./testutil/fakecodex

$(FAKE_OPENCODE): testutil/fakeopencode/main.go
	@mkdir -p $(dir $@)
	go build -o $@ ./testutil/fakeopencode

$(FAKE_AGY): testutil/fakeagy/main.go
	@mkdir -p $(dir $@)
	go build -o $@ ./testutil/fakeagy

# Two processes: Go backend on :7777 and Vite with HMR proxying /api to it.
dev: web/node_modules
	@trap 'kill 0' EXIT; go run ./cmd/go-chamber & (cd web && npm run dev) & wait

test:
	$(GO_TEST) ./...

test-web: web/node_modules
	cd web && npm run test:cov

test-protocol-tools:
	PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s scripts/tests
	cd third_party/vt && go test ./...

go-cover:
	$(GO_TEST) -coverpkg=$(GO_COVER_PACKAGES) -coverprofile=coverage.out ./...

cover-gate: go-cover test-web
	$(MAKE) browser-cover
	scripts/coverage-gate coverage.out "$(BROWSER_COVER_PROFILE)"

mutate: mutate-go mutate-web

mutate-go:
	scripts/mutation-gate

mutate-web: web/node_modules
	cd web && npm run mutate

lint: web/node_modules
	golangci-lint run ./...
	cd web && npm run lint && npm run typecheck

e2e: build $(FAKE_CLAUDE) $(FAKE_CODEX) $(FAKE_OPENCODE) $(FAKE_AGY) e2e/.installed
	cd e2e && npx playwright test

browser-cover: web $(FAKE_CLAUDE) $(FAKE_CODEX) $(FAKE_OPENCODE) $(FAKE_AGY) e2e/.installed
	go build -tags embedweb -cover -covermode=atomic -coverpkg=./cmd/go-chamber,$(GO_COVER_PACKAGES) -o $(BIN)-coverage ./cmd/go-chamber
	@mkdir -p "$(dir $(BROWSER_COVER_PROFILE))"
	@set -eu; \
	profile="$(BROWSER_COVER_PROFILE)"; \
	rm -f "$$profile"; \
	counters=$$(mktemp -d "$(dir $(BROWSER_COVER_PROFILE))browser.XXXXXXXX"); \
	trap 'rm -rf "$$counters"' 0; \
	status=0; \
	(cd e2e && GOCOVERDIR="$$counters" GO_CHAMBER_E2E_BINARY="$(abspath $(BIN))-coverage" npx playwright test) || status=$$?; \
	set -- "$$counters"/covcounters.*; \
	if [ -f "$$1" ]; then \
		go tool covdata textfmt -i="$$counters" -o "$$profile"; \
	else \
		echo 'Playwright did not produce Go coverage counters' >&2; \
		exit 1; \
	fi; \
	exit "$$status"

e2e/.installed: e2e/package.json
	cd e2e && npm install && touch .installed

# Mutation testing is out of check for now: run alongside parallel agents'
# suites it exhausted the machine's memory. `make mutate` still runs it.
check: lint test-protocol-tools cover-gate

# The live instance is the launchd agent ~/Library/LaunchAgents/dev.go-chamber.web.plist running $(BIN).
restart: build
	launchctl kickstart -k gui/$$(id -u)/dev.go-chamber.web

clean:
	rm -rf bin coverage.out web/dist web/coverage web/reports web/.stryker-tmp e2e/test-results e2e/.data
