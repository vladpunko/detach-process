.PHONY: build tests coverage

# Run the full build, test, and coverage workflow by default.
.DEFAULT_GOAL := coverage

VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

# Use the host platform by default. Override these values to cross-compile.
GOOS ?= $(shell go env GOOS)
GOARCH ?= $(shell go env GOARCH)

BUILD_DIR := build
# Keep binaries for different target platforms separate.
BINARY := $(BUILD_DIR)/detach-$(GOOS)-$(GOARCH)

# Builds a release binary for manual checks.
build:
	@mkdir -p $(BUILD_DIR)
	@GOOS=$(GOOS) GOARCH=$(GOARCH) go build -ldflags "-X main.version=$(VERSION)" -o $(BINARY) .

# Runs tests during development.
tests:
	@go test ./...

# Builds the utility, runs tests, and generates a coverage report.
coverage: build
	@go test -race -coverprofile=$(BUILD_DIR)/coverage.out ./...
	@go tool cover -func=$(BUILD_DIR)/coverage.out
	@go tool cover -html=$(BUILD_DIR)/coverage.out -o $(BUILD_DIR)/coverage.html
