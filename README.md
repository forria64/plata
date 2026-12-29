```
************************************************************
* 888 88e  888         e Y8b     88P'888'Y88     e Y8b     *
* 888 888D 888        d8b Y8b    P'  888  'Y    d8b Y8b    *
* 888 88"  888       d888b Y8b       888       d888b Y8b   *
* 888      888  ,d  d888888888b      888      d888888888b  *
* 888      888,d88 d8888888b Y8b     888     d8888888b Y8b *
* ~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~ *
*   Pick your war before you fight,                        *
*   Smartest way to prove your might;                      *
*   Scope is gospel, keep it tight,                        *
*   Read the rules before the night.                       *
************************************************************
```

<p>
<a href="https://go.dev" title="Go 1.26"><img src="https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white" alt="Go 1.26"></a>
<a href="https://modelcontextprotocol.io" title="MCP over stdio"><img src="https://img.shields.io/badge/MCP-stdio-000000?logo=modelcontextprotocol&logoColor=white" alt="MCP stdio"></a>
<a href="https://sqlite.org" title="SQLite, WAL, shared cache"><img src="https://img.shields.io/badge/SQLite-WAL%20shared%20cache-003B57?logo=sqlite&logoColor=white" alt="SQLite WAL shared cache"></a>
<a href="#license" title="GPL-3.0-only"><img src="https://img.shields.io/badge/License-GPL--3.0--only-blue" alt="GPL-3.0-only"></a>
</p>

I keep two ledgers.

The first one has the good stories: the odd behavior on the edge of the scope
table, the report that finally writes itself, the clean shot. The second one is
the clerical machinery underneath, and nobody writes songs about it: which
program, what scope, what it pays, what changed since last time, and what you
already tried. That second ledger is where hunts go to die quietly, with the
engine still running. I have watched it happen from the wrong side of a stale
bounty table.

You pick a program because the leaderboard is humming. You spend a weekend on
it. Then the asset left scope last Tuesday, the program went invite-only in
March, and the bounty table you saved is three revisions stale. A month later
your notes are a file named `FINAL_v2.txt` and a hypothesis that has already
left the building.

*PLATA* is the program board that does not get bored, does not get tired, and
does not decide that one entry does not really count.

## Scope: The Machine Only Reads

Before the first tool call, understand the deal. Plata looks. That is the whole
contract.

It cannot submit a report. It cannot leave a comment. It cannot send so much as
a thank-you note. It never writes to a platform. Local writes stay on your
disk: the SQLite cache, the seeded config and theme files, and the loopback SSH
host key pair.

If that disappoints you, sit with it. A program-board tool that can also pull a
trigger has no business being wired into an agent, and the day this one grows a
trigger is the day you should delete it for your own safety. Paranoia is just
attention to detail with a long memory.

## The three tools

Not a growing family. Not a toolbox with a drawer you never open. Three tools,
and the count is a promise: your agent can hold all of them in its head at
once, so it will actually use them.

| Tool | The job | The fine print |
|------|---------|----------------|
| `list_platforms()` | The preflight. | Probes every configured platform live and checks your credentials before you waste a call on a program list that was going to fail anyway. Disabled platforms still appear, unprobed. First call of any session; no exceptions, no "just this once". |
| `list_programs(platform, query, submission_state, offers_bounties, started_after, started_before, sort, limit)` | The board. | Every public program on the named platform, filtered and sorted. `platform` is the name from `list_platforms`; an unknown name refuses with `unknown_platform`. `query` is a case-insensitive substring on handle and name. `submission_state` matches exactly while ignoring case. `started_after` and `started_before` are ISO bounds; undated programs drop out when a bound is set, and a date-only upper bound includes that whole day. `sort` is `age` (newest first, undated last), `handle`, or `name`. `count` is the untruncated match total; `programs` is capped by `limit` (0 uses the configured default). Every row carries the common fields plus `extra`, the raw platform payload when the platform provides one. |
| `fetch_roe(platform, handle)` | The contract. | One program's Rules of Engagement (ROE) as one document: program meta, the structured scope table (asset, type, bounty and submission eligibility, max severity, instruction), and the policy text where the platform exposes one. Read it before you touch anything. That is not advice; that is the difference between a hunt and an incident. An unknown handle refuses with `unknown_program`. |

Every tool speaks one failure dialect: `status` (`refused` or `failed`),
`reason` from a closed list (`invalid_input`, `unknown_platform`,
`unknown_program`, `invalid_vocabulary`, `auth_failed`, `transport`,
`storage`), and a `message` a human can read. The list is closed so your
branching can be too: handle those seven and you have handled everything the
server will ever say. It will not surprise you. That is the point.

Agents that want the manual before the ride get one: the doctrine ships as an
MCP resource at `doc://plata/usage`. Read it. It is shorter than regret.

## Quickstart

The whole affair takes three moves.

**1. Get the thing.**

One line, straight off GitHub. No clone, no ceremony:

```
go install github.com/forria64/plata/cmd/plata@latest
```

The binary lands in your GOPATH bin as `plata`. Make sure that directory is on
PATH, or the next step is talking to a ghost.

The long way, if you like your source where you can see it:

```
git clone https://github.com/forria64/plata.git
cd plata
go install ./cmd/plata
```

The binary is the whole show: static, stdio, nothing to deploy, no runtime to
babysit, nothing to believe in except the compiler.

**2. Feed it your credentials.**

One secrets file at `~/.config/plata/secrets.toml`, one section per platform,
mode `600` or stricter (no group or world permission bits):

```toml
[h1]
identifier = "your-h1-username"
token = "your-api-token"
```

An enabled platform without complete credentials stops startup. If no platform
is enabled the secrets file is optional, but when it exists it still gets
validated. Loose permissions fail startup when the file exists. Both refusals
are the design holding the line, not the machine being precious.

**3. Introduce it to your client.**

It speaks MCP over stdio, so registration is one line:

```
mcp add plata --command plata
```

Or the JSON, for clients that prefer it that way:

```json
{
  "mcpServers": {
    "plata": {
      "command": "plata",
      "args": []
    }
  }
}
```

Then tell the agent what tonight is for. Make it concrete:

```
Plata's on the bar. Ask it which platforms are actually awake,
then show me the board. Whatever smells like easy money, pull
its Rules of Engagement (ROE) and read me the scope table.
```

## Terminal browser

The same install also serves a read-only terminal browser over the same query
service as the MCP tools:

```
plata tui                 # local terminal
ssh -p 23235 localhost    # loopback SSH listener started by `plata`
```

The default `plata` process runs the enabled services from config: MCP stdio
plus the loopback SSH TUI. Set `[mcp] enabled` and `[tui] enabled` plus
`ssh_enabled = true` to choose what starts. The SSH listener has no SSH auth
and is refused on non-loopback addresses; any local user or process can read
program data through it, so set `[tui] ssh_enabled = false` if that offends
your sense of order.

Theme mode is `[tui] theme` (`auto`, `light`, `dark`; `auto` probes the
terminal and falls back to light). Theme files live under
`~/.config/plata/config/themes/`: `themes/<name>.toml` is the base and
`themes/<name>/*.toml` are operator overlays merged lexicographically. Unknown
keys and bad colors fail startup, which is the theme system doing its job.

## Storage

One cache database lives under `~/.local/share/plata/`, owner-only at `0700`:

| Path | Contents |
|------|----------|
| `plata.db` | platforms, program batches, programs, and the ROE cache (one shared database) |
| `ssh_host_ed25519` | loopback SSH TUI host key, owner-only |
| `ssh_host_ed25519.pub` | loopback SSH TUI public key, mode `0644` |

## Tuning

Most numbers are policy, so they live in config with defaults and comments in
`config/default.toml`. Every startup rewrites the binary-owned
`~/.config/plata/config/default.toml` and
`~/.config/plata/config/themes/default.toml`. Leave the defaults alone or stack
on them: any other `*.toml` in the config directory overlays in lexicographic
order, later files win, and unknown keys kill startup before the
misconfiguration can do damage. `PLATA_CONFIG` relocates the config tree and
secrets file together as a unit. Non-finite values (`nan`, `inf`) fail startup,
and a page size past the API clamp fails startup instead of being silently
clamped.

All fourteen knobs, in one table:

| Config | Default | What it does |
|--------|---------|--------------|
| `mcp.enabled` | `true` | Serve the MCP stdio transport when `plata` starts with no subcommand. |
| `tui.enabled` | `true` | Serve the terminal browser over loopback SSH from the default process; `plata tui` always runs locally. |
| `tui.theme` | `"auto"` | Terminal theme mode: `auto`, `light`, or `dark`; `auto` probes the terminal and falls back to light. |
| `tui.theme_name` | `"default"` | Theme file selected from `themes/<name>.toml`, with overlays under `themes/<name>/*.toml`. |
| `tui.ssh_enabled` | `true` | Turn the loopback SSH TUI listener on or off. There is no SSH auth; non-loopback hosts are refused. |
| `tui.ssh_listen` | `"127.0.0.1:23235"` | Loopback host and port for the SSH TUI listener. |
| `tui.ssh_host_key_path` | `""` | Absolute path to the SSH host key; empty uses `<data dir>/ssh_host_ed25519`. |
| `cache.ttl_hours` | `24` | Hours a cached program list or ROE document is served before the next call refetches it. |
| `list.default_limit` | `50` | Default row cap for `list_programs` when the caller omits `limit`; `count` stays untruncated. |
| `h1.enabled` | `true` | Let HackerOne participate in live probes and reads; false keeps it listed unprobed and refuses reads. |
| `h1.request_timeout_seconds` | `30.0` | Per-request HTTP timeout. |
| `h1.page_size` | `100` | Page size for paginated endpoints; must stay within the API clamp of 1-100. |
| `h1.max_pages` | `200` | Hard pagination ceiling; hitting it fails loudly instead of handing you a truncated world. |
| `h1.scope_pace_seconds` | `1.5` | Minimum gap between structured-scope requests; must be at least 1.2 to stay within 50 requests per minute. |

A few numbers are law, so they live in code: the platform rate limits (600
general reads and 50 structured-scope reads per minute on the HackerOne Hacker
API). General reads use a fixed 600/min token bucket. The pacing floor between
scope requests (`h1.scope_pace_seconds`, default 1.5) must be at least 1.2
seconds so structured-scope reads cannot exceed 50/min, and the hard pagination
ceiling (`h1.max_pages`) stops the run with an error rather than wishing you
luck. Policy is yours to bend. Law is not. The law keeps you off the radar, and
off the radar is where the long careers happen.

## Development

```
make check-full        # build, vet, lint, tidy-check, test, import-boundary
```

One command, the whole jury. Green means ship it; red means believe it. The
machine does not care how the code made you feel.

## The tree

```
plata/
|-- go.mod               The manifest. Everything this animal eats, in pins.
|-- go.sum               The manifest's polygraph.
|-- Makefile             The jury, summoned in one command.
|-- .golangci.yml        The linters, and the lines they may not cross.
|-- README.md            This document. You are reading it.
|-- cmd/
|   `-- plata/
|       |-- main.go      The ignition switch: paths, seeding, services, stdio.
|       |-- ssh.go       The loopback SSH TUI listener and host key handling.
|       `-- wiring.go    The composition root, and the only file that
|                        knows which platforms exist.
`-- internal/
    |-- config/          Paths, seeding, layered decode, theme files.
    |-- pacing/          Shared token bucket for platform request pacing.
    |-- platforms/       The contract, the registry, and one file per vendor.
    |-- query/           Shared read service, cache, filtering, and views.
    |-- server/          Three MCP tools, schemas, and the embedded doc.
    |-- tui/             Bubble Tea terminal browser and theming.
    `-- store/           One shared SQLite cache database.
```

The platforms layer is the thesis. The core knows only the contract, so a
second bug bounty platform is one file in `internal/platforms/`, one config
section, one secrets section, and one line in the wiring. The config and
secrets layers must name the new platform before wiring can register it. That
is not extensibility as a buzzword; it is a load-bearing wall, and it will
hold when the form has been stamped, signed, and sent to the wrong office.

## License

GPL-3.0-only. The fine print lives in [LICENSE](LICENSE) and [NOTICE](NOTICE).
