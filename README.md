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

Every bounty hunter keeps two ledgers.

The first is the fun one: the recon, the weird behavior at the edge
of the scope table, the report that writes itself at four in the
morning. The second is the clerical shadow underneath, and nobody
writes songs about it: which program, what scope, what it actually
pays, what you already tried there and when. The second ledger is
where hunts go to die. Quietly, with the engine still running.

You pick a program because the leaderboard hums. You burn a weekend
on it. On day two you find out the asset you spent it on was moved
out of scope last Tuesday, or the program went invite-only in March,
or the bounty table you screenshotted is three revisions stale. And
when you come back a month later, your notes are a scratch file
called `FINAL_v2.txt` and a hypothesis that lived in your head at
1 a.m., where all the best hypotheses go to vanish.

*PLATA* is the program board, handed to a machine that never gets
bored of it, never gets tired of it, and never decides that this
one entry does not really count.

## Scope: The Machine Only Reads

Before the first tool call, understand the deal. Plata looks. That
is the entire contract.

It cannot submit a report. It cannot leave a comment. It cannot
send so much as a thank-you note. It never writes to a platform.
Local writes stay on your disk: the SQLite cache, the seeded config
and theme files, and the loopback SSH host key pair.

If that disappoints you, sit with it. A program-board tool that can
also trigger stuff has no business being driven by an agent, and the
day this one grows a trigger is the day you should delete it for the
sake of your own safety.

## The three tools

Not a growing family. Not a toolbox with a drawer you have never
opened. Three tools, and the count is a promise: your agent can hold
all of them in its head at once, so it will actually use them.

- `list_platforms()`: the preflight. Probes every configured
  platform live and verifies your credentials before you have spent
  a single call on a program list that was going to fail anyway.
  Disabled platforms still appear, listed unprobed, so you know what
  exists even when it is sitting this round out. First call of any
  session. No exceptions, no "just this once".

- `list_programs(platform, query, submission_state,
  offers_bounties, started_after, started_before, sort, limit)`: the
  board. Every public program on the named platform, filtered and
  sorted, and the board does not lie. `platform` is the platform
  name from `list_platforms`; an unknown name refuses with
  `unknown_platform`. `query` is a case-insensitive substring on
  handle and name, `submission_state` matches exactly while ignoring case,
  `started_after`/`started_before` are ISO bounds (undated programs
  drop out when set; a date-only upper bound includes that whole day), and `sort` is `age` (newest first, undated
  last), `handle`, or `name`. The `count` field is the untruncated
  match total; `programs` is capped by `limit` (0 uses the configured
  default). Every row carries
  the common fields plus `extra`, the raw platform payload when the
  platform provides one, for the questions the common fields did not
  anticipate.

- `fetch_roe(platform, handle)`: the contract. One program's Rules
  of Engagement (ROE) as one document: program meta, the structured
  scope table (asset, type, bounty and submission eligibility, max
  severity, instruction), and the policy text where the platform
  exposes one.
  Read it before you touch anything. That is not advice; that is
  the entire difference between a hunt and an incident. Nobody ever
  thanked the researcher who tested an asset that left scope in
  March.

Every tool speaks one failure dialect: `status` (`refused` or
`failed`), `reason` from a closed list (`invalid_input`,
`unknown_platform`, `unknown_program`, `invalid_vocabulary`,
`auth_failed`, `transport`, `storage`), and a `message` a human can
read. The list is closed so your branching can be too: handle those
seven and you have handled everything the server will ever say. It
will not surprise you. That is the point.

Agents that want the manual before the ride get one: the doctrine
ships as an MCP resource at `doc://plata/usage`. Read it. It is
shorter than regret.

## Quickstart

The whole affair takes three moves.

**1. Get the thing.**

One line, straight off GitHub. No clone, no ceremony:

```
go install github.com/forria/plata/cmd/plata@latest
```

The binary lands in your GOPATH bin as `plata`. Make sure that
directory is on PATH, or the next step is talking to a ghost.

The long way, if you like your source where you can see it:

```
git clone https://github.com/forria/plata.git
cd plata
go install ./cmd/plata
```

The binary is the whole show: static, stdio, nothing to deploy, no
runtime to babysit, nothing to believe in except the compiler.

**2. Feed it your credentials.**

One secrets file at `~/.config/plata/secrets.toml`, one section per
platform, `chmod 600`:

```toml
[h1]
identifier = "your-h1-username"
token = "your-api-token"
```

The server refuses to start when an enabled platform's credentials
are missing; the secrets file is optional when no platform is enabled,
but if present it must pass the same validation. Refused permissions fail
startup when the file exists. Both refusals are the design holding the
line, not the machine being precious. Paranoia is just attention to
detail with a long memory.

**3. Introduce it to your client.**

It speaks MCP over stdio, so registration is one line:

```
mcp add plata --command plata
```

or the JSON, for clients that prefer it that way:

```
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

The same install also serves a read-only terminal browser over the
same query service as the MCP tools:

```
plata tui                 # local terminal
ssh -p 23235 localhost    # loopback SSH listener started by `plata`
```

The default `plata` process runs enabled services from config: MCP
stdio plus the loopback SSH TUI. Set `[mcp] enabled` and
`[tui] enabled` plus `ssh_enabled = true` to choose what starts. The
SSH listener has no SSH auth and is refused on non-loopback addresses;
set `[tui] ssh_enabled = false` to turn it off. Theme mode is
`[tui] theme` (`auto`, `light`, `dark`; `auto` probes the terminal and
falls back to light) and theme files live under
`~/.config/plata/config/themes/` with operator overlays in
`themes/<name>/*.toml`.

Every startup rewrites the fully-commented default config to
`~/.config/plata/config/default.toml` and the embedded default theme to
`~/.config/plata/config/themes/default.toml`. Leave the defaults alone
or stack on them: any other `*.toml` next to the config overlays in
lexicographic order, later files win, and unknown keys kill the startup
before the misconfiguration can do damage. `PLATA_CONFIG` relocates the
whole tree, config and secrets together, as a unit.

## Storage

One cache database lives under `~/.local/share/plata/`, owner-only at
0700:

| Path | Contents |
|------|----------|
| `plata.db` | platforms, program batches, programs, and the ROE cache (one shared database) |
| `ssh_host_ed25519` | loopback SSH TUI host key, owner-only |
| `ssh_host_ed25519.pub` | loopback SSH TUI public key, mode 0644 |

## Tuning

Most numbers are policy, so they live in config with defaults and
comments in `config/default.toml`. Non-finite values (`nan`, `inf`)
fail startup, and page sizes past the API clamp fail startup instead
of being silently clamped.

A few numbers are law, so they live in code: the platform rate
limits (600 general reads and 50 structured-scope reads per minute
on the HackerOne Hacker API). General reads use a fixed 600/min token
bucket. The pacing floor between scope requests
(`h1.scope_pace_seconds`, default 1.5) must be at least 1.2 seconds so
structured-scope reads cannot exceed 50/min, and the hard pagination
ceiling (`h1.max_pages`) stops the run with an error instead of handing
you a truncated world and wishing you luck. Policy is yours to bend.
Law is not. The law keeps you off the radar, and off the radar is where
the long careers happen.

## Development

```
make check-full        # build, vet, lint, tidy-check, test, import-boundary
```

One command, the whole jury. Green means ship it; red means believe
it. The machine does not care how the code made you feel.

## The tree

```
plata/
├── go.mod               The manifest. Everything this animal eats, in pins.
├── go.sum               The manifest's polygraph.
├── Makefile             The jury, summoned in one command.
├── .golangci.yml        The linters, and the lines they may not cross.
├── README.md            This document. You are reading it.
├── cmd/
│   └── plata/
│       ├── main.go      The ignition switch: paths, seeding, services, stdio.
│       ├── ssh.go       The loopback SSH TUI listener and host key handling.
│       └── wiring.go    The composition root, and the only file that
│                       knows which platforms exist.
└── internal/
    ├── config/          Paths, seeding, layered decode, theme files.
    ├── pacing/          Shared token bucket for platform request pacing.
    ├── platforms/       The contract, the registry, and one file per vendor.
    ├── query/           Shared read service, cache, filtering, and views.
    ├── server/          Three MCP tools, schemas, and the embedded doc.
    ├── tui/             Bubble Tea terminal browser and theming.
    └── store/           One shared SQLite cache database.
```

The platforms layer is the thesis. The core knows only the
contract, so a second bug bounty platform is one file in
`internal/platforms/`, one config section, one secrets section, and
one line in the wiring. The config and secrets layers must name the
new platform before wiring can register it. That is
not extensibility as a buzzword; it is a load-bearing wall, and it
will hold when you need it at 3 a.m.

## License

GPL-3.0-only. The fine print lives in [LICENSE](LICENSE) and
[NOTICE](NOTICE).
