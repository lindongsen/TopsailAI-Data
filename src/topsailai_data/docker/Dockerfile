# topsailai-data server container image.
#
# Build:   docker build -f docker/Dockerfile -t topsailai-data:latest .
# Run:     docker run --rm -p 8080:8080 \
#            -e TOPSAILAI_DATA_SERVER_TOKEN=<secret> \
#            -v topsailai-data-store:/data \
#            topsailai-data:latest
#
# The server listens on 0.0.0.0:8080 inside the container. Set
# TOPSAILAI_DATA_SERVER_TOKEN to require authentication; the server is
# fail-closed, so without a token it rejects every data request with 401.
# Always set a token for any deployment reachable beyond localhost.
#
# Base images are configurable so environments behind a registry mirror can
# build without reaching Docker Hub:
#   --build-arg BUILDER_IMAGE=<golang-image>
#   --build-arg RUNTIME_IMAGE=<alpine-image>

# The builder is pinned to the exact patch release the host toolchain uses, so the
# image and the deb are compiled by the same compiler. A floating `golang:1.25-alpine`
# silently resolves to whatever patch is current, which produced a go1.25.12 image
# beside a go1.25.14 package for one commit and one version string. Raise this pin
# when the host Go is upgraded, or the two artifacts diverge again.
ARG BUILDER_IMAGE=golang:1.25.14-alpine
ARG RUNTIME_IMAGE=alpine:3.20

# ---- Build stage ----
FROM ${BUILDER_IMAGE} AS builder
WORKDIR /build

# Go module proxy; override with --build-arg for environments behind a mirror.
ARG GOPROXY=https://proxy.golang.org,direct
ENV GOPROXY=${GOPROXY}

# Cache module downloads before copying the source tree.
COPY go.mod go.sum ./
RUN go mod download

COPY . .
ARG VERSION=0.0.0-unpackaged
ARG COMMIT=unknown
ARG TREE_STATE=unknown
ARG BUILD_DATE=unknown
RUN CGO_ENABLED=0 GOOS=linux go build \
    -ldflags "-X github.com/topsailai/topsailai_data/pkg/version.Version=${VERSION} -X github.com/topsailai/topsailai_data/pkg/version.Commit=${COMMIT} -X github.com/topsailai/topsailai_data/pkg/version.TreeState=${TREE_STATE} -X github.com/topsailai/topsailai_data/pkg/version.BuildDate=${BUILD_DATE}" \
    -o /topsailai-data ./cmd/topsailai-data

# ---- Runtime stage ----
FROM ${RUNTIME_IMAGE}

# Build metadata is re-declared here because an ARG declared in the builder stage
# is not visible in a later stage. The values are the same ones injected into the
# binary, so the image's labels and its `--version` output cannot disagree.
ARG VERSION=0.0.0-unpackaged
ARG COMMIT=unknown
ARG BUILD_DATE=unknown

# OCI image labels, so the image can be traced back to source without running it.
# `version` is the product version, matching what the binary reports; the build
# stamp lives in the image tag, and `revision` carries the full commit.
LABEL org.opencontainers.image.title="topsailai-data" \
      org.opencontainers.image.description="Local-first store for notes, documents and files" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${COMMIT}" \
      org.opencontainers.image.created="${BUILD_DATE}" \
      org.opencontainers.image.source="https://github.com/lindongsen/TopsailAI-Data" \
      org.opencontainers.image.licenses="MIT"

# Git is a runtime dependency of the local Git audit mode
# (TOPSAILAI_DATA_GIT_AUDIT_AUTO_COMMIT): the store shells out to `git init`,
# `git add`, `git write-tree` and `git commit-tree`. Without it the audit
# snapshot fails and the store silently loses its audit trail.
RUN apk add --no-cache git

# Run as an unprivileged user; the data directory must be writable by it.
RUN addgroup -g 10001 -S app \
    && adduser -u 10001 -S app -G app \
    && mkdir -p /data \
    && chown app:app /data

COPY --from=builder /topsailai-data /usr/local/bin/topsailai-data

USER app
WORKDIR /data

# The object store lives under /data; mount a volume here to persist it.
VOLUME /data
EXPOSE 8080

ENV TOPSAILAI_DATA_ROOT=/data \
    TOPSAILAI_DATA_SERVER_ADDR=0.0.0.0:8080

# The health endpoint is public, so the probe works regardless of token.
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD wget -qO- http://127.0.0.1:8080/api/v1/health || exit 1

ENTRYPOINT ["topsailai-data"]
CMD ["serve"]
