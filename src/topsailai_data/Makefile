# topsailai_data Makefile
# Project: topsailai_data
# Language: Go

# Binary and path configuration
BINARY_NAME := topsailai-data
CMD_PATH := ./cmd/topsailai-data
BIN_DIR := ./bin
BIN := $(BIN_DIR)/$(BINARY_NAME)

# Go configuration
GO := go
GOFLAGS :=

# Static build configuration. CGO_ENABLED=0 makes the compiler produce a binary
# that links no shared library at all, so it runs on any Linux host and inside a
# minimal container image without libc. The project imports no cgo package, so
# disabling cgo removes no capability. Override with CGO_ENABLED=1 only when a
# future dependency genuinely requires cgo.
CGO_ENABLED ?= 0

# Installation path configuration
GOPATH ?= $(shell $(GO) env GOPATH)
ifeq ($(GOPATH),)
    GOPATH := $(HOME)/go
endif
INSTALL_DIR := $(GOPATH)/bin

# Build metadata injected into pkg/version through the linker, so the binary
# reports the source it was built from instead of a hand-maintained constant.
# Override any value from the command line, for example VERSION=v1.2.3.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
VERSION_PKG := github.com/topsailai/topsailai_data/pkg/version
LDFLAGS := -X $(VERSION_PKG).Version=$(VERSION) \
           -X $(VERSION_PKG).Commit=$(COMMIT) \
           -X $(VERSION_PKG).BuildDate=$(BUILD_DATE)

# Default target
.DEFAULT_GOAL := build

# Build the CLI binary. The build is static by default: CGO_ENABLED=0 removes
# every shared-library dependency, so the binary runs on any Linux host and in a
# minimal container image without libc.
.PHONY: build
build:
	@mkdir -p $(BIN_DIR)
	CGO_ENABLED=$(CGO_ENABLED) $(GO) build $(GOFLAGS) -ldflags "$(LDFLAGS)" -o $(BIN) $(CMD_PATH)

# Run all tests
.PHONY: test
test:
	$(GO) test ./... -count=1

# Run the BDD smoke scenarios.
.PHONY: bdd-smoke
bdd-smoke:
	@mkdir -p .tmp/bdd/reports
	$(GO) test ./tests/bdd -run 'TestBDDSmoke$$' -count=1 -v > .tmp/bdd/reports/smoke.out 2>&1
	@tail -20 .tmp/bdd/reports/smoke.out

# Run the complete BDD suite.
.PHONY: bdd-test
bdd-test:
	@mkdir -p .tmp/bdd/reports
	$(GO) test ./tests/bdd -run 'TestBDD$$' -count=1 -v > .tmp/bdd/reports/bdd.out 2>&1
	@tail -40 .tmp/bdd/reports/bdd.out
# Run go vet
.PHONY: vet
vet:
	$(GO) vet ./...

# Format Go source files
.PHONY: fmt
fmt:
	$(GO) fmt ./...

# Clean build artifacts and test cache
.PHONY: clean
clean:
	rm -rf $(BIN_DIR)
	$(GO) clean -testcache

# Build and run the CLI with ARGS
.PHONY: run
run: build
	$(BIN) $(ARGS)

# Install binary to GOPATH/bin
.PHONY: install
install: build
	@mkdir -p $(INSTALL_DIR)
	cp $(BIN) $(INSTALL_DIR)/$(BINARY_NAME)

# Container image configuration. IMAGE_NAME/IMAGE_TAG override the image
# coordinates; DEPLOY_HOST is required by the deploy target and is never
# hardcoded so the project carries no site-specific value.
IMAGE_NAME ?= topsailai-data
IMAGE_TAG ?= latest
DEPLOY_HOST ?=

# Module proxy used inside the build stage. The Dockerfile declares this
# build-arg, so it must be forwarded here or the container falls back to the
# Dockerfile default and a network that cannot reach proxy.golang.org fails the
# build. Override with GOPROXY=<mirror>,direct on hosts behind a mirror.
GOPROXY ?= https://proxy.golang.org,direct

# Build the server container image from docker/Dockerfile.
.PHONY: docker-build
docker-build:
	docker build -f docker/Dockerfile -t $(IMAGE_NAME):$(IMAGE_TAG) \
		--build-arg VERSION=$(VERSION) \
		--build-arg COMMIT=$(COMMIT) \
		--build-arg BUILD_DATE=$(BUILD_DATE) \
		--build-arg GOPROXY=$(GOPROXY) \
		.

# Run the server container locally. Set TOPSAILAI_DATA_SERVER_TOKEN in the
# environment; the store is persisted in a named volume.
.PHONY: docker-run
docker-run:
	docker run --rm -p 8080:8080 \
		-e TOPSAILAI_DATA_SERVER_TOKEN \
		-v topsailai-data-store:/data \
		$(IMAGE_NAME):$(IMAGE_TAG)

# Debian packaging. The package is built from this repository alone, so the
# data CLI no longer has to be packaged by the TopsailAI core repository.
# DEV_TOOLS is an absolute path because dev-tools is not on the non-login PATH.
DEV_TOOLS ?= /usr/local/sbin/dev-tools
DEB_OUTPUT_DIR ?= $(CURDIR)/build/output

.PHONY: build-deb
build-deb: build
	@mkdir -p $(DEB_OUTPUT_DIR)
	$(DEV_TOOLS) deb-build-cython-py3 -p $(CURDIR) -o $(DEB_OUTPUT_DIR)
	@ls -lh $(DEB_OUTPUT_DIR)/*.deb

# Show help
.PHONY: help
help:
	@echo "Available targets:"
	@echo "  build        - Compile the CLI binary to bin/topsailai-data (static)"
	@echo "  test         - Run go test ./... -count=1"
	@echo "  vet          - Run go vet ./..."
	@echo "  fmt          - Run go fmt ./..."
	@echo "  clean        - Remove bin/ and clear test cache"
	@echo "  run          - Build and run the CLI (use ARGS=...)"
	@echo "  install      - Install binary to \$$(GOPATH)/bin"
	@echo "  docker-build - Build the server container image"
	@echo "  docker-run   - Run the server container locally"
	@echo "  build-deb    - Build the Debian package into build/output"
	@echo "  help         - Show this help message"
