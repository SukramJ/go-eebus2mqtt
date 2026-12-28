# SPDX-License-Identifier: MIT
# Copyright (C) 2026 The go-eebus2mqtt Authors.
#
# go-eebus2mqtt — developer Makefile
#
# Tabs are required by GNU make. The shell settings below pin sane
# behaviour so a failing recipe step actually aborts the target
# instead of silently moving on.

SHELL := /usr/bin/env bash
.SHELLFLAGS := -euo pipefail -c
.DEFAULT_GOAL := help

GO            ?= go
GOFUMPT       ?= gofumpt
GOIMPORTS     ?= goimports
GOLANGCI_LINT ?= golangci-lint
GOVULNCHECK   ?= govulncheck
GOLICENSES    ?= go-licenses
DOCKER        ?= docker

export CGO_ENABLED := 0

BIN_DIR  := bin
MODULE   := github.com/SukramJ/go-eebus2mqtt
PKG_VER  := $(MODULE)/internal/version

VERSION    ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT     ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)

LDFLAGS := -s -w \
	-X $(PKG_VER).Version=$(VERSION) \
	-X $(PKG_VER).Commit=$(COMMIT) \
	-X $(PKG_VER).BuildDate=$(BUILD_DATE)

GO_BUILD_FLAGS := -trimpath -ldflags="$(LDFLAGS)"

DOCKER_IMAGE ?= go-eebus2mqtt
DOCKER_TAG   ?= $(VERSION)

DIST_DIR         := dist
RELEASE_TARGETS  ?= linux/amd64 linux/arm64 darwin/arm64
# Pulled from internal/version/version.go's default — the contract is
# that bumping the source default and adding a changelog.md entry
# happen in the same commit, so this is the canonical "what release am
# I packaging" answer. Override via `make release RELEASE_VERSION=...`
# for ad-hoc dry runs.
RELEASE_VERSION  ?= $(shell awk -F'"' '/^[[:space:]]*Version = /{print $$2; exit}' internal/version/version.go)
RELEASE_PAYLOAD  := README.md LICENSE THIRD-PARTY-NOTICES.md licenses changelog.md

.PHONY: help
help: ## show this help
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z_-]+:.*## / {printf "  \033[36m%-14s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

# Tool versions, pinned to match .github/workflows/ci.yml. A local gate is
# only usable if it reports what CI reports, so the two lists must be bumped
# together — raise both, run `make check`, and fix or justify whatever the
# new release finds in the same change.
#
# gofumpt is the sharpest case: it is a formatter, so an upstream release
# rewraps untouched code. On @latest that turns CI red on a diff that did
# not cause it, and leaves a developer's clean local run meaningless.
#
# golangci-lint is pinned for the same reason even though CI does not run
# it yet: `make lint` is the gate developers actually feel.
#
# goimports stays on @latest: no gate runs the installed command. `make lint`
# checks the imports with the goimports built into golangci-lint.
GOFUMPT_VERSION       ?= v0.12.0
GOLANGCI_LINT_VERSION ?= v2.16.0
GOVULNCHECK_VERSION   ?= v1.11.0
GOLICENSES_VERSION    ?= v1.6.0

.PHONY: setup
setup: hooks ## install developer tooling (gofumpt, goimports, golangci-lint, govulncheck, go-licenses) + git hooks
	$(GO) install mvdan.cc/gofumpt@$(GOFUMPT_VERSION)
	$(GO) install golang.org/x/tools/cmd/goimports@latest
	$(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
	$(GO) install golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION)
	$(GO) install github.com/google/go-licenses@$(GOLICENSES_VERSION)

.PHONY: hooks
hooks: ## point git at the tracked hooks in .githooks/ (blocks direct commits on main)
	@git config core.hooksPath .githooks
	@echo "git core.hooksPath -> .githooks (direct commits on main/master are now blocked)"

.PHONY: build
build: build-daemon ## build the binaries into bin/

.PHONY: build-daemon
build-daemon: ## build the eebus2mqtt daemon
	@mkdir -p $(BIN_DIR)
	$(GO) build $(GO_BUILD_FLAGS) -o $(BIN_DIR)/eebus2mqtt ./cmd/eebus2mqtt

.PHONY: install
install: ## go install the binaries to $(go env GOPATH)/bin
	$(GO) install $(GO_BUILD_FLAGS) ./cmd/eebus2mqtt

.PHONY: test
test: ## run the full test suite with race detector, then the tests it skips and the conformance gate
	CGO_ENABLED=1 $(GO) test -race -count=1 -timeout=300s $$($(GO) list ./... | grep -v /internal/conformance)
	$(GO) test -count=1 -timeout=300s ./internal/eebus/... ./internal/coordinator/...
	$(GO) test -count=1 -timeout=600s ./internal/conformance/

# go test takes one fuzz target per call, hence the loop.
FUZZTIME ?= 10s

.PHONY: fuzz
fuzz: ## run every fuzz target for FUZZTIME (default 10s) each
	@$(GO) test -list '^Fuzz' ./... | awk '/^Fuzz/ {n[++i] = $$1} /^ok/ {for (; i > 0; i--) print $$2, n[i]}' | \
	while read -r pkg name; do \
	  echo "== $$pkg $$name"; \
	  $(GO) test -run '^$$' -fuzz "^$$name\$$" -fuzztime $(FUZZTIME) "$$pkg" </dev/null; \
	done

# The whole chain in containers: control box simulator, bridge, mosquitto,
# evcc (test/e2e). Needs Docker; about five minutes, two of them the
# heartbeat timeout. Not part of `make check`.
E2E_COMPOSE := $(DOCKER) compose -f test/e2e/compose.yaml --profile ui

.PHONY: e2e
e2e: ## run the end-to-end check in containers (needs Docker, about 5 minutes)
	$(E2E_COMPOSE) build bridge controlbox
	EEBUS_E2E_COMPOSE=run $(GO) test -count=1 -v -timeout=20m -run '^TestChain$$' ./test/e2e/

.PHONY: e2e-addon
e2e-addon: ## run the add-on's image with a stand-in for the Supervisor (needs Docker, about 1 minute)
	EEBUS_E2E_COMPOSE=addon $(GO) test -count=1 -v -timeout=15m -run '^TestAddon$$' ./test/e2e/

.PHONY: e2e-up
e2e-up: ## start the paired end-to-end set-up and leave it running (docs/rehearsal.md)
	$(E2E_COMPOSE) build
	EEBUS_E2E_COMPOSE=up $(GO) test -count=1 -v -timeout=10m -run '^TestUp$$' ./test/e2e/
	$(E2E_COMPOSE) up --detach --no-recreate controlbox-ui
	@echo "control box http://localhost:7081  bridge http://localhost:18080 (e2e/e2e)  evcc http://localhost:17070, relay :17071  broker localhost:11883"

.PHONY: e2e-down
e2e-down: ## stop the end-to-end set-up and remove its containers
	$(E2E_COMPOSE) down --volumes

.PHONY: test-cover
test-cover: ## run tests + coverage report
	CGO_ENABLED=1 $(GO) test -race -count=1 -covermode=atomic -coverprofile=coverage.out ./...
	$(GO) tool cover -func=coverage.out | tail -20

.PHONY: vet
vet: ## run go vet
	$(GO) vet ./...

.PHONY: fmt
fmt: ## format with gofumpt + goimports (writes in place)
	$(GOFUMPT) -w .
	$(GOIMPORTS) -w -local $(MODULE) .

.PHONY: fmt-check
fmt-check: ## fail when sources are not gofumpt-clean
	@diff=$$($(GOFUMPT) -l .); \
	if [ -n "$$diff" ]; then \
	  echo "gofumpt would rewrite:"; echo "$$diff"; exit 1; \
	fi

.PHONY: lint
lint: ## run golangci-lint
	$(GOLANGCI_LINT) run ./...

.PHONY: vuln
vuln: ## scan dependencies + reachable code for known vulnerabilities (govulncheck)
	$(GOVULNCHECK) ./...

.PHONY: licenses
licenses: ## fail on copyleft dependency licenses (GPL/AGPL/LGPL forbidden; MPL = reciprocal)
	# --ignore excludes this repo's own module (self-detection false positive); third-party deps are still scanned.
	$(GOLICENSES) check ./... --disallowed_types=forbidden,restricted,reciprocal --ignore $(MODULE)

.PHONY: tidy
tidy: ## sync go.mod / go.sum
	$(GO) mod tidy

.PHONY: check
check: vet fmt-check lint test ## the local gate (run it before you push)

.PHONY: run
run: build-daemon ## run the daemon in debug mode
	$(BIN_DIR)/eebus2mqtt --debug

.PHONY: clean
clean: ## remove build artefacts
	rm -rf $(BIN_DIR) $(DIST_DIR) coverage.out

.PHONY: version-check
version-check: ## fail when RELEASE_VERSION (internal/version), addon/config.yaml and changelog.md disagree
	@v=$(RELEASE_VERSION); a=$$(awk -F'"' '/^version:/{print $$2; exit}' addon/config.yaml); \
	test "$$v" = "$$a" || { echo "version $$v, addon/config.yaml $$a"; exit 1; }; \
	awk -v v="$$v" 'index($$0, "# Version " v " ") == 1 { f = 1 } END { exit !f }' changelog.md \
	  || { echo "changelog.md has no '# Version $$v' section"; exit 1; }; \
	echo "version $$v: addon/config.yaml and changelog.md agree"

.PHONY: release
release: version-check ## stage cross-compiled release archives + notes into dist/ (no upload)
	@rm -rf $(DIST_DIR)
	@mkdir -p $(DIST_DIR)
	@echo "release version: $(RELEASE_VERSION)"
	@version="$(RELEASE_VERSION)"; \
	commit="$$(git rev-parse --short HEAD 2>/dev/null || echo none)"; \
	build_date="$$(date -u +%Y-%m-%dT%H:%M:%SZ)"; \
	ldflags="-s -w \
	  -X $(PKG_VER).Version=$$version \
	  -X $(PKG_VER).Commit=$$commit \
	  -X $(PKG_VER).BuildDate=$$build_date"; \
	for tgt in $(RELEASE_TARGETS); do \
	  goos=$${tgt%/*}; goarch=$${tgt#*/}; \
	  stage="$(DIST_DIR)/go-eebus2mqtt-$$version-$$goos-$$goarch"; \
	  mkdir -p "$$stage"; \
	  echo "==> $$goos/$$goarch -> $$stage"; \
	  GOOS=$$goos GOARCH=$$goarch $(GO) build -trimpath -ldflags="$$ldflags" \
	    -o "$$stage/eebus2mqtt" ./cmd/eebus2mqtt; \
	  cp -R $(RELEASE_PAYLOAD) "$$stage/"; \
	  ( cd $(DIST_DIR) && tar -czf "$$(basename $$stage).tar.gz" "$$(basename $$stage)" ); \
	  rm -rf "$$stage"; \
	done
	@cd $(DIST_DIR) && shasum -a 256 *.tar.gz > SHA256SUMS
	@$(MAKE) --no-print-directory release-notes
	@echo ""
	@ls -lh $(DIST_DIR)

.PHONY: release-notes
release-notes: ## extract the changelog.md section for $(RELEASE_VERSION) into dist/RELEASE_NOTES.md
	@mkdir -p $(DIST_DIR)
	@script/extract-release-notes.sh $(RELEASE_VERSION) > $(DIST_DIR)/RELEASE_NOTES.md
	@echo "--- $(DIST_DIR)/RELEASE_NOTES.md (first 20 lines) ---"
	@head -20 $(DIST_DIR)/RELEASE_NOTES.md

.PHONY: docker
docker: ## build a tagged container image
	$(DOCKER) build \
	  --build-arg VERSION=$(VERSION) \
	  --build-arg COMMIT=$(COMMIT) \
	  --build-arg BUILD_DATE=$(BUILD_DATE) \
	  -t $(DOCKER_IMAGE):$(DOCKER_TAG) \
	  -t $(DOCKER_IMAGE):latest .

.PHONY: version
version: ## print the resolved build metadata
	@echo "VERSION    = $(VERSION)"
	@echo "COMMIT     = $(COMMIT)"
	@echo "BUILD_DATE = $(BUILD_DATE)"
