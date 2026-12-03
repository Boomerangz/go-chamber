BIN := bin/go-chamber
GO_TEST := go test -race
FAKE_CLAUDE := bin/fakes/claude
FAKE_CODEX := bin/fakes/codex
FAKE_OPENCODE := bin/fakes/opencode
# The native client's hand-written Swift; generated files are checked by
# internal/tools/swiftwire against the Go types instead.
DESK_SWIFT = $(shell find desk/Sources desk/Tests desk/Package.swift -name '*.swift' ! -name '*.generated.swift')
# With the Command Line Tools alone SwiftPM leaves Swift Testing's macro
# plugin off the compiler's path, so @Test does not expand; pass it.
SWIFT_TESTING_PLUGINS = $(shell dirname "$$(xcrun --find swift)")/../lib/swift/host/plugins/testing

.PHONY: wire-verify all dev build web test test-web test-protocol-tools cover-gate cover-gate-go mutate mutate-go mutate-web lint lint-go lint-web lint-desk test-desk cover-gate-desk desk-app e2e check check-go check-desk check-web check-all web-stamp-verify web-stamp-write clean restart

all: check

web/node_modules: web/package.json
	cd web && npm install && touch node_modules

web: web/node_modules
	cd web && npm run build

build: web
	go build -tags embedweb -o $(BIN) ./cmd/go-chamber

$(FAKE_CLAUDE): testutil/fakeclaude/main.go
	@mkdir -p $(dir $@)
	go build -o $@ ./testutil/fakeclaude

$(FAKE_CODEX): testutil/fakecodex/main.go
	@mkdir -p $(dir $@)
	go build -o $@ ./testutil/fakecodex

$(FAKE_OPENCODE): testutil/fakeopencode/main.go
	@mkdir -p $(dir $@)
	go build -o $@ ./testutil/fakeopencode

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

# -p caps parallel test binaries: agents run suites side by side on one machine.
cover-gate-go:
	$(GO_TEST) -p 4 -coverprofile=coverage.out ./... >/dev/null
	scripts/coverage-gate coverage.out

cover-gate: cover-gate-go test-web

mutate: mutate-go mutate-web

mutate-go:
	scripts/mutation-gate

mutate-web: web/node_modules
	cd web && npm run mutate

lint-go:
	golangci-lint run --concurrency 4 ./...

lint-web: web/node_modules
	cd web && npm run lint && npm run typecheck

lint: lint-go lint-web

e2e: build $(FAKE_CLAUDE) $(FAKE_CODEX) $(FAKE_OPENCODE) e2e/.installed
	cd e2e && npx playwright test

e2e/.installed: e2e/package.json
	cd e2e && npm install && touch .installed

# The web UI is frozen: its lint, unit and browser suites run on demand
# (check-web), and check only verifies the stamp check-web leaves behind.
# Mutation testing is out of check for now: run alongside parallel agents'
# suites it exhausted the machine's memory. `make mutate` still runs it.
check: check-go check-desk web-stamp-verify

check-go: lint-go cover-gate-go test-protocol-tools wire-verify

wire-verify:
	go test ./internal/wire ./internal/tools/swiftwire

# Shipped code keeps Swift 6's data-race checks whole: no opting out of them.
lint-desk:
	swift format lint --strict $(DESK_SWIFT)
	@if grep -rnE '@unchecked Sendable|nonisolated\(unsafe\)' desk/Sources; then \
		echo "desk/Sources must not opt out of concurrency checking"; exit 1; fi

# The scenario tests build go-chamber and the fake CLIs themselves (go build).
test-desk:
	cd desk && swift test -j 4 --enable-code-coverage -Xswiftc -plugin-path -Xswiftc $(SWIFT_TESTING_PLUGINS)

cover-gate-desk: test-desk
	scripts/desk-coverage-gate

check-desk: lint-desk cover-gate-desk

# desk/out/go-chamber.app, a release build signed ad hoc.
desk-app:
	scripts/desk-bundle release

check-web: lint-web test-web e2e
	scripts/web-stamp write

check-all: check-go check-desk check-web

web-stamp-verify:
	scripts/web-stamp verify

web-stamp-write:
	scripts/web-stamp write

# The live instance is the launchd agent ~/Library/LaunchAgents/dev.go-chamber.web.plist running $(BIN).
restart: build
	launchctl kickstart -k gui/$$(id -u)/dev.go-chamber.web

clean:
	rm -rf bin coverage.out web/dist web/coverage web/reports web/.stryker-tmp e2e/test-results e2e/.data
