# Shortcuts for running and working on Hive Deck. `make` alone lists them.
# Options for the office go in ARGS: make start ARGS="--port 4700 --no-open"

SHELL := /bin/bash
PNPM ?= pnpm
ARGS ?=
IMAGE ?= agent-office

.DEFAULT_GOAL := help
.PHONY: help setup install start dev build typecheck test check doctor clean docker build-go go-binary desktop desktop-release check-go contract release

help: ## List the commands
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z_-]+:.*## / {printf "  \033[1mmake %-10s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

setup: ## First time: check Node.js and Go, get pnpm, check git/gh/agent CLIs, install and build
	@bash scripts/setup.sh

install: ## Install dependencies from pnpm-lock.yaml (also builds)
	$(PNPM) install --frozen-lockfile

start: ## Start the office (make start ARGS="--port 4700")
	$(PNPM) start $(ARGS)

dev: ## Vite with hot reload on :5173 and the office on :4600 (password: dev; restart it after a Go change)
	$(PNPM) dev

build: ## Build the client and the office (dist/go/agent-office, the client built in)
	$(PNPM) run build

typecheck: ## Type-check the server and the client
	$(PNPM) run typecheck

test: ## Run the tests
	$(PNPM) test

check: ## Everything a change has to pass: typecheck, tests, build and the Go checks (agents' hooks remember a pass)
	@node scripts/agent-gate.mjs check

doctor: ## Show the versions of everything the office uses
	@for tool in node pnpm go git gh claude codex agy; do \
	  printf '  %-8s %s\n' "$$tool" "$$($$tool --version 2>/dev/null | head -1 || true)"; \
	done

clean: ## Remove the build output (dist/)
	rm -rf dist

# The office is one Go binary with the client built in (docs/go-port.md). It needs Go 1.26.
GO ?= go
GO_BIN ?= dist/go/agent-office
GO_PKGS := ./cmd/... ./internal/...
GO_VERSION := $(shell node -p "require('./package.json').version" 2>/dev/null || echo dev)

build-go: build ## The same as make build (the self-upgrade runs this)

go-binary: ## Just the office binary, around the client already in dist/public (make build runs it)
	@test -f dist/public/index.html || { echo 'no client in dist/public: run make build'; exit 1; }
	find internal/web/public -mindepth 1 ! -name README.md ! -name .gitignore -delete
	cp -R dist/public/. internal/web/public/
	$(GO) build -trimpath -ldflags "-s -w -X github.com/kritnambutt/hive-deck/internal/version.Version=$(GO_VERSION)" -o $(GO_BIN) ./cmd/agent-office

# What a release carries: Hive Deck CLI (the office without the app window, for servers, SSH and CI)
# for each of these, a hive-deck-cli-<os>-<arch>.tar.gz each (install.sh picks one).
# On Windows the office only comes inside the desktop app (make desktop-release).
RELEASE_TARGETS ?= darwin/arm64 darwin/amd64 linux/amd64 linux/arm64

release: build ## The Hive Deck CLI tarballs in dist/release (CI runs this for a v* tag)
	@mkdir -p dist/release
	@for t in $(RELEASE_TARGETS); do \
		os=$${t%/*}; arch=$${t#*/}; dir=dist/release/hive-deck-cli-$$os-$$arch; mkdir -p $$dir; \
		echo "  $$os/$$arch"; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch $(GO) build -trimpath -ldflags "-s -w -X github.com/kritnambutt/hive-deck/internal/version.Version=$(GO_VERSION)" -o $$dir/agent-office ./cmd/agent-office || exit 1; \
		cp LICENSE $$dir/ && tar -czf $$dir.tar.gz -C $$dir agent-office LICENSE || exit 1; \
	done
	@cd dist/release && sha256sum hive-deck-cli-*.tar.gz > SHA256SUMS

desktop: build-go ## Build the desktop app (Wails) into dist/go/hive-deck-desktop, beside the office it starts
	cd desktop && $(GO) vet ./ && $(GO) test ./ && $(GO) build -trimpath -ldflags "-s -w -X github.com/kritnambutt/hive-deck/internal/version.Version=$(GO_VERSION)" -o ../dist/go/hive-deck-desktop .

DESKTOP_OS ?= $(shell $(GO) env GOOS)
DESKTOP_ARCH ?= $(shell $(GO) env GOARCH)

desktop-release: build-go ## The desktop app as a release carries it, office built in, in dist/release (DESKTOP_OS=windows cross-builds)
	@office=dist/go/agent-office; \
	if [ "$(DESKTOP_OS)/$(DESKTOP_ARCH)" != "$$($(GO) env GOOS)/$$($(GO) env GOARCH)" ]; then \
		office=dist/go/agent-office-$(DESKTOP_OS)-$(DESKTOP_ARCH); \
		CGO_ENABLED=0 GOOS=$(DESKTOP_OS) GOARCH=$(DESKTOP_ARCH) $(GO) build -trimpath -ldflags "-s -w -X github.com/kritnambutt/hive-deck/internal/version.Version=$(GO_VERSION)" -o $$office ./cmd/agent-office || exit 1; \
	fi; \
	bash scripts/desktop-release.sh $(DESKTOP_OS) $(DESKTOP_ARCH) $$office

check-go: ## What a Go change has to pass: gofmt, go vet and the Go tests
	@test -z "$$(gofmt -l cmd internal)" || { gofmt -l cmd internal; echo 'run gofmt -w cmd internal'; exit 1; }
	$(GO) vet $(GO_PKGS)
	$(GO) test $(GO_PKGS)

contract: ## Play the contract scenarios on the office (dist/go/agent-office) and compare them with the fixtures
	node --import tsx tests/contract/run.ts

docker: ## Build the container image the cloud deploys use (IMAGE=agent-office)
	docker build -f deploy/container/Dockerfile -t $(IMAGE) .
