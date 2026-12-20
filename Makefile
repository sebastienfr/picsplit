# Makefile for picsplit
# -----------------------------------------------------------------

# Go environment
GO=$(firstword $(subst :, ,$(shell go env GOPATH)))
PKGS=$(shell go list ./... | grep -v /vendor/)
GOFLAGS=-mod=readonly

# Binary
BINARY_NAME=picsplit
BIN_DIR=./bin
BINARY_PATH=$(BIN_DIR)/$(BINARY_NAME)
INSTALL_PATH=$(GO)/bin/$(BINARY_NAME)

# Version detection via Git
# Automatically detects version from Git tags for consistent local and CI builds
GIT_VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")

# Transform git version to semantic version:
# - v2.5.1           -> 2.5.1
# - v2.5.1-dirty     -> 2.5.1-dev
# - v2.5.1-3-gabc123 -> 2.5.1-dev
# - abc123           -> dev
VERSION := $(shell \
	v="$(GIT_VERSION)"; \
	if echo "$$v" | grep -qE '^v[0-9]+\.[0-9]+\.[0-9]+$$'; then \
		echo "$$v" | sed 's/^v//'; \
	elif echo "$$v" | grep -qE '^v[0-9]+\.[0-9]+\.[0-9]+-'; then \
		echo "$$v" | sed -E 's/^v([0-9]+\.[0-9]+\.[0-9]+)-.*/\1-dev/'; \
	else \
		echo "dev"; \
	fi \
)

# Build flags
BUILD_TIME := $(shell date -u '+%Y-%m-%d %H:%M:%S %Z')
LDFLAGS := -s -w -X main.version=$(VERSION) -X 'main.buildTime=$(BUILD_TIME)'

# Coverage
COVERAGE_FILE=coverage.out
COVERAGE_HTML=coverage.html
COVERAGE_TARGET=80

# -----------------------------------------------------------------
#        Main targets
# -----------------------------------------------------------------

.PHONY: all
all: clean build test

.PHONY: help
help:
	@echo
	@echo "----- BUILD ----------------------------------------------------------------------"
	@echo "all                  clean, build and test the project"
	@echo "clean                clean the project (keeps build cache for faster rebuilds)"
	@echo "clean-all            clean everything including build cache (slower next build)"
	@echo "build                build the binary to ./bin/picsplit"
	@echo "install              install the binary to GOPATH/bin"
	@echo "uninstall            remove the binary from GOPATH/bin"
	@echo "version              display version information from Git"
	@echo "----- TESTS && COVERAGE ----------------------------------------------------------"
	@echo "test                 run tests"
	@echo "test-coverage        run tests with coverage report"
	@echo "coverage-html        generate HTML coverage report"
	@echo "test-verbose         run tests with verbose output"
	@echo "----- CODE QUALITY ---------------------------------------------------------------"
	@echo "format               format all packages"
	@echo "lint                 lint all packages with go vet"
	@echo "lint-ci              lint with golangci-lint v2 (same version as the CI)"
	@echo "tidy                 tidy go modules"
	@echo "----- RELEASE --------------------------------------------------------------------"
	@echo "release-snapshot     test GoReleaser build (local snapshot)"
	@echo "release-local        test GoReleaser build (no publish)"
	@echo "----- UTILITIES ------------------------------------------------------------------"
	@echo "help                 print this message"

.PHONY: clean
clean:
	@echo "Cleaning..."
	@go clean
	@go clean -testcache
	@rm -f $(COVERAGE_FILE) $(COVERAGE_HTML)
	@rm -Rf .tmp
	@rm -Rf *.log
	@rm -Rf *.out
	@rm -Rf *.mem
	@rm -f screenshot*.png screenshot*.jpg screenshot*.webp
	@rm -Rf $(BIN_DIR)
	@rm -Rf dist/

.PHONY: clean-all
clean-all: clean
	@echo "Cleaning build cache (will slow down next build)..."
	@go clean -cache

.PHONY: build
build: format
	@echo "Building picsplit $(VERSION)..."
	@mkdir -p $(BIN_DIR)
	@go build $(GOFLAGS) -ldflags="$(LDFLAGS)" -v -o $(BINARY_PATH) .
	@echo "Binary created: $(BINARY_PATH)"

.PHONY: version
version:
	@echo "Git version: $(GIT_VERSION)"
	@echo "Parsed version: $(VERSION)"

.PHONY: install
install: build
	@echo "Installing picsplit to $(INSTALL_PATH)..."
	@mkdir -p $(GO)/bin
	@cp $(BINARY_PATH) $(INSTALL_PATH)
	@echo "Installed: $(INSTALL_PATH)"

.PHONY: uninstall
uninstall:
	@echo "Uninstalling picsplit from $(INSTALL_PATH)..."
	@rm -f $(INSTALL_PATH)
	@echo "Uninstalled: $(INSTALL_PATH)"

.PHONY: format
format:
	@echo "Formatting code..."
	@go fmt $(PKGS)

.PHONY: lint
lint:
	@echo "Linting code with go vet..."
	@go vet $(PKGS)

# golangci-lint v2, installed locally (Homebrew); the CI reads its version from lint-ci/version
GOLANGCI_LINT ?= golangci-lint
GOLANGCI_LINT_VERSION := 2.16.0

.PHONY: lint-ci
lint-ci:
	@echo "Linting code with golangci-lint..."
	@command -v $(GOLANGCI_LINT) >/dev/null 2>&1 || { echo "$(GOLANGCI_LINT) not found: install golangci-lint v$(GOLANGCI_LINT_VERSION) (brew install golangci-lint)"; exit 1; }
	@$(GOLANGCI_LINT) version --short 2>/dev/null | grep -qx 'v\{0,1\}$(GOLANGCI_LINT_VERSION)' || echo "WARNING: local golangci-lint is $$($(GOLANGCI_LINT) version --short 2>/dev/null), the CI uses v$(GOLANGCI_LINT_VERSION): results may differ"
	@$(GOLANGCI_LINT) run ./...

.PHONY: lint-ci/version
lint-ci/version:
	@echo "v$(GOLANGCI_LINT_VERSION)"

.PHONY: tidy
tidy:
	@echo "Tidying go modules..."
	@go mod tidy
	@go mod verify

# -----------------------------------------------------------------
#        Tests
# -----------------------------------------------------------------

.PHONY: test
test:
	@echo "Running tests..."
	@go test -v -race ./...

.PHONY: test-verbose
test-verbose:
	@echo "Running tests (verbose)..."
	@go test -v -race -count=1 ./...

.PHONY: test-coverage
test-coverage:
	@echo "Running tests with coverage..."
	@go test -v -race -coverprofile=$(COVERAGE_FILE) -covermode=atomic ./...
	@echo
	@echo "=== Coverage Summary ==="
	@go tool cover -func=$(COVERAGE_FILE) | grep total
	@echo "========================"
	@echo
	@echo "Target coverage: $(COVERAGE_TARGET)%"
	@echo "Coverage file: $(COVERAGE_FILE)"

.PHONY: coverage-html
coverage-html: test-coverage
	@echo "Generating HTML coverage report..."
	@go tool cover -html=$(COVERAGE_FILE) -o $(COVERAGE_HTML)
	@echo "HTML report: $(COVERAGE_HTML)"
	@open $(COVERAGE_HTML) 2>/dev/null || xdg-open $(COVERAGE_HTML) 2>/dev/null || echo "Open $(COVERAGE_HTML) manually"

# -----------------------------------------------------------------
#        Release
# -----------------------------------------------------------------

.PHONY: release-snapshot
release-snapshot:
	@echo "Building snapshot release with GoReleaser..."
	@which goreleaser > /dev/null || (echo "GoReleaser not installed. Run: brew install goreleaser" && exit 1)
	@goreleaser release --snapshot --clean --skip=publish

.PHONY: release-local
release-local:
	@echo "Building local release with GoReleaser (dry-run)..."
	@which goreleaser > /dev/null || (echo "GoReleaser not installed. Run: brew install goreleaser" && exit 1)
	@goreleaser release --clean --skip=publish --skip=validate
