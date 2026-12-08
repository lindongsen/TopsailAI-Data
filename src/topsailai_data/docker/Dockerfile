# syntax=docker/dockerfile:1

# topsailai-data server container image.
#
# Build:   docker build -f docker/Dockerfile -t topsailai-data:latest .
# Run:     docker run --rm -p 8080:8080 \
#            -e TOPSAILAI_DATA_SERVER_TOKEN=<secret> \
#            -v topsailai-data-store:/data \
#            topsailai-data:latest
#
# The server listens on 0.0.0.0:8080 inside the container. Set
# TOPSAILAI_DATA_SERVER_TOKEN to require authentication; without it the server
# accepts unauthenticated requests, so always set a token for any deployment
# reachable beyond localhost.

# ---- Build stage ----
FROM golang:1.25-alpine AS builder
WORKDIR /build

# Cache module downloads before copying the source tree.
COPY go.mod go.sum ./
RUN go mod download

COPY . .
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_DATE=unknown
RUN CGO_ENABLED=0 GOOS=linux go build \
    -ldflags "-X github.com/topsailai/topsailai_data/pkg/version.Version=${VERSION} -X github.com/topsailai/topsailai_data/pkg/version.Commit=${COMMIT} -X github.com/topsailai/topsailai_data/pkg/version.BuildDate=${BUILD_DATE}" \
    -o /topsailai-data ./cmd/topsailai-data

# ---- Runtime stage ----
FROM alpine:3.20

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