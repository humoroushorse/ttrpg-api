# The builder runs on the machine doing the build (an arm64 MacBook) and cross-compiles for the image's
# platform (`--platform linux/amd64` for the ThinkCentre), so nothing runs under emulation.
FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine AS builder
ARG TARGETOS
ARG TARGETARCH

RUN apk add --no-cache git make

WORKDIR /workspace

# Build from go_dnd's own go.mod. go.work lists every Go module in ttrpg-api, and the image has only
# these two, so workspace mode would fail; go.mod's replace finds go_auth/pkg/auth.
ENV GOWORK=off

COPY go_auth/pkg/auth go_auth/pkg/auth
COPY go_dnd go_dnd

WORKDIR /workspace/go_dnd

RUN go mod download

RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build \
    -ldflags='-w -s -extldflags "-static"' \
    -o /build/bin/dnd-server \
    cmd/server/main.go

RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build \
    -ldflags='-w -s -extldflags "-static"' \
    -o /build/bin/migrate \
    cmd/migrate/main.go

FROM alpine:3.24.4

RUN apk add --no-cache ca-certificates tzdata && update-ca-certificates

RUN addgroup -g 1000 appuser && adduser -D -u 1000 -G appuser appuser

WORKDIR /app

COPY --from=builder /build/bin/dnd-server /app/dnd-server
COPY --from=builder /build/bin/migrate /app/migrate
# Only the tabletop's migrations (schema dnd_vtt), which go_dnd applies: /app/migrate -db "$URL"
# (its defaults are this directory and schema). go_dnd/migrations, the mirror of py_dnd's Alembic schema,
# stays out of the image: it must never run against the shared database (migrations/README.md).
COPY --from=builder /workspace/go_dnd/migrations_vtt /app/migrations_vtt
# The OpenAPI file the server serves at /api/openapi.yaml (a path relative to /app)
COPY --from=builder /workspace/go_dnd/api/openapi/combined-with-auth.yaml /app/api/openapi/combined-with-auth.yaml

RUN chown -R appuser:appuser /app

USER appuser

EXPOSE 8004

HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD wget --no-verbose --tries=1 --spider http://localhost:8004/health/live || exit 1

ENTRYPOINT ["/app/dnd-server"]
