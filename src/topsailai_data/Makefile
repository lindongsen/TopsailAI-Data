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

# ---- Version contract -------------------------------------------------------
# VERSION at the project root is the single source of truth for the product
# version. It holds the base version only, for example 0.1.0, and it does not
# move during development; only a release changes it.
#
# The product version is never derived from `git describe`: that command
# answers "which tag is nearest", which varies by checkout, by fetched tags and
# by tree state, so it cannot be the product version.
VERSION_FILE := $(CURDIR)/VERSION

# VERSION is read from the file and from nowhere else. A command-line or
# environment VERSION is refused rather than honoured: the packager reads the
# file, so an override would make this Makefile print one version while the
# artifact carries another, and the deb and the image of one build would carry
# two different strings. `override` keeps the file's value authoritative even
# when the variable was set elsewhere, and check-version refuses the override
# out loud so it is never silently ignored.
VERSION_ORIGIN := $(origin VERSION)
override VERSION := $(shell cat $(VERSION_FILE) 2>/dev/null)

# The commit and the commit's own time identify the source. The timestamp is
# read from the commit rather than from the clock, so one commit produces one
# version on every machine and a clock step cannot invert the ordering. TZ=UTC
# keeps the value independent of the builder's time zone.
COMMIT ?= $(shell git rev-parse HEAD 2>/dev/null)
SHORT_COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null)
COMMIT_TIME ?= $(shell TZ=UTC git show -s --format=%cd --date=format:%Y%m%d%H%M%S HEAD 2>/dev/null)
BUILD_DATE ?= $(shell TZ=UTC git show -s --format=%cd --date=format:%Y-%m-%dT%H:%M:%SZ HEAD 2>/dev/null)

# A dirty tree means the binary contains code that is not in HEAD. It is
# reported as its own field, never as a `<hash>-dirty` suffix, so `commit` stays
# a pure hash that `git cat-file -t` accepts.
TREE_STATE ?= $(shell test -n "$$(git status --porcelain 2>/dev/null)" && echo dirty || echo clean)

# The shared development version string. The Debian package version and the
# Docker image tag are this exact string, because two spellings for one build is
# a divergence waiting to happen. It carries no '~' and no '+': both are legal
# in a Debian version and both are rejected by Docker as an invalid reference
# format, so the dot-and-hyphen form is the intersection of the two grammars.
# The revision starts with '0' so a development build sorts below its own
# release, whose revision starts with a non-zero digit.
DEV_VERSION := $(VERSION)-0.dev$(COMMIT_TIME).$(SHORT_COMMIT)

# Build metadata injected into pkg/version through the linker, so the binary
# reports the source it was built from instead of a hand-maintained constant.
# The binary reports the base product version, never the packaging revision: the
# `-0.dev...` segment is Debian revision metadata, so a binary reporting 0.1.0
# inside a 0.1.0-0.dev... package is correct, not a mismatch.
VERSION_PKG := github.com/topsailai/topsailai_data/pkg/version
LDFLAGS := -X $(VERSION_PKG).Version=$(VERSION) \
           -X $(VERSION_PKG).Commit=$(COMMIT) \
           -X $(VERSION_PKG).TreeState=$(TREE_STATE) \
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

# Clean build artifacts, packaging output and test cache.
#
# The packaging output directory is cleared here as well as in the release
# target. A stale package left behind by an earlier build is what makes a
# "newest artifact in this directory" lookup read the wrong version, and the
# packager's own staging directory (.deb/) lives inside it.
.PHONY: clean
clean:
	rm -rf $(BIN_DIR)
	rm -rf $(DEB_OUTPUT_DIR)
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
#
# The image tag is the same string as the Debian package version, so an operator
# can match a running container to an installed package without a lookup table.
# A development build publishes only its own immutable tag: it does not move
# `latest` and does not take a release tag, because a development build is not a
# release. `latest` is a convenience pointer, never a deploy target.
IMAGE_NAME ?= topsailai-data
IMAGE_TAG ?= $(DEV_VERSION)
DEPLOY_HOST ?=

# Module proxy used inside the build stage. The Dockerfile declares this
# build-arg, so it must be forwarded here or the container falls back to the
# Dockerfile default and a network that cannot reach proxy.golang.org fails the
# build. Override with GOPROXY=<mirror>,direct on hosts behind a mirror.
GOPROXY ?= https://proxy.golang.org,direct

# Extra flags for `docker build`. Defaults to `--network=host` because the
# build stage runs `go mod download`, and on this host the default bridge
# network resolves proxy.golang.org to a blocked address and times out, while
# the host network reaches it. Measured 2026-12-13: bridge build failed with
# `dial tcp 142.250.73.145:443: i/o timeout`; the same build with
# `--network=host` completed `go mod download` in 9.2s. Override with
# `DOCKER_BUILD_FLAGS=` on a host whose bridge network can reach the proxy.
DOCKER_BUILD_FLAGS ?= --network=host

# Refuse to build when VERSION is missing or is not a 0.x.y product version. A
# build that cannot read the single source of truth must not invent a number,
# because an invented number is a second answer to a question the file already
# answers.
#
# A VERSION supplied on the command line or in the environment is refused rather
# than honoured. The packager reads the file, so honouring the override would
# make this Makefile print one version while the artifact carries another; the
# deb and the image of one build would then carry two different strings. The
# refusal names the file, because the file is the only place the value may come
# from.
.PHONY: check-version
check-version:
	@case "$(VERSION_ORIGIN)" in \
		undefined) ;; \
		*) echo "error: VERSION was set on the command line or in the environment, but $(VERSION_FILE) is the only source of the product version; edit the file instead of overriding it"; exit 1 ;; \
	esac
	@test -n "$(VERSION)" || { echo "error: $(VERSION_FILE) is missing or empty"; exit 1; }
	@echo "$(VERSION)" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$$' || \
		{ echo "error: $(VERSION_FILE) holds [$(VERSION)], not a 0.x.y product version"; exit 1; }
	@test -n "$(COMMIT_TIME)" || { echo "error: cannot read the commit time of HEAD"; exit 1; }
	@test -n "$(SHORT_COMMIT)" || { echo "error: cannot read the commit of HEAD"; exit 1; }

# Base images for the container build. The Dockerfile declares the same
# defaults; they are forwarded here so a host behind a registry mirror can
# build without reaching Docker Hub. Override with
# BUILDER_IMAGE=<golang-image> RUNTIME_IMAGE=<alpine-image>.
BUILDER_IMAGE ?= golang:1.25.14-alpine
RUNTIME_IMAGE ?= alpine:3.20

# Build the server container image from docker/Dockerfile. This is a
# development build: it carries the immutable development tag and does not move
# `latest`. Only `make release` produces a release version.
.PHONY: image
image: check-version
	docker build $(DOCKER_BUILD_FLAGS) -f docker/Dockerfile -t $(IMAGE_NAME):$(IMAGE_TAG) \
		--build-arg BUILDER_IMAGE=$(BUILDER_IMAGE) \
		--build-arg RUNTIME_IMAGE=$(RUNTIME_IMAGE) \
		--build-arg VERSION=$(VERSION) \
		--build-arg COMMIT=$(COMMIT) \
		--build-arg TREE_STATE=$(TREE_STATE) \
		--build-arg BUILD_DATE=$(BUILD_DATE) \
		--build-arg GOPROXY=$(GOPROXY) \
		.
	@echo "image: $(IMAGE_NAME):$(IMAGE_TAG)"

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
#
# This target is the only place that invokes the packager, so the version scheme
# is passed here and nowhere else. `release.sh` selects a scheme by calling this
# target with VERSION_SCHEME=semver-release rather than by invoking the packager
# itself, because two call sites would be two places to get the scheme wrong and
# they would diverge.
#
# The scheme is passed unconditionally, even when it holds the default, so there
# is one code path instead of a conditional branch per value. `-s` wins over
# `build/build.yaml`, which keeps its standing `semver-dev` and is never written.
#
# The version is not predicted here. The packager derives it from VERSION and
# REVISION, and the produced package is the authority: `make deb` prints the
# scheme, then the version read back from the package it just built.
DEV_TOOLS ?= /usr/local/sbin/dev-tools
DEB_OUTPUT_DIR ?= $(CURDIR)/build/output
VERSION_SCHEME ?= semver-dev

# Archive root. Deliberately no default: a silent default turns "forgot to pass
# it" into "archived somewhere nobody knows", which is the same as not
# archiving. An empty value fails instead.
#
# The archive lives outside every checkout, because a build directory is scratch
# space and `git clean -xdf` deletes untracked files. The script refuses a path
# inside a worktree, so this cannot be pointed at one by accident.
ARCHIVE_DIR ?=

# The root a release archives into. /opt rather than /srv: / is the system disk
# (92G, 15G free) and filling it breaks apt, journald and /tmp, while /opt is
# the data disk (377G, 38G free) where a full disk only stops builds. The
# archive also sits on the same filesystem as the source, so one rsync migrates
# both and the archive cannot be left behind on an old machine.
RELEASE_ARCHIVE_ROOT ?= /opt/artifacts

.PHONY: deb
deb: check-version build
	@mkdir -p $(DEB_OUTPUT_DIR) $(CURDIR)/.tmp
	@touch $(CURDIR)/.tmp/deb-marker
	@echo "package version scheme: $(VERSION_SCHEME)"
	REVISION=$(REVISION) $(DEV_TOOLS) deb-build-cython-py3 \
		-p $(CURDIR) -o $(DEB_OUTPUT_DIR) -s $(VERSION_SCHEME)
	@for f in $(DEB_OUTPUT_DIR)/*.deb; do \
		[ "$$f" -nt $(CURDIR)/.tmp/deb-marker ] || continue; \
		echo "package version: $$(dpkg-deb -f "$$f" Version)"; \
	done
	@rm -f $(CURDIR)/.tmp/deb-marker
	@ls -lh $(DEB_OUTPUT_DIR)/*.deb

# Archive the packages already in the output directory. Separate from `deb` on
# purpose: a development build carries a timestamped version, so archiving every
# one of them would accumulate a directory per build. A release archives, and an
# operator who wants a development build kept can ask for it.
#
# ARCHIVE_DIR has no default, so this target refuses to run without one.
.PHONY: archive
archive:
	@$(CURDIR)/build/archive-artifacts.sh \
		--deb-dir $(DEB_OUTPUT_DIR) \
		--archive-root "$(ARCHIVE_DIR)" \
		--project topsailai-data

# Build and archive in one step, for a development build that must be kept.
.PHONY: deb-archive
deb-archive: deb archive

# Release one version. This is the only release entry point: `make deb` and
# `make image` are development builds and no flag turns either into a release.
#
# REVISION is the Debian packaging revision and defaults to 1: `0.x.y-1` is the
# first packaging of upstream `0.x.y`, and `-2` means the same upstream version
# repackaged because the packaging itself was wrong. It resets to 1 when the
# upstream version changes. It is not a build number and not a release counter.
#
# A wrong default is caught rather than silent: the tag is `v0.x.y` and carries
# no revision, so a second releaser is refused by the tag-exists guard, which
# names the next revision as the remedy (`REVISION=2` when the default was used,
# `REVISION=3` when 2 was already passed).
#
# A release needs both a committed VERSION and explicit human approval; the
# script can enforce the first and can never prove the second, so approval stays
# a human decision.
REVISION ?= 1

.PHONY: release
release:
	@DEV_TOOLS="$(DEV_TOOLS)" RELEASE_ARCHIVE_ROOT="$(RELEASE_ARCHIVE_ROOT)" \
		$(CURDIR)/build/release.sh "$(REVISION)"

# Print the version strings this checkout would produce, so a wrong value is
# visible before an artifact exists.
.PHONY: version
version: check-version
	@echo "product version: $(VERSION)"
	@echo "dev version:     $(DEV_VERSION)"
	@echo "commit:          $(COMMIT)"
	@echo "treeState:       $(TREE_STATE)"
	@echo "buildDate:       $(BUILD_DATE)"

# Show help
.PHONY: help
help:
	@echo "Available targets:"
	@echo "  build        - Compile the CLI binary to bin/topsailai-data (static)"
	@echo "  test         - Run go test ./... -count=1"
	@echo "  vet          - Run go vet ./..."
	@echo "  fmt          - Run go fmt ./..."
	@echo "  clean        - Remove bin/, packaging output and clear test cache"
	@echo "  run          - Build and run the CLI (use ARGS=...)"
	@echo "  install      - Install binary to \$$(GOPATH)/bin"
	@echo "  image        - Build the server container image (development build)"
	@echo "  docker-run   - Run the server container locally"
	@echo "  deb          - Build the Debian package into build/output (development build)"
	@echo "  archive      - Copy the built packages to ARCHIVE_DIR (no default; must be passed)"
	@echo "  deb-archive  - Build the package and archive it in one step"
	@echo "  release      - Release one version (REVISION defaults to 1; needs human approval)"
	@echo "  version      - Print the version strings this checkout produces"
	@echo "  check-version- Refuse to build when VERSION is missing or invalid"
	@echo "  help         - Show this help message"
