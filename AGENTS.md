# AGENTS.md

Guidance for AI agents working in this repository.
The module is `github.com/forria64/plata`, a Go MCP stdio server for read-only bug bounty program data. Code paths in this file are relative to the workspace root.

## Commands

| Command | Use |
|---|---|
| `make check-full` | The merge gate: build, vet, lint, tidy-check, test, and import-boundary check; linting requires `golangci-lint` on PATH and `GOTOOLCHAIN=local` is pinned, so Go 1.26 must be installed locally. |
| `make check` | Build, vet, lint, tidy-check, and test; `tidy-check` runs `go mod tidy -diff` and fails if `go.mod` or `go.sum` would change without touching files. |
| `make import-boundary` | Enforce the package import rules in Architecture. |
| `make fmt` | Format Go code with gofmt. |
| `go test ./internal/query/` | Run one package test; no special flags are needed. |

## Architecture

### What this is

plata is a read-only bug bounty program board served over stdio using `github.com/modelcontextprotocol/go-sdk`.
The default `plata` process runs enabled services from config: the MCP stdio server and a loopback SSH TUI; `plata tui` runs the same read-only browser locally.
It exposes three MCP tools (`list_platforms`, `list_programs`, `fetch_roe`) and one resource (`doc://plata/usage`).
It cannot submit reports, comment, or write to any platform; local writes are the program and ROE cache in SQLite, seeded config and theme files, and the loopback SSH host key pair.

### Package layers (enforced, not advisory)

```mermaid
flowchart TB
    classDef existing fill="#58a6ff",stroke="#1f6feb",color="#e6edf3",stroke-width:2px

    cmd["cmd/plata: entrypoint, paths, seeding, wiring"]:::existing
    server["internal/server: three MCP tool handlers and schemas"]:::existing
    query["internal/query: shared read service, cache, filtering, and views"]:::existing
    tui["internal/tui: Bubble Tea terminal browser"]:::existing
    platforms["internal/platforms: Platform contract and vendor files"]:::existing
    pacing["internal/pacing: shared token bucket"]:::existing
    config["internal/config: layered TOML and secrets"]:::existing
    store["internal/store: shared SQLite cache"]:::existing

    cmd -->|"wires dependencies"| server
    cmd -->|"wires dependencies"| platforms
    cmd -->|"shared read service"| query
    cmd -->|"opens shared database"| store
    cmd -->|"local TUI and SSH transport"| tui
    server -->|"read models and filtering"| query
    tui -->|"platforms, programs, and ROE"| query
    server -->|"platform calls"| platforms
    query -->|"platform calls"| platforms
    platforms -->|"scope request pacing"| pacing
    platforms -->|"config types"| config
    query -->|"program rows"| store
    query -->|"list defaults"| config
    server -->|"loaded config"| config
    cmd -->|"loads config and secrets"| config
```

| Scope | Import boundary |
|-------|-----------------|
| `internal/config` and `internal/store` | must import nothing internal |
| `internal/platforms` | must import only `internal/config` and `internal/pacing` |
| `internal/query` | must import only `internal/config`, `internal/store`, and `internal/platforms` |
| `internal/tui` | must import only `internal/query` |
| `internal/pacing` | must import nothing internal |

### Data flow

1. `list_platforms` probes every enabled platform live through `Platform.Health`; disabled platforms list unprobed and program reads refuse with `invalid_input`.
2. `list_programs` calls `Cache.Programs`, which serves a fresh SQLite batch or fetches and replaces the whole batch under one timestamp.
3. `fetch_roe` calls `Cache.ROE`, which serves a fresh ROE document or fetches and caches it as one unit.
4. `internal/query` owns the wire views (`Program`, `ROEView`), the cache, the shared `Service`, the filter and sort rules, and the read defaults; wiring builds one shared `Service` consumed by both MCP handlers and the TUI.
5. `plata tui` runs the read-only Bubble Tea browser over the same `query.Service`; the TUI never calls the store or platform APIs directly.
6. The default service supervisor starts MCP stdio and the loopback SSH TUI (`127.0.0.1:23235`); SSH has no auth and is loopback-only.
7. Theme files are seeded under `<config>/themes/default.toml`; operator overlays under `themes/<name>/*.toml` merge lexicographically, and strict unknown-key and color validation fails startup.
8. `internal/platforms` owns vendor-specific auth, endpoints, pagination, pacing, and projection; it never touches the store.

## Rules and Conventions

| Rule | Contract |
|---|---|
| Read-only boundary | The server never writes to a platform: no report submission, no comments, no program mutations. |
| Secret handling | Credentials live only in `secrets.toml` with no group or world permission bits (0600 or stricter); loose permissions fail startup, and credentials never appear in tool outputs or errors. |
| Config layering | `default.toml` is binary-owned and rewritten at startup; operator `*.toml` files overlay lexicographically, and unknown keys fail startup. |
| Cache freshness | Cached program batches and ROE documents are served while younger than `cache.ttl_hours`; a failed refresh surfaces the error and leaves cached rows untouched. |
| Closed failure dialect | Every refusal or failure returns `status`, `reason`, and `message` with the closed reason vocabulary in `internal/server/outcome.go`; clients branch on fields, never on the message. |
| Read model location | All program and ROE shaping, filtering, sorting, and defaults live in `internal/query`; do not reintroduce them in `internal/server`. |
| Store boundary | `internal/store` imports nothing internal and exchanges plain rows and JSON strings only; callers own domain conversion. |
| Platform seam | A new platform is one file in `internal/platforms`, one config section, one secrets section, and one line in `cmd/plata/wiring.go`; the core sees only the `Platform` interface. |
| Request pacing | General reads and structured-scope requests go through `internal/pacing.Throttle`; hard rate ceilings stay in code, not config, and `scope_pace_seconds` must stay at or above the 50/min interval. |
| Platform display names | User-facing labels come from `Platform.DisplayName()` (`HACKER ONE` for `h1`); `h1` stays the config, database, and tool-argument identifier. |
| TUI theming | All TUI text routes through semantic theme tokens; theme files are binary-owned with operator overlays, and `NO_COLOR`/`TERM=dumb` force plain output. |
| Safe path components | Handles are validated against `^[A-Za-z0-9_-]{1,64}$` before any URL path use. |
| Fail loud on incomplete data | Pagination exhaustion, malformed API items, and unknown handles fail explicitly instead of truncating or skipping. |
| Operational logging | Log through `slog` as JSON on stderr; stdout belongs to the MCP JSON-RPC stream. |
| Embedded doc resource | `internal/server/doc.md` carries usage only; the tripwire test in `internal/server/doc_test.go` pins the tool names, cache model, and refusal vocabulary. |
| Testing | Stdlib `testing` only, hermetic fakes and in-memory transports, no external network in tests; config fixtures go through the config package. |
| Lint specifics | 120-column limit, exhaustive switches where a `default` branch satisfies exhaustiveness, errcheck for errors except configured deferred-cleanup exclusions such as `Close` and `Rollback`, and gosec enabled outside tests. |
| README | Documents the tools, storage, and tuning philosophy; keep it current before changing behavior. |
