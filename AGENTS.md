## Project Overview

Goravel (`github.com/gradii/framework`) is the framework core package, not an application.
Application scaffold: [goravel/goravel](https://github.com/goravel/goravel).

## Common Commands

```bash
go test                                # unit tests
cd tests && go test ./...              # integration tests
go tool mockery                        # regenerate mocks
golangci-lint run                      # lint
```

## Core Architecture

- Main pattern: `contracts/` -> module implementation -> `facades/facades.go`.
- Each module uses `service_provider.go` with:
	- `Register(app)` for bindings
	- `Boot(app)` for post-registration setup
	- `Relationship()` for dependency order (`ServiceProviderWithRelations`)
- IoC container: `foundation/container.go` (`Bind`, `Singleton`, `BindWith`, `Instance`, `Make`).
- Binding registry: `contracts/binding/binding.go`.

## Key Directories

- `contracts/`: public interfaces.
- `foundation/`: app bootstrap, container, provider repository.
- `facades/`: static-style service access.
- `mocks/`: generated `testify` mocks.
- `support/`: shared utilities.
- `testing/`: test helpers and framework.
- `tests/`: integration test module.
- `packages/`: package development support.

## External Drivers

- Route: `goravel/gin`, `goravel/fiber`
- Database/ORM: `goravel/mysql`, `postgres`, `sqlite`, `sqlserver`
- Cache/Session/Queue: `goravel/redis`
- Storage: `goravel/s3`, `oss`, `cos`, `minio`

## Planning Rules

- When asked to plan or investigate, produce a plan only — do not implement it until the user explicitly asks you to proceed.

## Code Rules

- Use `any` instead of `interface{}`.
- Never edit `mocks/` directly; run `go tool mockery` to regenerate.
- Follow standard Go formatting/naming; add comments where logic isn't self-evident. Go version is in go.mod.
- Never create errors inline in logic (`fmt.Errorf`, `errors.New`, etc.). Declare all errors as named variables in `errors/list.go` using the framework's `New(...)` constructor. This centralises error messages to support future i18n.

<!-- CODEGRAPH_START -->
## CodeGraph

In repositories indexed by CodeGraph (a `.codegraph/` directory exists at the repo root), reach for it BEFORE grep/find or reading files when you need to understand or locate code:

- **MCP tool** (when available): `codegraph_explore` answers most code questions in one call — the relevant symbols' verbatim source plus the call paths between them, including dynamic-dispatch hops grep can't follow. Name a file or symbol in the query to read its current line-numbered source. If it's listed but deferred, load it by name via tool search.
- **Shell** (always works): `codegraph explore "<symbol names or question>"` prints the same output.

If there is no `.codegraph/` directory, skip CodeGraph entirely — indexing is the user's decision.
<!-- CODEGRAPH_END -->
