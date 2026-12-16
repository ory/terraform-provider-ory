# Terraform Provider Ory
# ======================
#
# Development and testing Makefile
#
# Required environment variables for acceptance tests:
#   ORY_WORKSPACE_API_KEY - Workspace API key
#   ORY_WORKSPACE_ID      - Workspace ID
#
# Optional environment variables:
#   ORY_CONSOLE_API_URL   - Console API URL (default: https://api.console.ory.com)
#   ORY_PROJECT_API_URL   - Project API URL template (default: https://%s.projects.oryapis.com)

SHELL := /bin/bash -o pipefail
BINARY_NAME := terraform-provider-ory
INSTALL_DIR := ~/.terraform.d/plugins/registry.terraform.io/ory/ory/0.0.1/$(shell go env GOOS)_$(shell go env GOARCH)

# Platform detection for tool downloads
OS := $(shell uname -s | tr '[:upper:]' '[:lower:]')
ARCH := $(shell uname -m)
ifeq ($(ARCH),x86_64)
	ARCH := amd64
endif
ifeq ($(ARCH),aarch64)
	ARCH := arm64
endif

.PHONY: help
help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "\033[36m%-20s\033[0m %s\n", $$1, $$2}'

# ==============================================================================
# DEPENDENCIES
# ==============================================================================

.PHONY: deps
deps: ## Install all dependencies (Go modules, tools)
	go mod download
	@command -v golangci-lint >/dev/null 2>&1 || { echo "Installing golangci-lint..."; go install github.com/golangci/golangci-lint/cmd/golangci-lint@latest; }

.PHONY: deps-ci
deps-ci: ## Install dependencies for CI environment
	go mod download

# Ory CLI for dependency management
.bin/ory:
	@mkdir -p .bin
	@curl --retry 7 --retry-connrefused -sSfL https://raw.githubusercontent.com/ory/meta/master/install.sh | bash -s -- -d -b .bin ory v0.3.4
	@touch -a -m .bin/ory

# ==============================================================================
# BUILD
# ==============================================================================

.PHONY: build
build: ## Build the provider binary
	go build -o $(BINARY_NAME)

.PHONY: install
install: build ## Install provider to local Terraform plugins directory
	mkdir -p $(INSTALL_DIR)
	cp $(BINARY_NAME) $(INSTALL_DIR)/

.PHONY: clean
clean: ## Remove build artifacts
	rm -f $(BINARY_NAME)

# ==============================================================================
# CODE QUALITY
# ==============================================================================

# Code quality tool binaries
.bin/golangci-lint: .deps/golangci-lint.yaml .bin/ory
	@VERSION=$$(.bin/ory dev ci deps url -o $(OS) -a $(ARCH) -c .deps/golangci-lint.yaml); \
	V=$${VERSION#v}; \
	TARBALL=golangci-lint-$${V}-$(OS)-$(ARCH).tar.gz; \
	BASE=https://github.com/golangci/golangci-lint/releases/download/v$${V}; \
	echo "Installing golangci-lint v$${V}..."; \
	mkdir -p .bin; \
	TMP=$$(mktemp -d); \
	curl -sSfL "$${BASE}/$${TARBALL}" -o "$${TMP}/$${TARBALL}"; \
	curl -sSfL "$${BASE}/golangci-lint-$${V}-checksums.txt" -o "$${TMP}/checksums.txt"; \
	WANT=$$(awk -v f="$${TARBALL}" '$$2 == f {print $$1}' "$${TMP}/checksums.txt"); \
	GOT=$$(shasum -a 256 "$${TMP}/$${TARBALL}" | awk '{print $$1}'); \
	if [ "$${WANT}" != "$${GOT}" ]; then echo "checksum mismatch: want $${WANT} got $${GOT}"; exit 1; fi; \
	tar -xzf "$${TMP}/$${TARBALL}" -C "$${TMP}"; \
	cp "$${TMP}/golangci-lint-$${V}-$(OS)-$(ARCH)/golangci-lint" .bin/golangci-lint; \
	chmod +x .bin/golangci-lint; \
	rm -rf "$${TMP}"

.bin/tfplugindocs: .deps/tfplugindocs.yaml .bin/ory
	@mkdir -p .bin
	@URL=$$(.bin/ory dev ci deps url -o $(OS) -a $(ARCH) -c .deps/tfplugindocs.yaml); \
	echo "Downloading tfplugindocs from $${URL}..."; \
	curl -sSfL "$${URL}" -o /tmp/tfplugindocs.zip; \
	unzip -q -o /tmp/tfplugindocs.zip -d .bin tfplugindocs; \
	rm /tmp/tfplugindocs.zip; \
	chmod +x .bin/tfplugindocs

.bin/go-licenses: .deps/go-licenses.yaml .bin/ory
	@VERSION=$$(.bin/ory dev ci deps url -o $(OS) -a $(ARCH) -c .deps/go-licenses.yaml); \
	echo "Installing go-licenses $${VERSION}..."; \
	GOBIN=$(PWD)/.bin go install github.com/google/go-licenses/v2@$${VERSION}

# OpenAPI spec for the project_config codegen. The version is pinned in
# .deps/ory-openapi-spec.yaml (Renovate bumps it) and downloaded from ory/sdk,
# which receives every published spec even when the SDK publish job that
# produces github.com/ory/client-go stalls. SPEC_VERSION=vX.Y.Z overrides the
# pin, and SPEC_VERSION=latest resolves the newest published version.
SPEC_FILE := ./internal/codegen/openapi.json
SPEC_VERSION ?= $(shell sed -n 's/^version: *//p' .deps/ory-openapi-spec.yaml)
SPEC_OUT ?= $(SPEC_FILE)
SPEC_BASE_URL := https://raw.githubusercontent.com/ory/sdk/master/spec/client

.PHONY: generate
generate: ## Generate code from mappings.yaml (auto-uses the OpenAPI spec if present for governs-based validation)
	@SPEC_FLAG=""; \
	if [ -f $(SPEC_FILE) ]; then \
		SPEC_FLAG="-spec $(SPEC_FILE)"; \
		echo "Using OpenAPI spec for governs-based path validation..."; \
	fi; \
	go run ./internal/codegen/cmd/generate/ -mappings ./internal/codegen/mappings.yaml $$SPEC_FLAG -out ./internal/resources/projectconfig/

.PHONY: download-spec
download-spec: ## Download the OpenAPI spec pinned in .deps/ory-openapi-spec.yaml from ory/sdk (SPEC_VERSION=vX.Y.Z or latest, SPEC_OUT=path)
	@VERSION="$(SPEC_VERSION)"; \
	if [ "$$VERSION" = "latest" ]; then \
		VERSION=$$(curl -sSfL "$(SPEC_BASE_URL)/latest" | tr -d '[:space:]'); \
	fi; \
	if [ -z "$$VERSION" ]; then echo "could not determine the OpenAPI spec version"; exit 1; fi; \
	echo "Downloading OpenAPI spec ory/sdk spec/client/$$VERSION.json to $(SPEC_OUT)..."; \
	curl -sSfL "$(SPEC_BASE_URL)/$$VERSION.json" -o "$(SPEC_OUT)"

.PHONY: discover
discover: download-spec ## Discover new unmapped properties from the OpenAPI spec and output YAML entries
	go run ./internal/codegen/cmd/generate/ -mappings ./internal/codegen/mappings.yaml -spec $(SPEC_FILE) -discover

.PHONY: probe
probe: download-spec ## Probe attributes against the live console API (ATTRS=a,b; needs ORY_WORKSPACE_API_KEY + ORY_WORKSPACE_ID or ORY_PROBE_PROJECT_ID)
	@if [ -z "$(ATTRS)" ]; then echo "usage: make probe ATTRS=attr_one,attr_two"; exit 1; fi
	go run ./internal/codegen/cmd/generate/ -mappings ./internal/codegen/mappings.yaml -spec $(SPEC_FILE) -probe-attributes "$(ATTRS)"

.PHONY: check-coverage
check-coverage: download-spec ## Check that all spec properties are mapped (fails if unmapped properties found)
	@TMPDIR=$$(mktemp -d) && \
	go run ./internal/codegen/cmd/generate/ -mappings ./internal/codegen/mappings.yaml -spec $(SPEC_FILE) -strict -out "$$TMPDIR" && \
	rm -rf "$$TMPDIR"

.PHONY: format
format: .bin/tfplugindocs .bin/golangci-lint ## Format all code (Go, Terraform, modules, docs, lint fixes)
	go fmt ./...
	gofmt -s -w .
	terraform fmt -recursive examples/
	go mod tidy
	.bin/tfplugindocs generate --provider-name ory
	.bin/golangci-lint run --fix ./...

.PHONY: lint
lint: .bin/golangci-lint ## Run Go linter (without fixes)
	.bin/golangci-lint run ./...

.PHONY: lint-actions
lint-actions: ## Lint GitHub Actions workflow files (requires actionlint: brew install actionlint)
	actionlint

.PHONY: licenses
licenses: .bin/go-licenses ## Check dependency licenses
	@# go-licenses has known issues with Go 1.25+ stdlib packages (github.com/google/go-licenses/issues/128)
	@# Suppress stderr noise about stdlib, but fail if disallowed licenses are found (exit code 3)
	@.bin/go-licenses check ./... --disallowed_types=forbidden,restricted 2>/dev/null; \
	EXIT_CODE=$$?; \
	if [ $$EXIT_CODE -eq 3 ]; then \
		echo "ERROR: Disallowed licenses found!"; \
		.bin/go-licenses check ./... --disallowed_types=forbidden,restricted; \
		exit 1; \
	fi; \
	echo "License check passed"

# ==============================================================================
# TESTING
# ==============================================================================

.PHONY: test
test: ## Run unit tests (no API calls)
	go test -v -cover ./...

.PHONY: test-short
test-short: ## Run unit tests in short mode
	go test -v -short ./...

# Source .env file if it exists (for local acceptance tests).
# Copy .env.example to .env and fill in your credentials.
ifneq (,$(wildcard .env))
include .env
export
endif

.PHONY: test-acc
test-acc: env-check ## Run acceptance tests
	@echo "Running acceptance tests..."
	TF_ACC=1 go test -tags acceptance -p 1 -v -timeout 30m ./...

.PHONY: test-acc-verbose
test-acc-verbose: env-check ## Run acceptance tests with debug logging
	@echo "Running acceptance tests with debug logging..."
	TF_ACC=1 TF_LOG=DEBUG go test -tags acceptance -p 1 -v -timeout 30m ./...

.PHONY: test-acc-keto
test-acc-keto: env-check ## Run only keto/relationship tests
	@echo "Running relationship/keto tests..."
	TF_ACC=1 ORY_KETO_TESTS_ENABLED=true go test -tags acceptance -p 1 -v -timeout 30m ./internal/resources/relationship/...

.PHONY: test-acc-all
test-acc-all: env-check ## Run all acceptance tests including optional ones
	@echo "Running all acceptance tests with all features enabled..."
	TF_ACC=1 \
		ORY_KETO_TESTS_ENABLED=true \
		ORY_B2B_ENABLED=true \
		ORY_SOCIAL_PROVIDER_TESTS_ENABLED=true \
		ORY_SCHEMA_TESTS_ENABLED=true \
		ORY_EVENT_STREAM_TESTS_ENABLED=true \
		go test -tags acceptance -p 1 -v -timeout 30m ./...

# ==============================================================================
# SECURITY SCANNING
# ==============================================================================

.PHONY: sec
sec: sec-vuln sec-gosec sec-gitleaks ## Run all security scans

# Security tool binaries
.bin/govulncheck: .deps/govulncheck.yaml .bin/ory
	@VERSION=$$(.bin/ory dev ci deps url -o $(OS) -a $(ARCH) -c .deps/govulncheck.yaml); \
	echo "Installing govulncheck $${VERSION}..."; \
	GOBIN=$(PWD)/.bin go install golang.org/x/vuln/cmd/govulncheck@$${VERSION}

.bin/gosec: .deps/gosec.yaml .bin/ory
	@mkdir -p .bin
	@URL=$$(.bin/ory dev ci deps url -o $(OS) -a $(ARCH) -c .deps/gosec.yaml); \
	echo "Downloading gosec from $${URL}..."; \
	curl -sSfL "$${URL}" | tar -xz -C .bin gosec; \
	chmod +x .bin/gosec

.bin/gitleaks: .deps/gitleaks.yaml .bin/ory
	@mkdir -p .bin
	@URL=$$(.bin/ory dev ci deps url -o $(OS) -a $(ARCH) -c .deps/gitleaks.yaml); \
	echo "Downloading gitleaks from $${URL}..."; \
	curl -sSfL "$${URL}" | tar -xz -C .bin gitleaks; \
	chmod +x .bin/gitleaks

.bin/trivy: .deps/trivy.yaml .bin/ory
	@mkdir -p .bin
	@URL=$$(.bin/ory dev ci deps url -o $(OS) -a $(ARCH) -c .deps/trivy.yaml); \
	echo "Downloading trivy from $${URL}..."; \
	curl -sSfL "$${URL}" | tar -xz -C .bin trivy; \
	chmod +x .bin/trivy

.PHONY: sec-vuln
sec-vuln: .bin/govulncheck ## Run govulncheck for Go vulnerability scanning
	.bin/govulncheck ./...

.PHONY: sec-gosec
sec-gosec: .bin/gosec ## Run gosec for Go security analysis
	.bin/gosec ./...

.PHONY: sec-gitleaks
sec-gitleaks: .bin/gitleaks ## Run gitleaks for secret detection
	.bin/gitleaks detect --source . --verbose

.PHONY: sec-trivy
sec-trivy: .bin/trivy build ## Run trivy vulnerability scan on built binary
	.bin/trivy fs --scanners vuln,secret,misconfig --severity CRITICAL,HIGH .

# ==============================================================================
# ENVIRONMENT HELPERS
# ==============================================================================

.PHONY: env-check
env-check: ## Check required environment variables
	@echo "Required environment variables:"
	@if [ -z "$$ORY_WORKSPACE_API_KEY" ]; then echo "  ORY_WORKSPACE_API_KEY: NOT SET (required)"; exit 1; else echo "  ORY_WORKSPACE_API_KEY: set"; fi
	@if [ -z "$$ORY_WORKSPACE_ID" ]; then echo "  ORY_WORKSPACE_ID: NOT SET (required)"; exit 1; else echo "  ORY_WORKSPACE_ID: $$ORY_WORKSPACE_ID"; fi
	@echo ""
	@echo "Optional API URL overrides:"
	@if [ -z "$$ORY_CONSOLE_API_URL" ]; then echo "  ORY_CONSOLE_API_URL: (using default)"; else echo "  ORY_CONSOLE_API_URL: $$ORY_CONSOLE_API_URL"; fi
	@if [ -z "$$ORY_PROJECT_API_URL" ]; then echo "  ORY_PROJECT_API_URL: (using default)"; else echo "  ORY_PROJECT_API_URL: $$ORY_PROJECT_API_URL"; fi
	@echo ""
	@echo "Optional test feature flags (set to 'true' to enable):"
	@if [ "$$ORY_KETO_TESTS_ENABLED" = "true" ]; then echo "  ORY_KETO_TESTS_ENABLED: true"; else echo "  ORY_KETO_TESTS_ENABLED: (not set - relationship tests will be skipped)"; fi
	@if [ "$$ORY_B2B_ENABLED" = "true" ]; then echo "  ORY_B2B_ENABLED: true"; else echo "  ORY_B2B_ENABLED: (not set - organization tests will be skipped)"; fi
	@if [ "$$ORY_SOCIAL_PROVIDER_TESTS_ENABLED" = "true" ]; then echo "  ORY_SOCIAL_PROVIDER_TESTS_ENABLED: true"; else echo "  ORY_SOCIAL_PROVIDER_TESTS_ENABLED: (not set)"; fi
	@if [ "$$ORY_SCHEMA_TESTS_ENABLED" = "true" ]; then echo "  ORY_SCHEMA_TESTS_ENABLED: true"; else echo "  ORY_SCHEMA_TESTS_ENABLED: (not set - schema tests will be skipped)"; fi
	@if [ "$$ORY_PROJECT_TESTS_ENABLED" = "true" ]; then echo "  ORY_PROJECT_TESTS_ENABLED: true"; else echo "  ORY_PROJECT_TESTS_ENABLED: (not set - project resource tests will be skipped)"; fi
	@if [ "$$ORY_EVENT_STREAM_TESTS_ENABLED" = "true" ]; then echo "  ORY_EVENT_STREAM_TESTS_ENABLED: true"; else echo "  ORY_EVENT_STREAM_TESTS_ENABLED: (not set - event stream tests will be skipped, requires Enterprise plan)"; fi
