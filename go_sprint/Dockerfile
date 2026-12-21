# Multi-stage Dockerfile for go_sprint service

# Build stage
# The builder runs on the machine doing the build (an arm64 MacBook) and cross-compiles for the image's
# platform (`--platform linux/amd64` for the ThinkCentre), so nothing runs under emulation.
FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine AS builder
ARG TARGETOS
ARG TARGETARCH

# Install build dependencies
RUN apk add --no-cache git make

# Set working directory
WORKDIR /workspace

# Build from go_sprint's own go.mod. go.work lists every Go module in ttrpg-api, and the image has
# only these two, so workspace mode would fail; go.mod's replace finds go_auth/pkg/auth.
ENV GOWORK=off

# Copy the go_auth/pkg/auth module (dependency)
COPY go_auth/pkg/auth go_auth/pkg/auth

# Copy go_sprint
COPY go_sprint go_sprint

# Set working directory to go_sprint
WORKDIR /workspace/go_sprint

# Download dependencies
RUN go mod download

# Build the server binary
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build \
    -ldflags='-w -s -extldflags "-static"' \
    -o /build/bin/sprint-server \
    cmd/server/main.go

# Build the migrate binary
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build \
    -ldflags='-w -s -extldflags "-static"' \
    -o /build/bin/migrate \
    cmd/migrate/main.go

# Runtime stage
FROM alpine:3.24.4

# Install runtime dependencies
RUN apk add --no-cache \
    ca-certificates \
    tzdata \
    && update-ca-certificates

# Create non-root user
RUN addgroup -g 1000 appuser && \
    adduser -D -u 1000 -G appuser appuser

# Set working directory
WORKDIR /app

# Copy binaries from builder
COPY --from=builder /build/bin/sprint-server /app/sprint-server
COPY --from=builder /build/bin/migrate /app/migrate

# Copy migrations
COPY --from=builder /workspace/go_sprint/migrations /app/migrations
# The OpenAPI file the server serves at /api/openapi.yaml (a path relative to /app)
COPY --from=builder /workspace/go_sprint/api/openapi/combined-with-auth.yaml /app/api/openapi/combined-with-auth.yaml

# Change ownership
RUN chown -R appuser:appuser /app

# Switch to non-root user
USER appuser

# Expose port
EXPOSE 8080

# Health check
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD wget --no-verbose --tries=1 --spider http://localhost:8080/health/live || exit 1

# Run the binary
ENTRYPOINT ["/app/sprint-server"]
