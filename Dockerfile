# Multi-stage production build

# Stage 1: Frontend build
FROM node:22-alpine AS frontend-builder

WORKDIR /app/web

COPY web/package*.json ./
RUN npm ci

COPY web .
COPY internal/buildinfo/VERSION internal/buildinfo/identity-cases.json /app/internal/buildinfo/
ARG BUILD_VERSION
ARG BUILD_COMMIT
ARG BUILD_DATE
ARG BUILD_MODIFIED
ARG BUILD_TYPE=local
ARG BUILD_BRANCH
RUN npm run build

# Stage 2: Backend build
FROM golang:1.26.12-alpine AS backend-builder

WORKDIR /app

# Install build dependencies
RUN apk add --no-cache git gcc musl-dev

# Copy Go modules
COPY go.mod go.sum ./
RUN go mod download

# Copy source code
COPY cmd ./cmd
COPY internal ./internal
COPY api ./api
COPY gen ./gen

# Embed the same freshly built UI that is shipped in the runtime image.
COPY --from=frontend-builder /app/web/dist ./internal/webstatic/dist

# Build the server and public CLI binaries
ARG BUILD_VERSION
ARG BUILD_COMMIT
ARG BUILD_DATE
ARG BUILD_MODIFIED
ARG BUILD_TYPE=local
ARG BUILD_BRANCH
RUN CGO_ENABLED=1 GOOS=linux go build -trimpath \
    -ldflags="-w -s -X github.com/company/service-registry/internal/buildinfo.Version=${BUILD_VERSION} -X github.com/company/service-registry/internal/buildinfo.Commit=${BUILD_COMMIT} -X github.com/company/service-registry/internal/buildinfo.Date=${BUILD_DATE} -X github.com/company/service-registry/internal/buildinfo.Modified=${BUILD_MODIFIED} -X github.com/company/service-registry/internal/buildinfo.Type=${BUILD_TYPE} -X github.com/company/service-registry/internal/buildinfo.Branch=${BUILD_BRANCH}" \
    -o registry ./cmd/registry
RUN CGO_ENABLED=1 GOOS=linux go build \
    -ldflags="-w -s" \
    -o alauda ./cmd/registryctl

# Stage 3: Runtime
FROM golang:1.26.12-alpine AS executor-builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/alauda-executor ./cmd/alauda-executor
COPY internal ./internal
COPY gen ./gen
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /alauda-executor ./cmd/alauda-executor

FROM scratch AS executor
COPY --from=executor-builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=executor-builder /alauda-executor /alauda-executor
USER 65532:65532
ENTRYPOINT ["/alauda-executor"]

# Optional Linux conformance gate; reuses the production compiler and source.
# The default/final runtime target remains core.
FROM backend-builder AS security-conformance
COPY tests ./tests
RUN go test -p 2 -count=1 ./cmd/alauda-agent ./cmd/alauda-executor ./internal/agentwire ./internal/health ./internal/api ./internal/storage ./tests/integration

FROM alpine:3.23 AS core

WORKDIR /app

# Install runtime dependencies
RUN apk upgrade --no-cache && apk add --no-cache ca-certificates sqlite

# Create non-root user
RUN addgroup -g 1000 registry && \
    adduser -D -u 1000 -G registry registry

# Copy server and canonical CLI binaries from builder
COPY --from=backend-builder /app/registry /usr/local/bin/registry
COPY --from=backend-builder /app/alauda /usr/local/bin/alauda
RUN ln -s /usr/local/bin/alauda /usr/local/bin/registryctl

# Copy static files (embedded in binary, but also available)
COPY --from=frontend-builder /app/web/dist ./web/dist

# Create data directory
RUN install -d -m 0700 -o registry -g registry /data

ENV REGISTRY_HTTP_PORT=9701 \
    REGISTRY_STORAGE_PATH=/data/alauda.db \
    REGISTRY_BOOTSTRAP_CREDENTIAL_PATH=/data/bootstrap-admin-credential

USER registry

EXPOSE 9700 9701

HEALTHCHECK --interval=30s --timeout=10s --start-period=5s --retries=3 \
    CMD ["/usr/local/bin/registry", "probe"]

ENTRYPOINT ["/usr/local/bin/registry"]
CMD ["server"]
