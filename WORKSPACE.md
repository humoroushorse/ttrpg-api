# Go Workspace Configuration

This repository uses Go workspaces to manage multiple Go modules for local development. Every module is on
Go 1.27.4.

## Overview

The workspace includes two Go modules:

1. **go_auth** - Authentication service and shared library
2. **go_sprint** - Sprint management service

## Workspace Structure

```
.
├── go.work              # Workspace configuration
├── go_auth/
│   ├── go.mod           # Auth service module
│   ├── pkg/auth/
│   │   └── go.mod       # Shared auth library module
│   └── ...
└── go_sprint/
    ├── go.mod           # Sprint service module (imports go_auth/pkg/auth)
    └── ...
```

## Local Development Setup

### Option 1: Go Workspaces (Recommended)

The `go.work` file at the root configures the workspace:

```go
go 1.27.4

use (
	./go_auth
	./go_auth/pkg/auth
	./go_dnd
	./go_sprint
)
```

Every module's `go.mod` names the same version (`go 1.27.4`), and so does every Dockerfile's builder image
(`golang:1.27.4-alpine`). Upgrade them together: `go work edit -go=X`, `go mod edit -go=X` in each module, and
the `FROM golang:` lines. With an older Go installed, `go` downloads the right one itself (`GOTOOLCHAIN=auto`).

With this setup:
- Both modules can reference each other locally
- No need for replace directives
- Changes in go_auth are immediately available in go_sprint
- Works seamlessly with Go tools (go build, go test, gopls)

### Option 2: Replace Directives

If not using workspaces, add replace directives to `go_sprint/go.mod`:

```go
replace github.com/humoroushorse/go_auth/pkg/auth => ../go_auth/pkg/auth
```

## Working with the Workspace

### Building Services

```bash
# Build auth service
cd go_auth
go build -o bin/auth-server cmd/server/main.go

# Build sprint service
cd go_sprint
go build -o bin/sprint-server cmd/server/main.go
```

### Running Tests

```bash
# Test all modules in workspace
go test ./...

# Test specific module
cd go_auth
go test ./...

cd go_sprint
go test ./...
```

### Adding Dependencies

```bash
# Add dependency to auth service
cd go_auth
go get github.com/some/package

# Add dependency to sprint service
cd go_sprint
go get github.com/some/package
```

### Syncing Workspace

```bash
# Sync all modules in workspace
go work sync
```

## Shared Library Usage

The `go_auth/pkg/auth` package is a shared library that can be imported by other services:

```go
// In go_sprint service
import (
    "github.com/humoroushorse/go_auth/pkg/auth/middleware"
    "github.com/humoroushorse/go_auth/pkg/auth/models"
)

func setupMiddleware(router *http.ServeMux, authClient *client.AuthClient) {
    // Use shared JWT middleware
    router.Use(middleware.JWTAuth(authClient))
}
```

## IDE Support

### VS Code

The Go extension automatically detects and uses the workspace configuration. Ensure you have:

```json
{
    "go.useLanguageServer": true,
    "gopls": {
        "experimentalWorkspaceModule": true
    }
}
```

### GoLand / IntelliJ IDEA

GoLand automatically detects `go.work` files and configures the workspace.

## CI/CD Considerations

### GitHub Actions

```yaml
- name: Setup Go
  uses: actions/setup-go@v4
  with:
    go-version-file: go.work

- name: Build and Test
  run: |
    go work sync
    go test ./...
    cd go_auth && go build ./...
    cd ../go_sprint && go build ./...
```

### Docker Builds

Images build from the service's own `go.mod`, not the workspace: an image holds only its service and
`go_auth/pkg/auth`, and `go.work` lists every module, so workspace mode would fail to find the rest. Each
`go.mod` has a `replace` for `go_auth/pkg/auth`, so it must list every dependency itself; check with
`GOWORK=off go build ./...` and `GOWORK=off go mod tidy -diff` in the module. Build from `ttrpg-api/`:
`docker build -f go_dnd/Dockerfile .` (go_auth's image builds from `go_auth/`).

```dockerfile
FROM golang:1.27.4-alpine AS builder
WORKDIR /workspace
ENV GOWORK=off
COPY go_auth/pkg/auth go_auth/pkg/auth
COPY go_sprint go_sprint
WORKDIR /workspace/go_sprint
RUN go build -o /app/server cmd/server/main.go
```

## Publishing the Shared Library

When ready to publish `go_auth/pkg/auth` as a standalone module:

1. Tag the auth package:
   ```bash
   cd go_auth
   git tag pkg/auth/v0.1.0
   git push origin pkg/auth/v0.1.0
   ```

2. Update `go_sprint/go.mod` to use the published version:
   ```go
   require (
       github.com/humoroushorse/go_auth/pkg/auth v0.1.0
   )
   ```

3. Remove the replace directive for production builds

## Troubleshooting

### Module not found errors

If you see "module not found" errors:

```bash
# Sync workspace
go work sync

# Clean module cache
go clean -modcache

# Re-download dependencies
go mod download
```

### IDE not recognizing imports

1. Restart the Go language server
2. Ensure `go.work` is in the workspace root
3. Check that both modules are listed in `go.work`

### Replace directive conflicts

If using both workspace and replace directives, the workspace takes precedence. Remove replace directives when using workspaces.

## Best Practices

1. **Commit go.work**: Include `go.work` in version control for consistent local development
2. **Version shared library**: Tag releases of `pkg/auth` for production use
3. **Test in isolation**: Periodically test modules independently to ensure they work without workspace
4. **Document dependencies**: Keep README files updated with module dependencies
5. **Use semantic versioning**: Follow semver for shared library releases

## References

- [Go Workspaces Documentation](https://go.dev/doc/tutorial/workspaces)
- [Go Modules Reference](https://go.dev/ref/mod)
- [Multi-module Repositories](https://github.com/golang/go/wiki/Modules#faqs--multi-module-repositories)
