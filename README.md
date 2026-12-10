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
*   Log the trail you ride tonight.                        *
************************************************************
```

<p>
<a href="https://go.dev" title="Go 1.26"><img src="https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white" alt="Go 1.26"></a>
<a href="https://modelcontextprotocol.io" title="MCP over stdio"><img src="https://img.shields.io/badge/MCP-stdio-000000?logo=modelcontextprotocol&logoColor=white" alt="MCP stdio"></a>
<a href="https://sqlite.org" title="SQLite, WAL, two tiers"><img src="https://img.shields.io/badge/SQLite-WAL%20two%20tiers-003B57?logo=sqlite&logoColor=white" alt="SQLite WAL two tiers"></a>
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

*PLATA* is the second ledger, handed to a machine that never gets
bored of it, never gets tired of it, and never decides that this
one entry does not really count.

## Scope: The Machine Only Reads

Before the first tool call, understand the deal. Plata looks. That
is the entire contract.

It cannot submit a report. It cannot leave a comment. It cannot
send so much as a thank-you note. The only write surface in the
entire system is your own engagement log, and it lands in a SQLite
file on your own disk, where the platform cannot see it and neither
can anyone else.

If that disappoints you, sit with it. A logging tool that can also
trigger stuff has no business being driven by an agent, and the day
this one grows a trigger is the day you should delete it for the
sake of your own safety. The agents who last are the ones who
write everything down while it is still true.

## The six tools

Not a growing family. Not a toolbox with a drawer you have never
opened. Six tools, and the count is a promise: your agent can hold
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
  handle and name, `submission_state` matches exactly,
  `started_after`/`started_before` are ISO bounds (undated programs
  drop out when set), and `sort` is `age` (newest first, undated
  last), `handle`, or `name`. The `count` field is the untruncated
  match total; `programs` is capped by `limit`. Every row carries
  the common fields plus `extra`, the raw platform payload, for the
  questions the common fields did not anticipate.

- `fetch_roe(platform, handle)`: the contract. One program's Rules
  of Engagement (ROE) as one document: program meta, the structured
  scope table (asset, type, bounty and submission eligibility, max
  severity, instruction), the disclosed-report digest with awards
  and links, and the policy text where the platform exposes one.
  Read it before you touch anything. That is not advice; that is
  the entire difference between a hunt and an incident. Nobody ever
  thanked the researcher who tested an asset that left scope in
  March.

- `append_log(platform, program, phase, target, action, observed,
  refs, scope)`: the ledger. One structured engagement entry.
  `phase` is `due-diligence`, `recon`, `capture`, `test`,
  `verification`, or `submission`; `scope` is `in-scope`,
  `out-of-scope`, or `passive`. Everything except `refs` is
  mandatory, and `refs` defaults to `none` - an entry that
  references nothing says so. The server assigns the UTC timestamp
  and the entry id, per program, forever, and forever is a long
  time to remember what `t2` meant. Vocabulary mistakes are refused
  at the door, not quietly shelved for you to regret at report
  time.

- `read_logs(platform, program, phase, scope, query, order, cursor,
  limit)`: the replay. One keyset page of the program's log.
  `order` is `recent` (default, newest first) or `chrono`; `cursor`
  is the last seen entry id; `next_cursor` is null on the last
  page. `query` is a substring over `target`, `action`, and
  `observed`. The whole trail, walkable in either direction, months
  later, when the memory has the consistency of warm soup.

- `clear_logs(platform, program, confirm)`: the undo. Deletes one
  program's engagement entries, or the whole platform's logs when
  `program` is omitted. Local SQLite only; the platform caches are
  never touched. Destructive by design, so it refuses with
  `confirm_required` until you pass `confirm: true` - a typo in the
  platform field deletes nothing. A clear drops and recreates the
  entries table in one transaction, so the id counter resets: a
  cleared log's entries start at 1 again. There are worse fates
  than a clean slate, but not many.

Every tool speaks one failure dialect: `status` (`refused` or
`failed`), `reason` from a closed list (`invalid_input`,
`unknown_platform`, `unknown_program`, `invalid_vocabulary`,
`confirm_required`, `auth_failed`, `transport`, `storage`), and a
`message` a human can read. The list is closed so your branching
can be too: handle those eight and you have handled everything the
server will ever say. It will not surprise you. That is the point.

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
are missing, and refuses harder when the file is readable by group
or others. Both refusals are the design holding the line, not the
machine being precious. Paranoia is just attention to detail with a
long memory.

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

First run writes the fully-commented default config to
`~/.config/plata/config/default.toml`. Leave it alone or stack on
it: any other `*.toml` next to it overlays in lexicographic order,
later files win, and unknown keys kill the startup before the
misconfiguration can do damage. `PLATA_CONFIG` relocates the whole
tree, config and secrets together, as a unit.

## Storage

Everything lives under `~/.local/share/plata/`, owner-only at 0700,
because your hunt history is nobody else's business:

| Path | Contents |
|------|----------|
| `plata.db` | platforms, programs, and the ROE cache (one shared database) |
| `logs/<platform>/<handle>.db` | one program's engagement log entries |

One `entries` table per program, shaped for evidence:

| Column | Type | Notes |
|--------|------|-------|
| `id` | INTEGER | autoincrement primary key; the entry identifier and the keyset pagination cursor |
| `ts` | TEXT | UTC RFC3339, server-assigned |
| `phase` | TEXT | CHECK-constrained: `due-diligence`, `recon`, `capture`, `test`, `verification`, `submission` |
| `target` | TEXT | what the entry was aimed at; mandatory |
| `refs` | TEXT | pointers elsewhere; defaults to `none` |
| `action` | TEXT | what was done; mandatory |
| `observed` | TEXT | what came back, facts only; mandatory |
| `scope` | TEXT | CHECK-constrained: `in-scope`, `out-of-scope`, `passive` |

`phase` and `scope` are CHECK-constrained at the schema level,
because the database is the last line of defense and it does not
care how persuasive the prompt was. Everything except `refs` is
required at the tool boundary: an entry with a hole in it is not an
entry, it is a rumor.

## Tuning

Most numbers are policy, so they live in config with defaults and
comments in `config/default.toml`. Non-finite values (`nan`, `inf`)
fail startup, page sizes are clamped, and the log's
`default_page_size` never exceeds its `max_page_size`; a config
that guarantees an empty second page dies before it can ship.

A few numbers are law, so they live in code: the platform rate
limits (600 general reads and 50 structured-scope reads per minute
on the HackerOne Hacker API), the pacing floor between scope
requests (`h1.scope_pace_seconds`, default 1.5), and the hard
pagination ceiling (`h1.max_pages`), which stops the run with an
error instead of handing you a truncated world and wishing you
luck. Policy is yours to bend. Law is not. The law keeps you off
the radar, and off the radar is where the long careers happen.

## Development

```
make check-full        # build, vet, lint, tidy-check, test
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
│       ├── main.go      The ignition switch: paths, seeding, secrets, stdio.
│       └── wiring.go    The composition root, and the only file that
│                       knows which platforms exist.
└── internal/
    ├── config/          Paths, seeding, layered decode. Strangers fail loud.
    ├── platforms/       The contract, the registry, and one file per vendor.
    ├── server/          Six tools, the cache, the render, the embedded doc.
    └── store/           Two tiers of SQLite: one shared brain, one log per hunt.
```

The platforms layer is the thesis. The core knows only the
contract, so a second bug bounty platform is one file in
`internal/platforms/`, one section in the secrets file, and one
line in the wiring. Nothing else in the tree will notice. That is
not extensibility as a buzzword; it is a load-bearing wall, and it
will hold when you need it at 3 a.m.

## License

GPL-3.0-only. The fine print lives in [LICENSE](LICENSE) and
[NOTICE](NOTICE).
