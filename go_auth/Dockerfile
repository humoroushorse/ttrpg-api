# Multi-stage Dockerfile for go_auth service

# Build stage
# The builder runs on the machine doing the build (an arm64 MacBook) and cross-compiles for the image's
# platform (`--platform linux/amd64` for the ThinkCentre), so nothing runs under emulation.
FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine AS builder
ARG TARGETOS
ARG TARGETARCH

# Install build dependencies
RUN apk add --no-cache git make

# Set working directory
WORKDIR /build

# Copy go mod files
COPY go.mod go.sum ./

# Download dependencies
RUN go mod download

# Copy source code
COPY . .

# Build the binary
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build \
    -ldflags='-w -s -extldflags "-static"' \
    -o /build/bin/auth-server \
    cmd/server/main.go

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

# Copy binary from builder
COPY --from=builder /build/bin/auth-server /app/auth-server

# The OpenAPI file the server serves at /api/openapi.yaml (a path relative to /app)
COPY --from=builder /build/api/openapi/auth.yaml /app/api/openapi/auth.yaml

# Change ownership
RUN chown -R appuser:appuser /app

# Switch to non-root user
USER appuser

# Expose port
EXPOSE 8081

# Health check
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD wget --no-verbose --tries=1 --spider http://localhost:8081/health/live || exit 1

# Run the binary
ENTRYPOINT ["/app/auth-server"]
